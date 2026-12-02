package api

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/google/uuid"

	"yoldosh/internal/media"
)

// Joy taklifiga rasm/video: ilova avval har faylni POST /places/suggest/media ga yuklaydi (javobda id),
// keyin POST /places/suggest ga mediaIds bilan yuboradi. Fayl turi mijoz aytganidan emas, faylning
// o'zidan aniqlanadi: rasm (JPEG/PNG) qayta kodlanadi (EXIF/GPS o'chadi), video (MP4/MOV) 60 MB gacha.

const (
	maxSuggestImages = 5
	maxSuggestVideos = 1
)

type suggestMediaDTO struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"` // image | video
	URL    string `json:"url"`
	Width  *int   `json:"width,omitempty"`
	Height *int   `json:"height,omitempty"`
	Bytes  int64  `json:"bytes"`
}

// POST /api/v1/places/suggest/media — multipart, maydon: file
func (s *Server) uploadSuggestMedia(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, media.MaxVideoBytes+256<<10)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		writeError(w, r, http.StatusRequestEntityTooLarge, "file_too_large", false)
		return
	}
	defer r.MultipartForm.RemoveAll()
	f, _, err := r.FormFile("file")
	if err != nil {
		writeValidation(w, r, fieldErrors{"file": "multipart file required"})
		return
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, media.MaxVideoBytes+1))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	var (
		kind, name string
		data       []byte
		wd, ht     *int
	)
	if ext, verr := media.VideoExt(raw); verr == nil {
		if len(raw) > media.MaxVideoBytes {
			writeError(w, r, http.StatusRequestEntityTooLarge, "video_too_large", false)
			return
		}
		kind, name, data = "video", media.NewVideoName(ext), raw
	} else {
		img, iw, ih, perr := media.Process(bytes.NewReader(raw))
		switch {
		case errors.Is(perr, media.ErrUnsupported):
			writeError(w, r, http.StatusUnsupportedMediaType, "media_unsupported", false)
			return
		case errors.Is(perr, media.ErrTooLarge):
			writeError(w, r, http.StatusRequestEntityTooLarge, "image_too_large", false)
			return
		case perr != nil:
			s.internalError(w, r, perr)
			return
		}
		kind, name, data, wd, ht = "image", media.NewName(), img, &iw, &ih
	}
	url, err := s.media.Save(name, data)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	id := uuid.Must(uuid.NewV7())
	if _, err := s.store.DB.Exec(r.Context(), `INSERT INTO suggestion_media (id, user_id, kind, file, url, width, height, bytes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, id, userOf(r), kind, name, url, wd, ht, int64(len(data))); err != nil {
		_ = s.media.Delete(name)
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, suggestMediaDTO{ID: id.String(), Kind: kind, URL: url, Width: wd, Height: ht, Bytes: int64(len(data))})
}

// checkSuggestMedia — mediaIds shu foydalanuvchiniki, hali biriktirilmagan va soni chegarada ekanini tekshiradi.
// Xato bo'lsa maydon uchun xabar qaytaradi.
func (s *Server) checkSuggestMedia(ctx context.Context, userID string, ids []string) (string, error) {
	if len(ids) == 0 {
		return "", nil
	}
	if len(ids) > maxSuggestImages+maxSuggestVideos {
		return "max 5 images + 1 video", nil
	}
	uids := make([]uuid.UUID, 0, len(ids))
	for _, v := range ids {
		u, err := uuid.Parse(v)
		if err != nil {
			return "unknown media id", nil
		}
		uids = append(uids, u)
	}
	var found, images, videos int
	err := s.store.DB.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE kind = 'image'), count(*) FILTER (WHERE kind = 'video')
		FROM suggestion_media WHERE id = ANY($1) AND user_id = $2 AND discovery_id IS NULL`, uids, userID).Scan(&found, &images, &videos)
	if err != nil {
		return "", err
	}
	switch {
	case found != len(uids):
		return "unknown media id", nil
	case images > maxSuggestImages:
		return "max 5 images", nil
	case videos > maxSuggestVideos:
		return "max 1 video", nil
	}
	return "", nil
}

// suggestionMedia — bir nechta taklif uchun rasm/videolar (admin ro'yxati uchun bitta so'rov).
func (s *Server) suggestionMedia(ctx context.Context, discoveryIDs []int64) (map[int64][]suggestMediaDTO, error) {
	out := map[int64][]suggestMediaDTO{}
	if len(discoveryIDs) == 0 {
		return out, nil
	}
	rows, err := s.store.DB.Query(ctx, `SELECT discovery_id, id, kind, url, width, height, bytes FROM suggestion_media
		WHERE discovery_id = ANY($1) ORDER BY created_at`, discoveryIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var did int64
		var m suggestMediaDTO
		var id uuid.UUID
		if err := rows.Scan(&did, &id, &m.Kind, &m.URL, &m.Width, &m.Height, &m.Bytes); err != nil {
			return nil, err
		}
		m.ID = id.String()
		out[did] = append(out[did], m)
	}
	return out, rows.Err()
}
