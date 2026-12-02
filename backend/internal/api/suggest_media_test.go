package api

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"testing"
)

func uploadSuggestFile(t *testing.T, c *client, name string, data []byte) (int, suggestMediaDTO) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(data)
	mw.Close()
	req, _ := http.NewRequest("POST", testSrv.URL+"/api/v1/places/suggest/media", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m suggestMediaDTO
	b, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(b, &m)
	return resp.StatusCode, m
}

func TestSuggestWithMedia(t *testing.T) {
	testAPI.limiter = NewLimiter()
	c := newClient(t, "suggest-media-device-01")

	// rasm (PNG → JPEG ga qayta kodlanadi)
	img := image.NewRGBA(image.Rect(0, 0, 300, 200))
	for x := range 300 {
		img.Set(x, x%200, color.RGBA{200, 90, 40, 255})
	}
	var pngBuf bytes.Buffer
	png.Encode(&pngBuf, img)
	code, photo := uploadSuggestFile(t, c, "a.png", pngBuf.Bytes())
	if code != 201 || photo.Kind != "image" || photo.Width == nil || *photo.Width != 300 {
		t.Fatalf("rasm yuklash: %d %+v", code, photo)
	}
	// video: ISO-BMFF ftyp sarlavhasi (MP4)
	video := append([]byte{0, 0, 0, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm', 0, 0, 2, 0}, bytes.Repeat([]byte{1}, 4096)...)
	code, vid := uploadSuggestFile(t, c, "clip.mp4", video)
	if code != 201 || vid.Kind != "video" {
		t.Fatalf("video yuklash: %d %+v", code, vid)
	}
	// rasm ham, video ham emas
	if code, _ := uploadSuggestFile(t, c, "x.txt", []byte("salom dunyo, bu fayl emas")); code != 415 {
		t.Fatalf("matn fayli: %d, 415 kutilgan", code)
	}
	// boshqa foydalanuvchining mediasi biriktirilmaydi
	other := newClient(t, "suggest-media-device-02")
	if code := other.do("POST", "/api/v1/places/suggest", map[string]any{"name": "Begona media", "location": map[string]float64{"lat": 39.661, "lng": 66.966},
		"mediaIds": []string{photo.ID}}, nil); code != 400 {
		t.Fatalf("begona media: %d, 400 kutilgan", code)
	}

	var s struct {
		ID    int64 `json:"id"`
		Media int   `json:"media"`
	}
	if code := c.do("POST", "/api/v1/places/suggest", map[string]any{"name": "Rasmli choyxona Test", "location": map[string]float64{"lat": 39.6612, "lng": 66.9671},
		"note": "Mahalladagi choyxona", "mediaIds": []string{photo.ID, vid.ID}}, &s); code != 202 || s.Media != 2 {
		t.Fatalf("taklif: %d %+v", code, s)
	}
	// bir media ikki marta biriktirilmaydi
	if code := c.do("POST", "/api/v1/places/suggest", map[string]any{"name": "Yana bir joy Test", "location": map[string]float64{"lat": 39.70, "lng": 66.97},
		"mediaIds": []string{photo.ID}}, nil); code != 400 {
		t.Fatalf("qayta biriktirish: %d, 400 kutilgan", code)
	}

	// admin: taklifda rasm/video va kim yuborgani ko'rinadi
	a := adminClient(t)
	var list struct {
		Items []discoveryDTO `json:"items"`
	}
	if code := a.do("GET", "/api/v1/admin/discoveries?status=queued&source=user", nil, &list); code != 200 {
		t.Fatalf("admin ro'yxati: %d", code)
	}
	var got *discoveryDTO
	for i := range list.Items {
		if list.Items[i].ID == s.ID {
			got = &list.Items[i]
		}
	}
	if got == nil || len(got.Media) != 2 || got.SubmittedBy == nil || got.SubmittedBy.ID == "" {
		t.Fatalf("admin taklifni media bilan ko'rmadi: %+v", got)
	}
	// tasdiqlansa — rasm yangi joyning rasmi bo'ladi (video emas)
	var ok struct {
		PlaceID string `json:"placeId"`
	}
	if code := a.do("POST", "/api/v1/admin/discoveries/"+strconv.FormatInt(s.ID, 10)+"/approve", map[string]any{"category": "cafe", "cityId": "samarkand"}, &ok); code != 200 {
		t.Fatalf("approve: %d", code)
	}
	var place struct {
		Images []struct {
			URL string `json:"url"`
		} `json:"images"`
	}
	if code := c.do("GET", "/api/v1/places/"+ok.PlaceID, nil, &place); code != 200 || len(place.Images) != 1 || place.Images[0].URL != photo.URL {
		t.Fatalf("joy rasmi: %d %+v (kutilgan %s)", code, place.Images, photo.URL)
	}
}
