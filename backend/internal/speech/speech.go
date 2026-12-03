// Package speech — ovozni matnga aylantirish (STT).
//
// O'zbekcha — avval Kotib modeli (o'zbekcha uchun eng aniq, WER ~13 %, tinish belgilari bilan):
//  1. GPU Kotib (stt-relay orqali, unix-socket; GPU kompyuter yoqiq bo'lsa, eng tez);
//  2. GPU o'chiq bo'lsa: serverdagi CPU Kotib (aniq, bir necha soniya) va Groq Whisper (tez, aniqligi pastroq)
//     bir vaqtda; Kotib KotibWait ichida javob bersa — Kotib, aks holda Whisper.
//
// Ruscha va inglizcha — Groq Whisper (Kotib faqat o'zbekcha). Kirill o'zbekcha natija lotinga o'giriladi.
package speech

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"time"
)

type Result struct {
	Text   string `json:"text"`
	Lang   string `json:"lang"`
	Engine string `json:"engine"` // kotib-gpu | kotib-cpu | whisper
}

type STT struct {
	relay     *http.Client // nil — relay yo'q
	kotibURL  string       // serverdagi Kotib (stt-kotib), bo'sh — yo'q
	groqKeys  []string
	groqURL   string
	hc        *http.Client
	next      atomic.Uint32
	RelayURL  string // test uchun: relay HTTP manzili (socket o'rniga)
	GroqModel string
}

// New — hech bir dvigatel sozlanmagan bo'lsa nil.
func New(relaySocket, kotibURL, groqKeys string) *STT {
	s := &STT{groqURL: "https://api.groq.com/openai/v1/audio/transcriptions", GroqModel: "whisper-large-v3",
		hc: &http.Client{Timeout: 100 * time.Second}, RelayURL: "http://relay", kotibURL: strings.TrimRight(kotibURL, "/")}
	for _, k := range strings.Split(groqKeys, ",") {
		if k = strings.TrimSpace(k); k != "" {
			s.groqKeys = append(s.groqKeys, k)
		}
	}
	if relaySocket != "" {
		s.relay = &http.Client{Timeout: 100 * time.Second, Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", relaySocket)
			}}}
	}
	if s.relay == nil && s.kotibURL == "" && len(s.groqKeys) == 0 {
		return nil
	}
	return s
}

// WithTestEndpoints — testlar uchun: relay, serverdagi Kotib va Groq manzillari.
func (s *STT) WithTestEndpoints(relayURL, kotibURL, groqURL string) *STT {
	if kotibURL != "" {
		s.kotibURL = kotibURL
	}
	if relayURL != "" {
		s.relay, s.RelayURL = &http.Client{Timeout: 10 * time.Second}, relayURL
	}
	if groqURL != "" {
		s.groqURL = groqURL
	}
	return s
}

// ErrUnavailable — hech bir dvigatel ishlamadi.
var ErrUnavailable = errors.New("stt unavailable")

// ErrBadAudio — audio o'qilmadi yoki juda qisqa.
var ErrBadAudio = errors.New("bad audio")

// KotibWait — GPU o'chiq bo'lsa serverdagi Kotib (aniq) natijasini shuncha kutamiz; ulgurmasa Whisper (tez).
var KotibWait = 12 * time.Second

// Transcribe — lang: uz | ru | en. O'zbekcha: GPU Kotib (eng aniq, ~1 s) → bo'lmasa serverdagi CPU Kotib va
// Groq Whisper bir vaqtda: Kotib KotibWait ichida javob bersa — Kotib (o'zbekchada ancha aniq), aks holda Whisper.
func (s *STT) Transcribe(ctx context.Context, audio []byte, filename, lang string) (Result, error) {
	var errs []string
	if lang == "uz" {
		if s.relay != nil { // GPU Kotib
			r, err := s.viaRelay(ctx, audio)
			if err == nil && strings.TrimSpace(r.Text) != "" {
				r.Lang, r.Text = lang, Clean(r.Text, lang)
				return r, nil
			}
			if errors.Is(err, ErrBadAudio) {
				return Result{}, err
			}
			if err != nil {
				errs = append(errs, err.Error())
			}
		}
		type out struct {
			r   Result
			err error
		}
		var kotibCh, whisperCh chan out
		if s.kotibURL != "" {
			kotibCh = make(chan out, 1)
			go func() {
				r, err := s.viaKotib(ctx, audio)
				r.Lang, r.Text = lang, Clean(r.Text, lang)
				kotibCh <- out{r, err}
			}()
		}
		if len(s.groqKeys) > 0 {
			whisperCh = make(chan out, 1)
			go func() {
				// telefon yozuvi avval 16 kHz WAV ga (Groq ba'zi Android m4a larini rad etadi); bo'lmasa — asl fayl
				gAudio, gName := audio, filename
				if wav, err := s.toWAV(ctx, audio); err == nil {
					gAudio, gName = wav, "audio.wav"
				} else if errors.Is(err, ErrBadAudio) {
					whisperCh <- out{err: err}
					return
				}
				text, err := s.viaGroq(ctx, gAudio, gName, lang)
				if err == nil && (strings.TrimSpace(text) == "" || promptEcho(text, lang)) {
					err = errors.New("whisper: bo'sh yoki namuna jumla")
				}
				whisperCh <- out{Result{Text: Clean(text, lang), Lang: lang, Engine: "whisper"}, err}
			}()
		}
		// 1) Kotib — KotibWait ichida
		if kotibCh != nil {
			timer := time.NewTimer(KotibWait)
			select {
			case o := <-kotibCh:
				timer.Stop()
				if o.err == nil && strings.TrimSpace(o.r.Text) != "" {
					return o.r, nil
				}
				if o.err != nil {
					if errors.Is(o.err, ErrBadAudio) && whisperCh == nil {
						return Result{}, o.err
					}
					errs = append(errs, o.err.Error())
				}
				kotibCh = nil
			case <-timer.C:
				errs = append(errs, "kotib: kutish vaqti o'tdi")
			case <-ctx.Done():
				timer.Stop()
				return Result{}, fmt.Errorf("%w: %v", ErrUnavailable, ctx.Err())
			}
		}
		// 2) Whisper
		if whisperCh != nil {
			select {
			case o := <-whisperCh:
				if o.err == nil {
					return o.r, nil
				}
				if errors.Is(o.err, ErrBadAudio) {
					return Result{}, o.err
				}
				errs = append(errs, o.err.Error())
			case <-ctx.Done():
				return Result{}, fmt.Errorf("%w: %v", ErrUnavailable, ctx.Err())
			}
		}
		// 3) Whisper ham bo'lmasa — kechiksa ham Kotibni kutamiz
		if kotibCh != nil {
			select {
			case o := <-kotibCh:
				if o.err == nil {
					return o.r, nil
				}
				if errors.Is(o.err, ErrBadAudio) {
					return Result{}, o.err
				}
				errs = append(errs, o.err.Error())
			case <-ctx.Done():
			}
		}
		return Result{}, fmt.Errorf("%w: %s", ErrUnavailable, strings.Join(errs, "; "))
	}
	if len(s.groqKeys) > 0 {
		text, err := s.viaGroq(ctx, audio, filename, lang)
		if err == nil {
			return Result{Text: Clean(text, lang), Lang: lang, Engine: "whisper"}, nil
		}
		errs = append(errs, err.Error())
	}
	return Result{}, fmt.Errorf("%w: %s", ErrUnavailable, strings.Join(errs, "; "))
}

// toWAV — serverdagi Kotib xizmati (ffmpeg) orqali 16 kHz mono WAV. Xizmat yo'q bo'lsa — oddiy xato (asl fayl ishlatiladi).
func (s *STT) toWAV(ctx context.Context, audio []byte) ([]byte, error) {
	if s.kotibURL == "" {
		return nil, errors.New("no converter")
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, s.kotibURL+"/convert", bytes.NewReader(audio))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := s.hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 12<<20))
	switch {
	case resp.StatusCode == http.StatusBadRequest:
		return nil, fmt.Errorf("%w: %.200s", ErrBadAudio, data)
	case resp.StatusCode != http.StatusOK:
		return nil, fmt.Errorf("convert %d", resp.StatusCode)
	}
	return data, nil
}

func (s *STT) viaKotib(ctx context.Context, audio []byte) (Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.kotibURL+"/transcribe?lang=uz", bytes.NewReader(audio))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := s.hc.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == 400 {
		return Result{}, fmt.Errorf("%w: %.200s", ErrBadAudio, body)
	}
	if resp.StatusCode != 200 {
		return Result{}, fmt.Errorf("kotib %d: %.200s", resp.StatusCode, body)
	}
	var r Result
	return r, json.Unmarshal(body, &r)
}

func (s *STT) viaRelay(ctx context.Context, audio []byte) (Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.RelayURL+"/stt", bytes.NewReader(audio))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	resp, err := s.relay.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode == 400 {
		return Result{}, fmt.Errorf("%w: %.200s", ErrBadAudio, body)
	}
	if resp.StatusCode != 200 {
		return Result{}, fmt.Errorf("relay %d: %.200s", resp.StatusCode, body)
	}
	var r Result
	return r, json.Unmarshal(body, &r)
}

// prompts — Whisper ga til va yozuvni ko'rsatuvchi namuna (lotin o'zbekcha, sayohat so'zlari).
var prompts = map[string]string{
	"uz": "Toshkent, Samarqand, Buxoro, Xiva, Registon, Chorsu bozori, mehmonxona, muzey, osh, taksi, qayerda, qanday boraman.",
	"ru": "Здравствуйте. Как добраться до площади Регистан в Самарканде? Где недорогая гостиница в Бухаре?",
	"en": "Hello. How do I get to Registan Square in Samarkand? Where is a cheap hotel in Bukhara?",
}

// promptEcho — jim/shovqinli yozuvda Whisper namuna matnni (prompts) qaytaradi. O'zbekcha namuna — so'zlar ro'yxati
// (haqiqiy gap emas), shuning uchun uning bo'lagi (3+ so'z, so'z chegarasida) aynan qaytsa — nutq bo'lmagan.
func promptEcho(text, lang string) bool {
	norm := func(s string) string {
		s = strings.ToLower(CyrToLat(s))
		return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !isLetter(r) && r != '\'' }), " ")
	}
	p, t := norm(prompts[lang]), norm(text)
	return p != "" && len(strings.Fields(t)) >= 3 && strings.Contains(" "+p+" ", " "+t+" ")
}

func (s *STT) viaGroq(ctx context.Context, audio []byte, filename, lang string) (string, error) {
	if filename == "" {
		filename = "audio.m4a"
	}
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	mw.WriteField("model", s.GroqModel)
	mw.WriteField("language", lang)
	mw.WriteField("temperature", "0")
	mw.WriteField("response_format", "json")
	if p := prompts[lang]; p != "" {
		mw.WriteField("prompt", p)
	}
	fw, _ := mw.CreateFormFile("file", filename)
	fw.Write(audio)
	mw.Close()
	body := buf.Bytes()
	start := int(s.next.Add(1)-1) % len(s.groqKeys)
	var last error
	for i := range s.groqKeys {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.groqURL, bytes.NewReader(body))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+s.groqKeys[(start+i)%len(s.groqKeys)])
		resp, err := s.hc.Do(req)
		if err != nil {
			last = err
			continue
		}
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode == 429 || resp.StatusCode == 401 || resp.StatusCode >= 500 {
			last = fmt.Errorf("groq %d", resp.StatusCode)
			continue
		}
		if resp.StatusCode == 400 {
			return "", fmt.Errorf("%w: %.200s", ErrBadAudio, data)
		}
		if resp.StatusCode != 200 {
			return "", fmt.Errorf("groq %d: %.200s", resp.StatusCode, data)
		}
		var out struct {
			Text string `json:"text"`
		}
		if err := json.Unmarshal(data, &out); err != nil {
			return "", err
		}
		return out.Text, nil
	}
	return "", last
}

// Clean — bo'sh joylar; o'zbekcha bo'lsa kirill -> lotin.
func Clean(s, lang string) string {
	s = strings.Join(strings.Fields(s), " ")
	if lang == "uz" {
		s = CyrToLat(s)
	}
	return s
}

var cyrLat = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "yo", 'ж': "j", 'з': "z", 'и': "i", 'й': "y",
	'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u", 'ф': "f",
	'х': "x", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "sh", 'ъ': "'", 'ы': "i", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
	'ў': "o'", 'қ': "q", 'ғ': "g'", 'ҳ': "h",
}

// CyrToLat — o'zbek kirill yozuvini lotinga (rasmiy imlo, asosiy qoidalar). Lotin matnga tegmaydi.
func CyrToLat(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { _, ok := cyrLat[toLower(r)]; return ok }) {
		return s
	}
	var b strings.Builder
	rs := []rune(s)
	for i, r := range rs {
		lr := toLower(r)
		v, ok := cyrLat[lr]
		if !ok {
			b.WriteRune(r)
			continue
		}
		// "е" so'z boshida yoki unlidan keyin "ye"
		if lr == 'е' && (i == 0 || !isLetter(rs[i-1]) || strings.ContainsRune("аеёиоуэюяў", toLower(rs[i-1]))) {
			v = "ye"
		}
		if r != lr && v != "" { // katta harf
			v = strings.ToUpper(v[:1]) + v[1:]
		}
		b.WriteString(v)
	}
	return b.String()
}

func toLower(r rune) rune {
	if r >= 'А' && r <= 'Я' {
		return r + 32
	}
	switch r {
	case 'Ё':
		return 'ё'
	case 'Ў':
		return 'ў'
	case 'Қ':
		return 'қ'
	case 'Ғ':
		return 'ғ'
	case 'Ҳ':
		return 'ҳ'
	}
	return r
}

func isLetter(r rune) bool {
	_, ok := cyrLat[toLower(r)]
	return ok || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}
