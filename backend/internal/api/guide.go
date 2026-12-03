package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"yoldosh/internal/assistant"
	"yoldosh/internal/domain"
	"yoldosh/internal/i18n"
	"yoldosh/internal/store"
)

// POST /guide/chat — AI yordamchi. Javob SSE oqimi (Accept: text/event-stream) yoki ?stream=false bo'lsa bitta JSON:
//
//	event: delta   data: {"text":"..."}
//	event: basis   data: {"items":[{kind,text}...]}   — nimaga tayanib javob berildi (vaqt, ob-havo, shartlar)
//	event: places  data: {"places":[PlaceSummary...]}   — javobda tilga olingan joylar (ilova kartochka qilib ko'rsatadi)
//	event: done    data: {"conversationId","messageId","mode":"ai|fallback"}
//
// Kalit (ANTHROPIC_API_KEY) bo'lmasa yoki model ishlamasa — bazadan qoidaga asoslangan qidiruv (mode=fallback).

type guideReq struct {
	ConversationID string         `json:"conversationId"`
	Message        string         `json:"message"`
	PlaceID        string         `json:"placeId"`
	CityID         string         `json:"cityId"`
	TripID         string         `json:"tripId"` // "Rejam haqida so'rash": marshrut egasi tekshiriladi
	Location       *domain.LatLng `json:"location"`
}

func (s *Server) guideChat(w http.ResponseWriter, r *http.Request) {
	var req guideReq
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Message = strings.TrimSpace(req.Message)
	fe := fieldErrors{}
	if n := utf8.RuneCountInString(req.Message); n < 1 || n > 2000 {
		fe.add("message", "1..2000 chars")
	}
	if req.Location != nil && !req.Location.Valid() {
		fe.add("location", "invalid")
	}
	conv := uuid.Must(uuid.NewV7())
	if req.ConversationID != "" {
		id, err := uuid.Parse(req.ConversationID)
		if err != nil {
			fe.add("conversationId", "uuid")
		}
		conv = id
	}
	var tripID uuid.UUID
	if req.TripID != "" {
		id, err := uuid.Parse(req.TripID)
		if err != nil {
			fe.add("tripId", "uuid")
		}
		tripID = id
	}
	if len(fe) > 0 {
		writeValidation(w, r, fe)
		return
	}
	ctx := r.Context()
	uid := userOf(r)
	lang := langOf(r)
	var tripInfo *assistant.TripInfo
	if req.TripID != "" {
		t, err := s.store.Trip(ctx, tripID, uid)
		if isNotFound(err) {
			writeError(w, r, http.StatusNotFound, "trip_not_found", false)
			return
		}
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		if tripInfo, err = s.guideTrip(r, t); err != nil {
			s.internalError(w, r, err)
			return
		}
		if req.CityID == "" {
			req.CityID = t.CityID
		}
	}

	// suhbat tarixi (faqat o'z suhbati), seq bo'yicha qat'iy tartibda
	var history []assistant.Turn
	isNew := true
	if req.ConversationID != "" {
		var owner, convPlace, convCity string
		err := s.store.DB.QueryRow(ctx, `SELECT user_id, coalesce(place_id, ''), coalesce(city_id, '') FROM guide_conversations
			WHERE id = $1`, conv).Scan(&owner, &convPlace, &convCity)
		switch {
		case err == nil && owner != uid:
			writeError(w, r, http.StatusNotFound, "conversation_not_found", false)
			return
		case err == nil:
			isNew = false
			// Lens'dan boshlangan suhbat joyga bog'langan: placeId yuborilmasa ham joy konteksti saqlanadi
			if req.PlaceID == "" && convPlace != "" {
				req.PlaceID = convPlace
				if req.CityID == "" {
					req.CityID = convCity
				}
			}
			history, err = s.guideHistory(ctx, conv, lang)
			if err != nil {
				s.internalError(w, r, err)
				return
			}
		case !isNotFound(err) && !errors.Is(err, pgx.ErrNoRows):
			s.internalError(w, r, err)
			return
		}
	}
	areq := assistant.Request{Message: req.Message, History: history, Lang: lang, CityID: req.CityID, PlaceID: req.PlaceID,
		LangGuessed: r.Header.Get("Accept-Language") == "", Trip: tripInfo}
	if areq.LangGuessed { // joy nomlari ham savol tilida chiqsin
		lang = assistant.DetectLang(req.Message, lang)
		areq.Lang = lang
	}
	if req.Location != nil {
		areq.Location = &[2]float64{req.Location.Lat, req.Location.Lng}
	}
	// javob tili: savoldan; qisqa/noaniq bo'lsa suhbatdagi oldingi savol tilidan; bo'lmasa ilova tili
	replyLang, ok := assistant.DetectLangOK(req.Message)
	for i := len(history) - 1; !ok && i >= 0; i-- {
		if history[i].Role == "user" {
			replyLang, ok = assistant.DetectLangOK(history[i].Text)
		}
	}
	if !ok {
		replyLang = langOr(lang)
	}
	areq.ReplyLang = replyLang
	if u, err := s.store.User(ctx, uid); err == nil {
		var parts []string
		if u.DisplayName != nil && strings.TrimSpace(*u.DisplayName) != "" {
			parts = append(parts, "name="+strings.TrimSpace(*u.DisplayName))
		}
		if u.Email != nil || u.GoogleSub != nil {
			parts = append(parts, "signed_in=yes")
		} else {
			parts = append(parts, "signed_in=no (guest)")
		}
		if u.Budget != nil {
			parts = append(parts, fmt.Sprintf("budget=%d (1 cheap..3 comfort)", *u.Budget))
		}
		if len(u.Interests) > 0 {
			parts = append(parts, "interests="+strings.Join(u.Interests, ","))
		}
		if u.Companion != nil {
			parts = append(parts, "travels_with="+*u.Companion)
		}
		areq.Profile = strings.Join(parts, "; ")
	}

	stream := r.URL.Query().Get("stream") != "false" && strings.Contains(r.Header.Get("Accept"), "text/event-stream")
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Now().Add(3 * time.Minute)) // server WriteTimeout (30 s) dan uzun javoblar uchun
	emit := func(string, any) {}
	if stream {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Accel-Buffering", "no") // nginx buferlamasin
		w.WriteHeader(http.StatusOK)
		emit = func(event string, data any) {
			b, _ := json.Marshal(data)
			fmt.Fprintf(w, "event: %s\ndata: %s\n\n", event, b)
			_ = rc.Flush()
		}
	}

	// yozish qoidalari: javob tili (savol tili) bo'yicha "taxminan"; "—", "≈", "~" foydalanuvchiga yetmaydi
	ansLang := replyLang
	rawEmit := emit
	emit, flushText := assistant.SanitizeEmit(ansLang, rawEmit)

	tools := assistant.NewTools(s.store, replyLang, s.now) // joy nomlari javob tilida
	tools.Weather = s.weather
	tools.Geo = s.geo
	tools.FX = s.fx
	if s.markets != nil { // nil pointer interfeysga tushmasin
		tools.Market = s.markets
	}
	if req.Location != nil && req.Location.Valid() {
		loc := *req.Location
		tools.Here = &loc
	}
	if tripInfo != nil {
		tools.Trip = tripInfo
		tools.Preload(tripInfo.Places)
	}
	if req.PlaceID != "" { // joy sahifasidan: o'sha joy tafsiloti oldindan (model asbobni chaqirmasa ham javob bersin)
		areq.ViewingPlace = tools.ViewingPlaceDetails(ctx, req.PlaceID)
	}
	mode := "fallback"
	var answer string
	var err error
	small, isSmall := assistant.SmallTalk(areq)
	if isSmall { // salom, rahmat, kimsan, men kimman — tayyor javob
		answer = small
		emit("delta", map[string]string{"text": answer})
	} else if s.ai != nil {
		mode = "ai"
		actx, cancel := context.WithTimeout(ctx, 150*time.Second)
		answer, err = s.ai.Answer(actx, areq, tools, emit)
		cancel()
		if errors.Is(err, assistant.ErrUnavailable) { // hech narsa yuborilmagan — qidiruv bilan javob beramiz
			slog.Warn("guide: model ishlamadi, fallback", "err", err)
			mode, err = "fallback", nil
		}
	}
	if mode == "fallback" && !isSmall {
		answer, err = assistant.Fallback(ctx, areq, tools)
		if err == nil {
			emit("delta", map[string]string{"text": answer})
		}
	}
	flushText()
	answer = assistant.Sanitize(answer, ansLang)
	if err != nil && answer == "" {
		if stream {
			emit("error", map[string]any{"code": "internal", "retryable": true})
			return
		}
		s.internalError(w, r, err)
		return
	}

	// javobda nomi tilga olingan joylar (fallback — topilganlarning hammasi)
	var cards []placeSummaryDTO
	var ids []string
	// apostrof turlari (' ʻ ‘ ’ `) va katta-kichik harf farqi kartochka moslashiga xalaqit bermasin
	normQ := strings.NewReplacer("ʻ", "'", "‘", "'", "’", "'", "`", "'", "ʼ", "'", "*", "")
	low := strings.ToLower(normQ.Replace(answer))
	mentioned := func(p store.Place) bool { return strings.Contains(low, strings.ToLower(normQ.Replace(p.Name))) }
	for _, p := range tools.FoundOrdered() {
		if len(cards) == 6 {
			break
		}
		if mode == "fallback" && !tools.Preloaded(p.ID) || mentioned(p) {
			cards = append(cards, s.summaryDTO(p, tashkentLoc()))
			ids = append(ids, p.ID)
		}
	}
	if cards == nil {
		cards = []placeSummaryDTO{}
	}
	// asos: nimaga tayanib javob berildi (vaqt, ob-havo, shartlar) — ilova javob ustida kartochka qiladi
	cityName := ""
	if c, err := s.store.City(ctx, req.CityID, i18n.Chain(replyLang)); err == nil && req.CityID != "" {
		cityName = c.Name
	}
	basis := tools.Basis(replyLang, cityName)
	emit("basis", map[string]any{"items": basis})
	emit("places", map[string]any{"places": cards})
	// manbalar: tilga olingan joylar tarixi, narxlar, yo'llar, ob-havo (bo'lsa)
	sources := tools.SourcesFor(func(id string) bool { return slices.Contains(ids, id) })
	if len(sources) > 0 {
		emit("sources", map[string]any{"sources": sources})
	}

	msgID := uuid.Must(uuid.NewV7())
	if err := s.saveGuideTurn(context.WithoutCancel(ctx), conv, uid, isNew, req, answer, mode, msgID, ids); err != nil {
		slog.Error("guide: saqlanmadi", "err", err)
	}
	done := map[string]any{"conversationId": conv.String(), "messageId": msgID.String(), "mode": mode, "newConversation": isNew}
	if stream {
		emit("done", done)
		return
	}
	done["text"] = answer
	done["places"] = cards
	done["sources"] = sources
	done["basis"] = basis
	writeJSON(w, http.StatusOK, done)
}

func tashkentLoc() *time.Location { return tz("Asia/Tashkent") }

// guideHistory — oxirgi 20 ta xabar (seq tartibida). Yordamchi javobiga o'sha javobda ko'rsatilgan joylar ro'yxati
// qo'shiladi — "birinchisi qachon ochiladi?" kabi keyingi savollar uchun model id ni biladi.
func (s *Server) guideHistory(ctx context.Context, conv uuid.UUID, lang string) ([]assistant.Turn, error) {
	rows, err := s.store.DB.Query(ctx, `SELECT role, text, place_ids FROM (SELECT role, text, place_ids, seq FROM guide_messages
		WHERE conversation_id = $1 ORDER BY seq DESC LIMIT 20) x ORDER BY seq`, conv)
	if err != nil {
		return nil, err
	}
	type row struct {
		role, text string
		ids        []string
	}
	var list []row
	var all []string
	for rows.Next() {
		var x row
		if err := rows.Scan(&x.role, &x.text, &x.ids); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, x)
		all = append(all, x.ids...)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	names := map[string]store.Place{}
	if len(all) > 0 {
		if names, err = s.store.PlacesByIDs(ctx, all, i18n.Chain(lang)); err != nil {
			return nil, err
		}
	}
	out := make([]assistant.Turn, 0, len(list))
	for _, x := range list {
		text := x.text
		if r := []rune(text); len(r) > 1500 {
			text = string(r[:1500]) + "…"
		}
		if x.role == "assistant" && len(x.ids) > 0 {
			var refs []string
			for _, id := range x.ids {
				if p, ok := names[id]; ok {
					refs = append(refs, id+" = "+p.Name)
				}
			}
			if len(refs) > 0 {
				text += "\n[places shown in this answer (id = name): " + strings.Join(refs, "; ") + "]"
			}
		}
		out = append(out, assistant.Turn{Role: x.role, Text: text})
	}
	return out, nil
}

// saveGuideTurn — savol va javob bitta tranzaksiyada, tartib (seq) bilan; suhbat ro'yxati yangilanadi.
func (s *Server) saveGuideTurn(ctx context.Context, conv uuid.UUID, uid string, isNew bool, req guideReq, answer, mode string,
	msgID uuid.UUID, placeIDs []string) error {
	return pgx.BeginFunc(ctx, s.store.DB, func(tx pgx.Tx) error {
		if isNew {
			title := []rune(strings.Join(strings.Fields(req.Message), " "))
			if len(title) > 80 {
				title = append(title[:77], '…')
			}
			if _, err := tx.Exec(ctx, `INSERT INTO guide_conversations (id, user_id, title, city_id) VALUES ($1,$2,$3,NULLIF($4,''))`,
				conv, uid, string(title), req.CityID); err != nil {
				return err
			}
		}
		if placeIDs == nil {
			placeIDs = []string{}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO guide_messages (id, conversation_id, user_id, role, text, mode) VALUES ($1,$2,$3,'user',$4,$5)`,
			uuid.Must(uuid.NewV7()), conv, uid, req.Message, mode); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO guide_messages (id, conversation_id, user_id, role, text, mode, place_ids)
			VALUES ($1,$2,$3,'assistant',$4,$5,$6)`, msgID, conv, uid, answer, mode, placeIDs); err != nil {
			return err
		}
		last := []rune(answer)
		if len(last) > 160 {
			last = append(last[:157], '…')
		}
		_, err := tx.Exec(ctx, `UPDATE guide_conversations SET message_count = message_count + 2, last_text = $2, updated_at = now(),
			city_id = COALESCE(NULLIF($3,''), city_id) WHERE id = $1`, conv, string(last), req.CityID)
		return err
	})
}

type conversationDTO struct {
	ID           uuid.UUID `json:"id"`
	Title        string    `json:"title"`
	LastText     string    `json:"lastText"`
	MessageCount int       `json:"messageCount"`
	CityID       *string   `json:"cityId"`
	PlaceID      *string   `json:"placeId"` // Lens'dan boshlangan suhbat joyi
	CreatedAt    time.Time `json:"createdAt"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

// GET /guide/conversations — foydalanuvchining suhbatlari, eng yangisi birinchi.
func (s *Server) listConversations(w http.ResponseWriter, r *http.Request) {
	off, ok := decodeCursor(r.URL.Query().Get("cursor"))
	if !ok {
		writeValidation(w, r, fieldErrors{"cursor": "invalid"})
		return
	}
	rows, err := s.store.DB.Query(r.Context(), `SELECT id, title, last_text, message_count, city_id, place_id, created_at, updated_at
		FROM guide_conversations WHERE user_id = $1 ORDER BY updated_at DESC, id DESC LIMIT 30 OFFSET $2`, userOf(r), off)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	defer rows.Close()
	items := []conversationDTO{}
	for rows.Next() {
		var c conversationDTO
		if err := rows.Scan(&c.ID, &c.Title, &c.LastText, &c.MessageCount, &c.CityID, &c.PlaceID, &c.CreatedAt, &c.UpdatedAt); err != nil {
			s.internalError(w, r, err)
			return
		}
		items = append(items, c)
	}
	var next *string
	if len(items) == 30 {
		next = encodeCursor(off + 30)
	}
	writeJSON(w, http.StatusOK, page[conversationDTO]{Items: items, NextCursor: next})
}

// GET /guide/conversations/{id} — suhbat va barcha xabarlar (tartib bilan), yordamchi javoblarida joy kartochkalari.
func (s *Server) getConversation(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, r, http.StatusNotFound, "conversation_not_found", false)
		return
	}
	var c conversationDTO
	err = s.store.DB.QueryRow(ctx, `SELECT id, title, last_text, message_count, city_id, place_id, created_at, updated_at
		FROM guide_conversations WHERE id = $1 AND user_id = $2`, id, userOf(r)).
		Scan(&c.ID, &c.Title, &c.LastText, &c.MessageCount, &c.CityID, &c.PlaceID, &c.CreatedAt, &c.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		writeError(w, r, http.StatusNotFound, "conversation_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	rows, err := s.store.DB.Query(ctx, `SELECT id, role, text, place_ids, mode, created_at FROM guide_messages
		WHERE conversation_id = $1 ORDER BY seq`, id)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	type msg struct {
		ID        uuid.UUID         `json:"id"`
		Role      string            `json:"role"`
		Text      string            `json:"text"`
		Mode      *string           `json:"mode,omitempty"`
		PlaceIDs  []string          `json:"placeIds"`
		Places    []placeSummaryDTO `json:"places"`
		CreatedAt time.Time         `json:"createdAt"`
	}
	out := []msg{}
	var all []string
	for rows.Next() {
		var m msg
		if err := rows.Scan(&m.ID, &m.Role, &m.Text, &m.PlaceIDs, &m.Mode, &m.CreatedAt); err != nil {
			rows.Close()
			s.internalError(w, r, err)
			return
		}
		all = append(all, m.PlaceIDs...)
		out = append(out, m)
	}
	rows.Close()
	places, err := s.store.PlacesByIDs(ctx, all, i18n.Chain(langOf(r)))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	for i := range out {
		out[i].Places = []placeSummaryDTO{}
		for _, pid := range out[i].PlaceIDs {
			if p, ok := places[pid]; ok && p.Status == "published" {
				out[i].Places = append(out[i].Places, s.summaryDTO(p, tashkentLoc()))
			}
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"conversation": c, "conversationId": id.String(), "messages": out})
}

// PATCH /guide/conversations/{id} {title}
func (s *Server) renameConversation(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Title string `json:"title"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	if n := utf8.RuneCountInString(req.Title); n < 1 || n > 120 {
		writeValidation(w, r, fieldErrors{"title": "1..120 chars"})
		return
	}
	id, _ := uuid.Parse(r.PathValue("id"))
	tag, err := s.store.DB.Exec(r.Context(), `UPDATE guide_conversations SET title = $3 WHERE id = $1 AND user_id = $2`, id, userOf(r), req.Title)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if tag.RowsAffected() == 0 {
		writeError(w, r, http.StatusNotFound, "conversation_not_found", false)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// DELETE /guide/conversations/{id} — suhbat va xabarlari butunlay o'chiriladi.
func (s *Server) deleteConversation(w http.ResponseWriter, r *http.Request) {
	id, _ := uuid.Parse(r.PathValue("id"))
	var n int64
	err := pgx.BeginFunc(r.Context(), s.store.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `DELETE FROM guide_conversations WHERE id = $1 AND user_id = $2`, id, userOf(r))
		if err != nil {
			return err
		}
		n = tag.RowsAffected()
		_, err = tx.Exec(r.Context(), `DELETE FROM guide_messages WHERE conversation_id = $1 AND user_id = $2`, id, userOf(r))
		return err
	})
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if n == 0 {
		writeError(w, r, http.StatusNotFound, "conversation_not_found", false)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// guideTrip — marshrutning AI uchun ixcham ko'rinishi (Trip javobidan: nomlar, vaqtlar, narxlar so'ralgan tilda).
func (s *Server) guideTrip(r *http.Request, t store.Trip) (*assistant.TripInfo, error) {
	dto, err := s.buildTrip(r, t)
	if err != nil {
		return nil, err
	}
	ti := &assistant.TripInfo{ID: dto.ID, CityID: dto.CityID, Title: dto.Title, StartDate: dto.StartDate,
		StartLabel: dto.Prefs.StartLabel, StartKind: dto.Prefs.StartKind}
	leg := func(tr *domain.Transit) string {
		if tr == nil {
			return ""
		}
		out := tr.Mode + " " + strconv.Itoa(tr.DurationMin) + " min"
		if tr.Fare != nil {
			out += ", " + strconv.FormatInt(tr.Fare.Amount, 10) + " UZS (whole car)"
		}
		return out
	}
	var ids []string
	for _, d := range dto.Days {
		td := assistant.TripDay{Day: d.Index + 1, Date: d.Date, CostUZS: d.EstimatedCost.Amount, Stops: []assistant.TripStop{}}
		if dt, err := time.Parse(time.DateOnly, d.Date); err == nil {
			td.Weekday = dt.Weekday().String()[:3]
		}
		if d.StartLeg != nil {
			td.Start = leg(d.StartLeg)
		}
		for i, st := range d.Stops {
			x := assistant.TripStop{Arrive: st.ArriveAt, Kind: string(st.Kind), Minutes: st.DurationMin, Status: st.Status, Reason: st.Reason}
			if i > 0 || d.StartLeg == nil {
				x.Getting = leg(st.TransitFromPrev)
			}
			if st.Place != nil {
				x.Name, x.PlaceID, x.Category = st.Place.Name, st.Place.ID, st.Place.Category
				x.New = st.Place.Novelty != domain.NoveltyIconic && !st.Place.IsPartner
				ids = append(ids, st.Place.ID)
			}
			td.Stops = append(td.Stops, x)
		}
		ti.Days = append(ti.Days, td)
	}
	extra := map[string]any{"total_cost_per_person_uzs": dto.Totals.EstimatedCost.Amount, "places": dto.Totals.Places,
		"little_known_places": dto.Totals.NewPlaces, "walking_m": dto.Totals.WalkingM, "interests": dto.Prefs.Interests,
		"pace": dto.Prefs.Pace, "preparation_done": dto.Prep}
	if dto.Prefs.BudgetPerDay != nil {
		extra["budget_per_day_uzs"] = *dto.Prefs.BudgetPerDay
	}
	if dto.Arrival != nil {
		extra["arrival"] = dto.Arrival
		if dto.Totals.ArrivalCost != nil {
			extra["arrival_cost_per_person_uzs"] = dto.Totals.ArrivalCost.Amount
		}
	}
	ti.Extra = extra
	places, err := s.store.PlacesByIDs(r.Context(), ids, i18n.Chain(langOf(r)))
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if p, ok := places[id]; ok {
			ti.Places = append(ti.Places, p)
		}
	}
	return ti, nil
}
