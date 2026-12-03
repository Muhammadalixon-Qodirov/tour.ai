package api

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"yoldosh/internal/speech"
)

func sttPost(t *testing.T, token string, audio []byte, lang string) (int, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if lang != "" {
		mw.WriteField("lang", lang)
	}
	if audio != nil {
		fw, _ := mw.CreateFormFile("audio", "a.m4a")
		fw.Write(audio)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", testSrv.URL+"/api/v1/speech/stt", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

func TestSpeechSTT(t *testing.T) {
	testAPI.limiter = NewLimiter()
	relayUp, localUp := true, true
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !relayUp {
			w.WriteHeader(502)
			return
		}
		if r.ContentLength < 1000 {
			w.WriteHeader(400)
			return
		}
		w.Write([]byte(`{"text":"Registonga qanday boraman?","engine":"kotib-gpu","audioSeconds":2.1}`))
	}))
	defer relay.Close()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !localUp {
			w.WriteHeader(503)
			return
		}
		w.Write([]byte(`{"text":"Регистонга қандай бораман?","engine":"kotib-local","audioSeconds":2.1}`))
	}))
	defer local.Close()
	var groqCalls atomic.Int32
	groqUp := true
	groq := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		groqCalls.Add(1)
		if !groqUp {
			w.WriteHeader(503)
			return
		}
		r.ParseMultipartForm(1 << 20)
		if r.FormValue("language") == "uz" {
			w.Write([]byte(`{"text":"Регистонга қандай бораман?"}`))
			return
		}
		w.Write([]byte(`{"text":"Как добраться до Регистана?"}`))
	}))
	defer groq.Close()
	old := testAPI.stt
	testAPI.stt = speech.New("", "", "gk").WithTestEndpoints(relay.URL, local.URL, groq.URL)
	defer func() { testAPI.stt = old }()

	c := newClient(t, "stt-device-0001")
	audio := bytes.Repeat([]byte{1, 2, 3, 4}, 1000)
	code, out := sttPost(t, c.token, audio, "uz")
	if code != 200 || out["engine"] != "kotib-gpu" || out["text"] != "Registonga qanday boraman?" || out["lang"] != "uz" {
		t.Fatalf("GPU kotib: %d %v", code, out)
	}
	// GPU o'chiq — serverdagi Kotib (aniqroq; kirill natija lotinga)
	relayUp = false
	code, out = sttPost(t, c.token, audio, "uz")
	if code != 200 || out["engine"] != "kotib-local" || out["text"] != "Registonga qanday boraman?" {
		t.Fatalf("serverdagi kotib: %d %v", code, out)
	}
	// serverdagi Kotib ham ishlamasa — Whisper
	localUp = false
	code, out = sttPost(t, c.token, audio, "uz")
	if code != 200 || out["engine"] != "whisper" || out["text"] != "Registonga qanday boraman?" {
		t.Fatalf("whisper zaxira: %d %v", code, out)
	}
	// hammasi ishlamasa — 503
	groqUp = false
	if code, out := sttPost(t, c.token, audio, "uz"); code != 503 {
		t.Fatalf("dvigatelsiz: %d %v", code, out)
	}
	groqUp = true
	// ruscha — Whisper
	code, out = sttPost(t, c.token, audio, "ru")
	if code != 200 || out["engine"] != "whisper" || out["text"] != "Как добраться до Регистана?" {
		t.Fatalf("ruscha: %d %v", code, out)
	}
	if code, _ := sttPost(t, c.token, nil, "uz"); code != 400 {
		t.Fatalf("audiosiz: %d", code)
	}
	if code, _ := sttPost(t, c.token, audio, "de"); code != 400 {
		t.Fatalf("til: %d", code)
	}
	// uz: Kotib bilan parallel ham chaqirilishi mumkin (javob kutilmaydi) — shuning uchun aniq son emas
	if groqCalls.Load() < 3 { // uz: whisper, whisper(o'chiq); ru: 1
		t.Fatalf("groq chaqiruvlari: %d", groqCalls.Load())
	}
}
