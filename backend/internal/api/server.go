// Package api — HTTP qatlami: router, middleware, handlerlar. Biznes mantiq planner/domain da.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"runtime/debug"
	"slices"
	"strings"
	"time"
	"yoldosh/internal/assistant"
	"yoldosh/internal/pricing"
	"yoldosh/internal/speech"

	"github.com/google/uuid"

	"yoldosh/internal/auth"
	"yoldosh/internal/diary"
	"yoldosh/internal/fx"
	"yoldosh/internal/geo"
	"yoldosh/internal/i18n"
	"yoldosh/internal/livefill"
	"yoldosh/internal/mail"
	"yoldosh/internal/media"
	"yoldosh/internal/platform"
	"yoldosh/internal/store"
	"yoldosh/internal/weather"
)

type Server struct {
	cfg     platform.Config
	store   *store.Store
	signer  *auth.Signer
	limiter *Limiter
	media   media.Store
	weather weather.Source
	geo     *geo.Nominatim
	story   diary.Writer
	mailer  mail.Sender
	google  auth.GoogleVerifier
	apple   auth.AppleVerifier
	appleTk auth.AppleTokens
	images  fs.FS // katalog rasmlari (/static/places/{file}); nil bo'lsa 404
	cityImg fs.FS // shahar muqovalari (/static/cities/{file}); nil bo'lsa 404
	now     func() time.Time
	ai      assistant.Model // nil — kalit yo'q, Fallback
	lens    *pricing.Groq   // nil — kalit yo'q (/lens/identify 503)
	markets *pricing.Searcher
	fx      *fx.CBU // Markaziy bank valyuta kursi (AI: get_exchange_rate)
	// intentAI — "Aqlli yig'ish" gapini tushunish (Groq JSON); nil — faqat kalit so'zlar
	intentAI *assistant.Groq
	// sights — viloyat kartasidagi son (ilova ro'yxati bilan bir xil), 15 daqiqalik kesh
	sights sightCounter
	stt    *speech.STT       // nil — STT yo'q (503)
	live   livefill.Provider // nil — Google Places kaliti yo'q (joy ochilganda jonli boyitish o'chiq)
	// Lens vision va joy moslash natijalari keshi (rasm xeshi + joylashuv), 6 soat
	lensCache *lensMemo
}

// SetImages — katalog rasmlari manbasi (cmd/api binar ichidagi static.Places() ni beradi).
func (s *Server) SetImages(f fs.FS) { s.images = f }

// SetCityImages — shahar muqovalari manbasi (cmd/api binar ichidagi static.Cities() ni beradi).
func (s *Server) SetCityImages(f fs.FS) { s.cityImg = f }

func NewServer(cfg platform.Config, st *store.Store) *Server {
	if cfg.WebBaseURL == "" {
		cfg.WebBaseURL = platform.DefaultWebBaseURL
	}
	s := &Server{cfg: cfg, store: st, limiter: NewLimiter(),
		media: media.Local{Dir: cfg.UploadDir, BaseURL: cfg.PublicBaseURL}, weather: weather.NewOpenMeteo(), fx: fx.NewCBU(), geo: geo.New(), story: diary.Template{}, now: time.Now, lensCache: newLensMemo()}
	s.signer = auth.NewSigner(cfg.TokenSecret, func() time.Time { return s.now() })
	s.lens = pricing.NewGroq(cfg.GroqKey, cfg.LensVisionModel)
	s.markets = pricing.NewSearcher(cfg.MarketProxy, cfg.MarketFetchURL)
	s.loadUzumToken(cfg.UzumBearer) // diskdagi (admin yangilagan) yoki env tokeni — qaysisi yangiroq
	s.stt = speech.New(cfg.STTRelaySocket, cfg.STTKotibURL, cfg.GroqKey)
	s.live = livefill.New(cfg.GooglePlacesKey)
	if s.live != nil {
		slog.Info("jonli boyitish yoqildi (joy ochilganda rasm/reyting)", "manba", s.live.Source())
	}
	s.ai = assistant.New(cfg.AnthropicKey, cfg.GroqKey, cfg.AIModel, cfg.AIEffort)
	s.intentAI = assistant.NewGroq(cfg.GroqKey, "")
	if s.ai != nil {
		slog.Info("AI yordamchi yoqildi", "model", s.ai.Name())
	}
	s.google = auth.NewGoogleJWKS(cfg.GoogleClientIDs)
	s.apple = auth.NewAppleJWKS(cfg.AppleClientIDs)
	appleTk, err := auth.NewAppleClient(cfg.AppleTeamID, cfg.AppleKeyID, firstOr(cfg.AppleClientIDs, ""), cfg.ApplePrivateKey)
	if err != nil {
		slog.Warn("Apple kaliti o'qilmadi: Apple tokenlarini bekor qilish o'chiq", "err", err)
	}
	s.appleTk = appleTk
	switch {
	case cfg.SMTPHost != "":
		s.mailer = mail.SMTP{Host: cfg.SMTPHost, Port: cfg.SMTPPort, User: cfg.SMTPUser, Password: cfg.SMTPPassword, From: cfg.MailFrom}
	case cfg.MailDevLog:
		s.mailer = mail.DevLog{}
	default:
		s.mailer = mail.SMTP{} // sozlanmagan: /auth/email/start 503 qaytaradi
	}
	return s
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// Ochiq (anonim) endpointlar IP bo'yicha cheklanadi. Web sayt (Vercel SSR) ko'p tashrif buyuruvchining so'rovini
	// bitta IP dan yuboradi — shuning uchun limit kengroq. Kirgan foydalanuvchilar o'z limitida (120/daq).
	pub := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.rate("public", 600, h)) }
	user := func(pattern string, h http.HandlerFunc) {
		mux.Handle(pattern, s.requireUser(s.rate("general", 120, h)))
	}

	mux.HandleFunc("GET /healthz", s.health)
	mux.HandleFunc("GET /static/ph/{file}", s.placeholder)
	mux.HandleFunc("GET /static/places/{file}", s.placeImage)
	mux.HandleFunc("GET /static/cities/{file}", s.cityImage)

	mux.Handle("POST /api/v1/auth/device", s.rateIP("auth", 30, http.HandlerFunc(s.authDevice)))
	mux.Handle("POST /api/v1/auth/email/start", s.rateIP("email-start", 5, http.HandlerFunc(s.emailStart)))
	mux.Handle("POST /api/v1/auth/email/verify", s.rateIP("email-verify", 10, http.HandlerFunc(s.emailVerify)))
	mux.Handle("POST /api/v1/auth/google", s.rateIP("auth-google", 20, http.HandlerFunc(s.googleLogin)))
	mux.Handle("POST /api/v1/auth/apple", s.rateIP("auth-apple", 20, http.HandlerFunc(s.appleLogin)))
	mux.Handle("POST /api/v1/auth/refresh", s.rateIP("auth-refresh", 30, http.HandlerFunc(s.refreshSession)))
	mux.Handle("POST /api/v1/auth/logout", s.rateIP("auth-refresh", 30, http.HandlerFunc(s.logout)))
	user("POST /api/v1/auth/logout-all", s.logoutAll)
	mux.Handle("POST /api/v1/auth/register", s.rateIP("auth-register", 5, http.HandlerFunc(s.register)))
	mux.Handle("POST /api/v1/auth/register/verify", s.rateIP("email-verify", 10, http.HandlerFunc(s.registerVerify)))
	mux.Handle("POST /api/v1/auth/login", s.rateIP("auth-login", 10, http.HandlerFunc(s.passwordLogin)))
	mux.Handle("POST /api/v1/auth/password/forgot", s.rateIP("email-start", 5, http.HandlerFunc(s.passwordForgot)))
	mux.Handle("POST /api/v1/auth/password/reset", s.rateIP("email-verify", 10, http.HandlerFunc(s.passwordReset)))
	user("POST /api/v1/auth/password", s.changePassword)
	user("DELETE /api/v1/me", s.deleteMe)
	user("GET /api/v1/me", s.getMe)
	user("PATCH /api/v1/me", s.patchMe)

	pub("GET /api/v1/cities", s.listCities)
	pub("GET /api/v1/places", s.listPlaces)
	pub("GET /api/v1/places/{id}", s.getPlace)
	pub("GET /api/v1/places/{id}/reviews", s.placeReviews)
	mux.Handle("GET /api/v1/places/{id}/guide", s.optionalUser(s.rate("public", 600, http.HandlerFunc(s.placeGuide))))
	mux.Handle("GET /api/v1/places/{id}/nearby", s.optionalUser(s.rate("public", 600, http.HandlerFunc(s.placeNearby))))
	pub("GET /api/v1/discover/nearby", s.discoverNearby)
	mux.Handle("GET /api/v1/explore", s.optionalUser(s.rate("public", 600, http.HandlerFunc(s.explore))))
	mux.Handle("GET /api/v1/places/{id}/live", s.rateIP("live", 30, http.HandlerFunc(s.placeLive)))
	pub("GET /api/v1/geofences", s.geofences)
	pub("GET /api/v1/prices", s.listPrices)
	mux.Handle("POST /api/v1/prices/reports", s.optionalUser(s.rate("price-report", 10, http.HandlerFunc(s.reportPrice))))
	// Bozor narxi (matn bo'yicha): tashqi marketlarga chiqadi — IP bo'yicha qattiqroq cheklov.
	mux.Handle("GET /api/v1/prices/market", s.rateIP("price-market", 30, http.HandlerFunc(s.priceMarket)))
	pub("GET /api/v1/events", s.listEvents)
	pub("GET /api/v1/services", s.listServices)
	pub("GET /api/v1/stays", s.listStays)
	pub("GET /api/v1/stays/{id}", s.getStay)
	pub("GET /api/v1/cities/{id}/emergency", s.emergency)
	mux.Handle("GET /api/v1/cities/{id}/offline-pack", s.rateIP("offline", 30, http.HandlerFunc(s.offlinePack)))

	mux.Handle("POST /api/v1/trips", s.requireUser(s.rate("trips", 6, http.HandlerFunc(s.createTrip))))
	user("GET /api/v1/trips", s.listTrips)
	user("GET /api/v1/trips/{id}", s.getTrip)
	user("DELETE /api/v1/trips/{id}", s.deleteTrip)
	user("POST /api/v1/trips/{id}/stops", s.addStop)
	user("DELETE /api/v1/trips/{id}/stops/{stopId}", s.deleteStop)
	user("POST /api/v1/trips/{id}/stops/{stopId}/swap", s.swapStop)
	user("PATCH /api/v1/trips/{id}/stops/{stopId}", s.patchStop)
	user("POST /api/v1/trips/{id}/stops/{stopId}/move", s.moveStop)
	mux.Handle("POST /api/v1/trips/{id}/replan", s.requireUser(s.rate("replan", 20, http.HandlerFunc(s.replanTrip))))
	user("POST /api/v1/visits", s.addVisit)
	mux.Handle("POST /api/v1/speech/stt", s.requireUser(s.rate("stt", 20, http.HandlerFunc(s.speechSTT))))
	mux.Handle("POST /api/v1/lens/identify", s.requireUser(s.rate("lens", 10, http.HandlerFunc(s.lensIdentify))))
	mux.Handle("POST /api/v1/guide/chat", s.requireUser(s.rate("guide-chat", 15, http.HandlerFunc(s.guideChat))))
	user("GET /api/v1/guide/conversations", s.listConversations)
	user("GET /api/v1/guide/conversations/{id}", s.getConversation)
	user("PATCH /api/v1/guide/conversations/{id}", s.renameConversation)
	user("DELETE /api/v1/guide/conversations/{id}", s.deleteConversation)
	mux.Handle("POST /api/v1/places/suggest", s.requireUser(s.rate("suggest", 5, http.HandlerFunc(s.suggestPlace))))
	mux.Handle("POST /api/v1/smart/intent", s.optionalUser(s.rate("smart-intent", 30, http.HandlerFunc(s.smartIntent))))
	mux.Handle("POST /api/v1/places/suggest/media", s.requireUser(s.rate("suggest-media", 30, http.HandlerFunc(s.uploadSuggestMedia))))
	user("GET /api/v1/me/saved", s.listSaved)
	user("PUT /api/v1/me/saved/{placeId}", s.setSaved(true))
	user("DELETE /api/v1/me/saved/{placeId}", s.setSaved(false))
	user("GET /api/v1/me/blocks", s.listBlocks)
	user("POST /api/v1/me/blocks", s.blockUser)
	user("DELETE /api/v1/me/blocks/{authorId}", s.unblockUser)
	user("POST /api/v1/groups", s.createGroup)
	user("GET /api/v1/groups", s.listGroups)
	mux.Handle("POST /api/v1/groups/join", s.requireUser(s.rate("group-join", 10, http.HandlerFunc(s.joinGroup))))
	user("GET /api/v1/groups/{id}", s.getGroup)
	user("PATCH /api/v1/groups/{id}/me", s.patchGroupMe)
	user("POST /api/v1/groups/{id}/votes", s.voteGroup)
	user("DELETE /api/v1/groups/{id}/members/me", s.leaveGroup)
	mux.Handle("POST /api/v1/groups/{id}/trip", s.requireUser(s.rate("trips", 6, http.HandlerFunc(s.groupTrip))))

	// Paketlar (likopcha): o'ziga mos joylarni yig'ish, ulashish, safarga aylantirish, ko'chirib olish.
	user("POST /api/v1/packages", s.createPackage)
	user("GET /api/v1/packages", s.listPackages)
	user("GET /api/v1/packages/public", s.publicPackages)
	user("GET /api/v1/packages/{id}", s.getPackage)
	user("PATCH /api/v1/packages/{id}", s.patchPackage)
	user("DELETE /api/v1/packages/{id}", s.deletePackage)
	user("POST /api/v1/packages/{id}/places", s.addPackagePlace)
	user("DELETE /api/v1/packages/{id}/places/{placeId}", s.removePackagePlace)
	user("PUT /api/v1/packages/{id}/order", s.reorderPackagePlaces)
	mux.Handle("POST /api/v1/packages/{id}/report", s.requireUser(s.rate("report", 10, http.HandlerFunc(s.reportPackage))))
	mux.Handle("POST /api/v1/packages/{id}/copy", s.requireUser(s.rate("general", 120, http.HandlerFunc(s.copyPackage))))
	mux.Handle("POST /api/v1/packages/{id}/trip", s.requireUser(s.rate("trips", 6, http.HandlerFunc(s.packageTrip))))

	// sayohat kundaligi
	mux.Handle("POST /api/v1/diary/photos", s.requireUser(s.rate("photos", 60, http.HandlerFunc(s.uploadDiaryPhoto))))
	user("DELETE /api/v1/diary/photos/{id}", s.deleteDiaryPhoto)
	user("GET /api/v1/trips/{id}/days/{idx}/photos", s.dayPhotos)
	mux.Handle("POST /api/v1/trips/{id}/days/{idx}/diary", s.requireUser(s.rate("diary", 20, http.HandlerFunc(s.createDiary))))
	user("GET /api/v1/trips/{id}/days/{idx}/diary", s.getDayDiary)
	user("GET /api/v1/diary/{entryId}", s.getDiary)
	user("PATCH /api/v1/diary/{entryId}", s.patchDiary)
	mux.Handle("POST /api/v1/diary/{entryId}/regenerate", s.requireUser(s.rate("diary", 20, http.HandlerFunc(s.regenerateDiary))))
	user("POST /api/v1/diary/{entryId}/publish", s.publishDiary)
	user("POST /api/v1/diary/{entryId}/shares", s.recordShare)
	user("GET /api/v1/diary/{entryId}/share-card", s.shareCard)
	user("POST /api/v1/me/push-token", s.setPushToken)

	// lenta
	mux.Handle("GET /api/v1/feed", s.optionalUser(s.rate("public", 600, http.HandlerFunc(s.feed))))
	mux.Handle("GET /api/v1/posts/{id}", s.optionalUser(s.rate("public", 600, http.HandlerFunc(s.getPost))))
	user("POST /api/v1/posts/{id}/like", s.likePost(true))
	user("DELETE /api/v1/posts/{id}/like", s.likePost(false))
	mux.Handle("POST /api/v1/posts/{id}/report", s.requireUser(s.rate("report", 10, http.HandlerFunc(s.reportPost))))
	user("DELETE /api/v1/posts/{id}", s.deletePost)
	mux.Handle("GET /s/{slug}", s.rateIP("public", 120, http.HandlerFunc(s.publicPost)))
	mux.Handle("GET /s/{slug}/card.png", s.rateIP("public-card", 60, http.HandlerFunc(s.publicCard)))

	mux.HandleFunc("GET /uploads/{file}", s.serveUpload)
	adm := func(pattern string, h http.HandlerFunc) { mux.Handle(pattern, s.requireAdmin(s.rate("admin", 300, h))) }
	mux.Handle("POST /api/v1/admin/auth/login", s.rateIP("admin-login", 10, http.HandlerFunc(s.adminLogin)))
	mux.Handle("POST /api/v1/admin/auth/forgot", s.rateIP("admin-forgot", 5, http.HandlerFunc(s.adminForgot)))
	mux.Handle("POST /api/v1/admin/auth/reset", s.rateIP("admin-reset", 10, http.HandlerFunc(s.adminReset)))
	adm("POST /api/v1/admin/auth/password", s.adminChangePassword)
	adm("GET /api/v1/admin/me", s.adminMe)
	adm("GET /api/v1/admin/places", s.adminListPlaces)
	adm("POST /api/v1/admin/places", s.adminCreatePlace)
	adm("GET /api/v1/admin/places/{id}", s.adminGetPlace)
	adm("PATCH /api/v1/admin/places/{id}", s.adminPatchPlace)
	adm("POST /api/v1/admin/places/{id}/submit", s.changeStatus("pending", "draft", "rejected"))
	adm("POST /api/v1/admin/places/{id}/publish", s.changeStatus("published", "draft", "pending", "rejected"))
	adm("POST /api/v1/admin/places/{id}/reject", s.changeStatus("rejected", "draft", "pending"))
	adm("POST /api/v1/admin/places/{id}/unpublish", s.changeStatus("draft", "published"))
	adm("PUT /api/v1/admin/places/{id}/rules", s.adminPutRules)
	mux.Handle("POST /api/v1/admin/places/{id}/images", s.requireAdmin(s.rate("admin-upload", 30, http.HandlerFunc(s.adminUploadImage))))
	adm("GET /api/v1/admin/analytics/novelty", s.adminNovelty)
	adm("GET /api/v1/admin/posts", s.adminPosts)
	// Ichki AI tozalovchi (X-Cleaner-Key; CLEANER_KEY o'rnatilmagan bo'lsa o'chiq)
	mux.Handle("POST /api/v1/internal/suggest", s.requireBot(s.botSuggest))
	mux.Handle("GET /api/v1/internal/clean/pending", s.requireCleaner(s.cleanPending))
	mux.Handle("POST /api/v1/internal/clean/results", s.requireCleaner(s.cleanResults))
	adm("GET /api/v1/admin/integrations/uzum", s.adminUzumStatus)
	adm("POST /api/v1/admin/integrations/uzum", s.adminSetUzumToken)
	// Bookmarklet: uzum.uz sahifasidan tokenni maxfiy kalit bilan yuboradi (admin kirishsiz). Oddiy so'rov
	// (text/plain) — CORS preflight bo'lmaydi; handler javobga uzum.uz origin'ini o'zi qo'yadi.
	mux.Handle("POST /api/v1/integrations/uzum/refresh", s.rateIP("uzum-refresh", 30, http.HandlerFunc(s.uzumRefresh)))
	adm("GET /api/v1/admin/discoveries", s.adminListDiscoveries)
	adm("POST /api/v1/admin/discoveries/{id}/approve", s.adminApproveDiscovery)
	adm("POST /api/v1/admin/discoveries/{id}/reject", s.adminRejectDiscovery)
	adm("POST /api/v1/admin/discoveries/run", s.adminRunDiscovery)
	adm("GET /api/v1/admin/stays", s.adminListStays)
	adm("PATCH /api/v1/admin/stays/{id}", s.adminPatchStay)
	adm("POST /api/v1/admin/services", s.adminCreateService)
	adm("PATCH /api/v1/admin/services/{id}", s.adminPatchService)
	adm("DELETE /api/v1/admin/services/{id}", s.adminDeleteService)
	adm("POST /api/v1/admin/posts/{id}/hide", s.adminPostStatus("hidden"))
	adm("POST /api/v1/admin/posts/{id}/restore", s.adminPostStatus("visible"))
	adm("GET /api/v1/admin/packages", s.adminPackages)
	adm("POST /api/v1/admin/packages/{id}/hide", s.adminPackageHidden(true))
	adm("POST /api/v1/admin/packages/{id}/restore", s.adminPackageHidden(false))
	adm("GET /api/v1/admin/blocks", s.adminBlocks)

	// daromad funksiyalari (docs/MONETIZATION.md)
	pub("GET /api/v1/routes/intercity", s.listIntercity)
	mux.Handle("GET /api/v1/offers", s.optionalUser(s.rate("general", 120, http.HandlerFunc(s.listOffers))))
	mux.Handle("POST /api/v1/offers/{id}/impressions", s.optionalUser(s.rate("impressions", 60, http.HandlerFunc(s.offerImpressions))))
	for _, p := range []string{"GET /r/{clickId}", "GET /api/v1/r/{clickId}"} {
		mux.Handle(p, s.rateIP("click", 60, http.HandlerFunc(s.offerClick)))
	}
	// Story havolasi saytda (safar.e-investment.uz/s/p/...), sayt serveri shu yerga so'raydi (bitta IP): limit kengroq.
	// Ildizdagi /s/p/ ishlatilmaydi: /s/{slug}/card.png bilan to'qnashadi.
	mux.Handle("GET /api/v1/s/p/{placeId}", s.rateIP("story-link", 600, http.HandlerFunc(s.storyLink)))
	user("PATCH /api/v1/trips/{id}", s.patchTrip)
	mux.Handle("POST /api/v1/stories", s.requireUser(s.rate("stories", 30, http.HandlerFunc(s.createStory))))
	mux.Handle("POST /api/v1/stories/{shareId}/shared", s.requireUser(s.rate("stories", 30, http.HandlerFunc(s.storyShared))))
	user("GET /api/v1/me/codes", s.myCodes)
	mux.Handle("POST /api/v1/partners/conversions", s.requirePartner(true, s.ratePartner("conversions", 600, http.HandlerFunc(s.partnerConversion))))
	mux.Handle("GET /api/v1/partner/me/stats", s.requirePartner(false, s.ratePartner("partner", 60, http.HandlerFunc(s.partnerStats))))
	mux.Handle("POST /api/v1/partner/codes/redeem", s.requirePartner(false, s.ratePartner("redeem", 30, http.HandlerFunc(s.redeemCode))))
	mux.Handle("GET /api/v1/insights/summary", s.requireInsights(s.rate("insights", 30, http.HandlerFunc(s.insightsSummary))))
	mux.Handle("GET /api/v1/insights/export", s.requireInsights(s.rate("insights", 30, http.HandlerFunc(s.insightsExport))))
	adm("GET /api/v1/admin/partners", s.adminOnly(s.adminListPartners))
	adm("POST /api/v1/admin/partners", s.adminOnly(s.adminCreatePartner))
	adm("PATCH /api/v1/admin/partners/{id}", s.adminOnly(s.adminPatchPartner))
	adm("GET /api/v1/admin/partners/{id}/keys", s.adminOnly(s.adminListPartnerKeys))
	adm("POST /api/v1/admin/partners/{id}/keys", s.adminOnly(s.adminCreatePartnerKey))
	adm("DELETE /api/v1/admin/partners/{id}/keys/{keyId}", s.adminOnly(s.adminRevokePartnerKey))
	adm("GET /api/v1/admin/offers", s.adminOnly(s.adminListOffers))
	adm("POST /api/v1/admin/offers", s.adminOnly(s.adminCreateOffer))
	adm("PATCH /api/v1/admin/offers/{id}", s.adminOnly(s.adminPatchOffer))
	adm("PUT /api/v1/admin/users/{id}/role", s.adminOnly(s.adminSetUserRole))

	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, r, http.StatusNotFound, "not_found", false)
	})

	return s.recoverer(s.securityHeaders(s.logRequests(s.cors(s.withLang(mux)))))
}

// securityHeaders — barcha javoblarga himoya sarlavhalari (defense-in-depth):
// nosniff (MIME-sniffing yo'q), DENY (iframe'ga joylab bo'lmaydi — clickjacking yo'q), referrer yuborilmaydi.
func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.store.DB.Ping(ctx); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "db_down"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ---------- kontekst ----------

type ctxKey int

const (
	keyLang ctxKey = iota
	keyUser
	keyRole
	keyReqID
)

func langOf(r *http.Request) string {
	if l, ok := r.Context().Value(keyLang).(string); ok {
		return l
	}
	return "en"
}

func userOf(r *http.Request) string {
	u, _ := r.Context().Value(keyUser).(string)
	return u
}

// ---------- middleware ----------

func (s *Server) withLang(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lang := i18n.FromHeader(r.Header.Get("Accept-Language"))
		w.Header().Add("Vary", "Accept-Language")
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), keyLang, lang)))
	})
}

func (s *Server) requireUser(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		tok, ok := strings.CutPrefix(h, "Bearer ")
		if !ok || tok == "" {
			writeError(w, r, http.StatusUnauthorized, "unauthorized", false)
			return
		}
		c, err := s.signer.Verify(tok)
		if err != nil {
			writeError(w, r, http.StatusUnauthorized, "unauthorized", false)
			return
		}
		if ok, err := s.store.UserExists(r.Context(), c.Subject); err != nil || !ok {
			writeError(w, r, http.StatusUnauthorized, "unauthorized", false)
			return
		}
		ctx := context.WithValue(r.Context(), keyUser, c.Subject)
		ctx = context.WithValue(ctx, keyRole, c.Role)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) rate(bucket string, perMin int, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := userOf(r)
		if key == "" {
			key = s.clientIP(r)
		}
		if wait, ok := s.limiter.Allow(bucket+":"+key, perMin); !ok {
			w.Header().Set("Retry-After", wait)
			writeError(w, r, http.StatusTooManyRequests, "rate_limited", true)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) rateIP(bucket string, perMin int, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wait, ok := s.limiter.Allow(bucket+":"+s.clientIP(r), perMin); !ok {
			w.Header().Set("Retry-After", wait)
			writeError(w, r, http.StatusTooManyRequests, "rate_limited", true)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// clientIP — limit kaliti. So'rov ishonchli proksidan (TRUSTED_PROXIES) kelsa X-Forwarded-For o'ngdan chapga
// o'qiladi va birinchi ishonchsiz manzil olinadi: mijoz o'zi yozgan chap qismi bilan limitni aldab bo'lmaydi.
// Aks holda RemoteAddr.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if !s.trusted(host) {
		return host
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		h := strings.TrimSpace(hops[i])
		if h == "" {
			continue
		}
		if _, err := netip.ParseAddr(h); err != nil {
			break // buzilgan sarlavha: oxirgi ishonchli hop qoladi
		}
		if !s.trusted(h) {
			return h
		}
		host = h
	}
	return host
}

func (s *Server) trusted(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	a = a.Unmap()
	for _, p := range s.cfg.TrustedProxies {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

func (s *Server) cors(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if o := r.Header.Get("Origin"); o != "" && slices.Contains(s.cfg.CORSOrigins, o) {
			w.Header().Set("Access-Control-Allow-Origin", o)
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept-Language, If-None-Match, X-Partner-Key, X-AI-Consent")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Max-Age", "600")
			w.Header().Set("Access-Control-Expose-Headers", "ETag, Retry-After, X-Request-Id")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) { r.status = code; r.ResponseWriter.WriteHeader(code) }

// Unwrap — http.ResponseController (Flush, SSE) ichki writer ga yetib borishi uchun.
func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		id := r.Header.Get("X-Request-Id")
		if id == "" || len(id) > 64 {
			id = uuid.NewString()
		}
		w.Header().Set("X-Request-Id", id)
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		next.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), keyReqID, id)))
		// Koordinatalar loglarga yozilmaydi: faqat yo'l, so'rov parametrlarisiz.
		slog.Info("http", "method", r.Method, "path", r.URL.Path, "status", rec.status,
			"ms", time.Since(start).Milliseconds(), "req", id)
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler {
					panic(v)
				}
				slog.Error("panic", "err", v, "stack", string(debug.Stack()))
				writeError(w, r, http.StatusInternalServerError, "internal", true)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// ---------- javob yordamchilari ----------

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type apiError struct {
	Code      string            `json:"code"`
	Message   string            `json:"message"`
	Retryable bool              `json:"retryable"`
	Fields    map[string]string `json:"fields,omitempty"`
}

func writeError(w http.ResponseWriter, r *http.Request, status int, code string, retryable bool) {
	writeJSON(w, status, map[string]apiError{"error": {Code: code, Message: i18n.T(langOf(r), code), Retryable: retryable}})
}

// fieldErrors — validatsiya xatolari (maydon → sabab, ingliz tilida, dasturchi uchun).
type fieldErrors map[string]string

func (f fieldErrors) add(field, msg string) { f[field] = msg }

func writeValidation(w http.ResponseWriter, r *http.Request, f fieldErrors) {
	writeJSON(w, http.StatusBadRequest, map[string]apiError{"error": {
		Code: "validation_failed", Message: i18n.T(langOf(r), "validation_failed"), Fields: f}})
}

func (s *Server) internalError(w http.ResponseWriter, r *http.Request, err error) {
	id, _ := r.Context().Value(keyReqID).(string)
	slog.Error("internal", "err", err, "path", r.URL.Path, "req", id)
	writeError(w, r, http.StatusInternalServerError, "internal", true)
}

// decodeJSON — tana hajmi cheklangan, noma'lum maydonlar rad etiladi.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeValidation(w, r, fieldErrors{"body": err.Error()})
		return false
	}
	return true
}

func isNotFound(err error) bool { return errors.Is(err, store.ErrNotFound) }

func firstOr(xs []string, def string) string {
	if len(xs) > 0 {
		return xs[0]
	}
	return def
}
