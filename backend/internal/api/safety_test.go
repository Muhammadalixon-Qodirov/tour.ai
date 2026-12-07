package api

import (
	"context"
	"errors"
	"slices"
	"testing"

	"yoldosh/internal/auth"
)

type fakeApple struct{ id auth.AppleIdentity }

func (f fakeApple) Verify(_ context.Context, tok, nonce string) (auth.AppleIdentity, error) {
	if tok != "valid-apple-token" || nonce != "n1" {
		return auth.AppleIdentity{}, errors.New("bad token")
	}
	return f.id, nil
}

func TestAppleLogin(t *testing.T) {
	orig := testAPI.apple
	defer func() { testAPI.apple = orig }()
	testAPI.limiter = NewLimiter()
	testAPI.apple = fakeApple{auth.AppleIdentity{Sub: "001.apple-sub", Email: "abc@privaterelay.appleid.com", EmailVerified: true}}
	var e struct{ Error apiError }

	anon := newClient(t, "apple-device-0001")
	mkTrip(t, anon, map[string]any{"cityId": "bukhara", "startDate": "2026-12-02", "days": 1})
	var me meDTO
	anon.do("GET", "/api/v1/me", nil, &me)

	if c := anon.do("POST", "/api/v1/auth/apple", map[string]string{"identityToken": "valid-apple-token", "nonce": "bad"}, &e); c != 401 || e.Error.Code != "apple_token_invalid" {
		t.Fatalf("yomon nonce: %d %+v", c, e)
	}
	if c := anon.do("POST", "/api/v1/auth/apple", map[string]string{}, &e); c != 400 {
		t.Fatalf("bo'sh so'rov: %d", c)
	}
	var s1 session
	if c := anon.do("POST", "/api/v1/auth/apple", map[string]string{"identityToken": "valid-apple-token", "nonce": "n1",
		"authorizationCode": "code", "name": "Dilnoza", "deviceId": "apple-device-0001"}, &s1); c != 200 {
		t.Fatalf("apple: %d", c)
	}
	if s1.User.ID != me.ID || !s1.User.IsRegistered || !slices.Contains(s1.User.AuthProviders, "apple") ||
		s1.User.DisplayName == nil || *s1.User.DisplayName != "Dilnoza" {
		t.Fatalf("anonim hisob Apple hisobiga aylanishi kerak: %+v", s1.User)
	}
	// Qayta kirish (boshqa qurilmadan): xuddi shu hisob, ism o'zgarmaydi.
	other := newClient(t, "apple-device-0002")
	var s2 session
	other.do("POST", "/api/v1/auth/apple", map[string]string{"identityToken": "valid-apple-token", "nonce": "n1", "name": "Boshqa"}, &s2)
	if s2.User.ID != s1.User.ID || *s2.User.DisplayName != "Dilnoza" || s2.IsNewUser {
		t.Fatalf("qayta kirish: %+v", s2)
	}
	// Hisobni o'chirish (Apple kaliti yo'q: revoke o'tkazib yuboriladi, o'chirish ishlaydi).
	acct := &client{t: t, lang: "uz", token: s2.Token}
	if c := acct.do("DELETE", "/api/v1/me", nil, nil); c != 204 {
		t.Fatalf("delete: %d", c)
	}

	testAPI.apple = auth.NewAppleJWKS(nil)
	if c := other.do("POST", "/api/v1/auth/apple", map[string]string{"identityToken": "x"}, &e); c != 503 || e.Error.Code != "apple_unavailable" {
		t.Fatalf("sozlanmagan: %d %+v", c, e)
	}
}

func TestBlocksAndPackageReports(t *testing.T) {
	testAPI.limiter = NewLimiter()
	var e struct{ Error apiError }

	// Muallif lentaga post chiqaradi.
	author := newClient(t, "block-author-0001")
	tr := mkTrip(t, author, map[string]any{"cityId": "bukhara", "startDate": "2026-11-25", "days": 1})
	author.do("PATCH", "/api/v1/trips/"+tr.ID+"/stops/"+tr.Days[0].Stops[0].ID, map[string]string{"status": "visited"}, nil)
	var d diaryDTO
	if c := author.do("POST", "/api/v1/trips/"+tr.ID+"/days/0/diary", nil, &d); c != 201 {
		t.Fatalf("diary: %d", c)
	}
	var pub diaryDTO
	if c := author.do("POST", "/api/v1/diary/"+d.ID+"/publish", map[string]string{"visibility": "public"}, &pub); c != 200 || pub.Post == nil {
		t.Fatalf("publish: %d", c)
	}

	viewer := newClient(t, "block-viewer-0001")
	inFeed := func(c *client) (postDTO, bool) {
		var feed page[postDTO]
		c.do("GET", "/api/v1/feed?limit=50", nil, &feed)
		for _, p := range feed.Items {
			if p.ID == pub.Post.ID {
				return p, true
			}
		}
		return postDTO{}, false
	}
	p, ok := inFeed(viewer)
	if !ok || p.AuthorID == "" {
		t.Fatalf("lentada authorId yo'q: %+v", p)
	}

	// Eski ilova "inappropriate" yuboradi: qabul qilinadi.
	if c := viewer.do("POST", "/api/v1/posts/"+pub.Post.ID+"/report", map[string]string{"reason": "inappropriate"}, nil); c != 202 {
		t.Fatalf("inappropriate: %d %+v", c, e)
	}

	// Bloklash.
	if c := author.do("POST", "/api/v1/me/blocks", map[string]string{"authorId": p.AuthorID}, &e); c != 400 {
		t.Fatalf("o'zini bloklash: %d", c)
	}
	if c := viewer.do("POST", "/api/v1/me/blocks", map[string]string{"authorId": "00000000-0000-0000-0000-000000000000"}, &e); c != 404 {
		t.Fatalf("noma'lum: %d", c)
	}
	if c := viewer.do("POST", "/api/v1/me/blocks", map[string]string{"authorId": p.AuthorID}, nil); c != 204 {
		t.Fatalf("block: %d", c)
	}
	viewer.do("POST", "/api/v1/me/blocks", map[string]string{"authorId": p.AuthorID}, nil) // takror xato emas
	if _, ok := inFeed(viewer); ok {
		t.Fatal("bloklangan muallif lentada ko'rinmoqda")
	}
	if _, ok := inFeed(newClient(t, "block-viewer-0002")); !ok {
		t.Fatal("boshqalar uchun post yo'qolmasligi kerak")
	}
	var blocks struct{ Items []blockDTO }
	viewer.do("GET", "/api/v1/me/blocks", nil, &blocks)
	if len(blocks.Items) != 1 || blocks.Items[0].AuthorID != p.AuthorID {
		t.Fatalf("bloklar ro'yxati: %+v", blocks)
	}
	var adm page[map[string]any]
	if c := adminClient(t).do("GET", "/api/v1/admin/blocks", nil, &adm); c != 200 || len(adm.Items) == 0 {
		t.Fatalf("admin bloklar: %d", c)
	}

	// Bloklangan muallifning ochiq paketi ham ko'rinmaydi.
	var pkg struct{ ID string }
	author.do("POST", "/api/v1/packages", map[string]any{"name": "Buxoro yo'li", "cityId": "bukhara"}, &pkg)
	author.do("POST", "/api/v1/packages/"+pkg.ID+"/places", map[string]any{"placeId": tr.Days[0].Stops[0].Place.ID}, nil)
	author.do("PATCH", "/api/v1/packages/"+pkg.ID, map[string]any{"isPublic": true}, nil)
	publicHas := func(c *client) bool {
		var ps []struct{ ID string }
		c.do("GET", "/api/v1/packages/public?city=bukhara", nil, &ps)
		return slices.ContainsFunc(ps, func(x struct{ ID string }) bool { return x.ID == pkg.ID })
	}
	if publicHas(viewer) {
		t.Fatal("bloklangan muallif paketi ko'rinmoqda")
	}
	if c := viewer.do("DELETE", "/api/v1/me/blocks/"+p.AuthorID, nil, nil); c != 204 {
		t.Fatalf("unblock: %d", c)
	}
	if _, ok := inFeed(viewer); !ok {
		t.Fatal("blokdan chiqarilgach post qaytishi kerak")
	}

	// Paketga shikoyat: o'zinikiga yo'q, 3 ta shikoyatdan keyin yashiriladi, admin tiklaydi.
	if !publicHas(viewer) {
		t.Fatal("ochiq paket ro'yxatda yo'q")
	}
	if c := author.do("POST", "/api/v1/packages/"+pkg.ID+"/report", map[string]string{"reason": "spam"}, &e); c != 400 {
		t.Fatalf("o'z paketiga shikoyat: %d", c)
	}
	if c := viewer.do("POST", "/api/v1/packages/"+pkg.ID+"/report", map[string]string{"reason": "nonsense"}, &e); c != 400 {
		t.Fatalf("noto'g'ri sabab: %d", c)
	}
	for i := range 3 {
		r := newClient(t, "pkg-reporter-00"+string(rune('1'+i)))
		if c := r.do("POST", "/api/v1/packages/"+pkg.ID+"/report", map[string]string{"reason": "offensive"}, nil); c != 202 {
			t.Fatalf("report: %d", c)
		}
	}
	if publicHas(viewer) {
		t.Fatal("yashirilgan paket ro'yxatda")
	}
	if c := viewer.do("GET", "/api/v1/packages/"+pkg.ID, nil, &e); c != 404 {
		t.Fatalf("yashirilgan paket begonaga ochildi: %d", c)
	}
	if c := viewer.do("POST", "/api/v1/packages/"+pkg.ID+"/copy", nil, &e); c == 201 || c == 200 {
		t.Fatalf("yashirilgan paket ko'chirildi: %d", c)
	}
	if c := author.do("GET", "/api/v1/packages/"+pkg.ID, nil, nil); c != 200 {
		t.Fatalf("egasi o'z paketini ko'rishi kerak: %d", c)
	}
	a := adminClient(t)
	var rep page[map[string]any]
	a.do("GET", "/api/v1/admin/packages?status=hidden", nil, &rep)
	if !slices.ContainsFunc(rep.Items, func(m map[string]any) bool { return m["id"] == pkg.ID && m["reports"].(float64) == 3 }) {
		t.Fatalf("admin ro'yxatida yo'q: %+v", rep.Items)
	}
	if c := a.do("POST", "/api/v1/admin/packages/"+pkg.ID+"/restore", nil, nil); c != 200 {
		t.Fatalf("restore: %d", c)
	}
	if !publicHas(viewer) {
		t.Fatal("tiklangan paket qaytmadi")
	}
}
