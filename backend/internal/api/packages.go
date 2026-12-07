package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"yoldosh/internal/domain"
	"yoldosh/internal/store"
)

// Paketlar: foydalanuvchi o'ziga mos joylarni "likopchaga" yig'adi — nomlanadi, ulashiladi, safarga
// aylanadi, boshqalar ko'chirib oladi. Ommaviy paketlar tavsiya bo'lib turadi.

type packageDTO struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	CityID     *string           `json:"cityId"`
	IsPublic   bool              `json:"isPublic"`
	IsMine     bool              `json:"isMine"`
	Copies     int               `json:"copies"`
	CopiedFrom *string           `json:"copiedFrom,omitempty"`
	PlaceCount int               `json:"placeCount"`
	Places     []placeSummaryDTO `json:"places,omitempty"` // faqat tafsilot/ommaviyda
	CreatedAt  string            `json:"createdAt"`
}

func (s *Server) packageDTO(r *http.Request, p store.Package, withPlaces bool) (packageDTO, error) {
	d := packageDTO{ID: p.ID.String(), Name: p.Name, CityID: p.CityID, IsPublic: p.IsPublic, IsMine: p.UserID == userOf(r),
		Copies: p.Copies, PlaceCount: len(p.PlaceIDs), CreatedAt: p.CreatedAt.UTC().Format(time.RFC3339)}
	if p.CopiedFrom != nil {
		cf := p.CopiedFrom.String()
		d.CopiedFrom = &cf
	}
	if withPlaces {
		places, err := s.placesFor(r, p.PlaceIDs)
		if err != nil {
			return d, err
		}
		d.Places = places
		d.PlaceCount = len(places)
	}
	return d, nil
}

func packageID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return id, false
	}
	return id, true
}

func (s *Server) createPackage(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name   string  `json:"name"`
		CityID *string `json:"cityId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	if !runeLen(req.Name, 2, 80) {
		writeValidation(w, r, fieldErrors{"name": "2..80 chars"})
		return
	}
	if req.CityID != nil {
		if _, err := s.store.City(r.Context(), *req.CityID, []string{"en"}); err != nil {
			writeValidation(w, r, fieldErrors{"cityId": "unknown city"})
			return
		}
	}
	id, err := s.store.CreatePackage(r.Context(), userOf(r), req.Name, req.CityID)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.respondPackage(w, r, http.StatusCreated, id)
}

func (s *Server) respondPackage(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) {
	p, err := s.store.Package(r.Context(), id)
	if isNotFound(err) {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	// Faqat egasi yoki ommaviy ko'ra oladi.
	if p.UserID != userOf(r) && (!p.IsPublic || p.Hidden) {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return
	}
	d, err := s.packageDTO(r, p, true)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	writeJSON(w, status, d)
}

func (s *Server) listPackages(w http.ResponseWriter, r *http.Request) {
	ps, err := s.store.MyPackages(r.Context(), userOf(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]packageDTO, 0, len(ps))
	for _, p := range ps {
		// ichidagi joylar ham — "Qaysi paketga qo'shamiz?" oynasida paketlar rasmi va nomi bilan farqlanadi,
		// joy allaqachon bormi ham ko'rinadi.
		d, err := s.packageDTO(r, p, true)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out = append(out, d)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) publicPackages(w http.ResponseWriter, r *http.Request) {
	ps, err := s.store.PublicPackages(r.Context(), r.URL.Query().Get("city"), userOf(r), 30)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]packageDTO, 0, len(ps))
	for _, p := range ps {
		d, err := s.packageDTO(r, p, true) // tavsiyada joylar ko'rinsin
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		out = append(out, d)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) getPackage(w http.ResponseWriter, r *http.Request) {
	if id, ok := packageID(w, r); ok {
		s.respondPackage(w, r, http.StatusOK, id)
	}
}

func (s *Server) patchPackage(w http.ResponseWriter, r *http.Request) {
	id, ok := packageID(w, r)
	if !ok {
		return
	}
	var req struct {
		Name     *string `json:"name"`
		IsPublic *bool   `json:"isPublic"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name != nil {
		*req.Name = strings.TrimSpace(*req.Name)
		if !runeLen(*req.Name, 2, 80) {
			writeValidation(w, r, fieldErrors{"name": "2..80 chars"})
			return
		}
	}
	err := s.store.UpdatePackage(r.Context(), id, userOf(r), req.Name, req.IsPublic)
	if errors.Is(err, store.ErrNotOwner) {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.respondPackage(w, r, http.StatusOK, id)
}

func (s *Server) deletePackage(w http.ResponseWriter, r *http.Request) {
	id, ok := packageID(w, r)
	if !ok {
		return
	}
	err := s.store.DeletePackage(r.Context(), id, userOf(r))
	if errors.Is(err, store.ErrNotOwner) {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// reorderPackagePlaces — PUT /packages/{id}/order {placeIds: [...]}: joylar ketma-ketligi (qo'lda yoki optimal marshrut).
func (s *Server) reorderPackagePlaces(w http.ResponseWriter, r *http.Request) {
	id, ok := packageID(w, r)
	if !ok {
		return
	}
	var req struct {
		PlaceIDs []string `json:"placeIds"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if len(req.PlaceIDs) == 0 || len(req.PlaceIDs) > 200 {
		writeValidation(w, r, fieldErrors{"placeIds": "1..200 items"})
		return
	}
	err := s.store.ReorderPackagePlaces(r.Context(), id, userOf(r), req.PlaceIDs)
	if errors.Is(err, store.ErrNotOwner) {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.respondPackage(w, r, http.StatusOK, id)
}

func (s *Server) addPackagePlace(w http.ResponseWriter, r *http.Request) {
	id, ok := packageID(w, r)
	if !ok {
		return
	}
	var req struct {
		PlaceID string `json:"placeId"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	p, err := s.store.Place(r.Context(), req.PlaceID, []string{"en"})
	if isNotFound(err) || err == nil && p.Status != "published" {
		writeError(w, r, http.StatusNotFound, "place_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	err = s.store.AddPackagePlace(r.Context(), id, userOf(r), p.ID)
	if errors.Is(err, store.ErrNotOwner) {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.respondPackage(w, r, http.StatusOK, id)
}

func (s *Server) removePackagePlace(w http.ResponseWriter, r *http.Request) {
	id, ok := packageID(w, r)
	if !ok {
		return
	}
	err := s.store.RemovePackagePlace(r.Context(), id, userOf(r), r.PathValue("placeId"))
	if errors.Is(err, store.ErrNotOwner) {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.respondPackage(w, r, http.StatusOK, id)
}

// copyPackage — ommaviy yoki o'z paketini menga ko'chiradi (yangi paket).
func (s *Server) copyPackage(w http.ResponseWriter, r *http.Request) {
	id, ok := packageID(w, r)
	if !ok {
		return
	}
	newID, err := s.store.CopyPackage(r.Context(), id, userOf(r))
	if isNotFound(err) || errors.Is(err, store.ErrNotOwner) {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.respondPackage(w, r, http.StatusCreated, newID)
}

// packageTrip — paketdagi joylarni kuchli boost bilan safar quradi (foydalanuvchi yiqqan joylar ustun).
func (s *Server) packageTrip(w http.ResponseWriter, r *http.Request) {
	id, ok := packageID(w, r)
	if !ok {
		return
	}
	pkg, err := s.store.Package(r.Context(), id)
	if isNotFound(err) {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if pkg.UserID != userOf(r) && (!pkg.IsPublic || pkg.Hidden) {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return
	}
	var req struct {
		CityID        string         `json:"cityId"`
		StartDate     string         `json:"startDate"`
		Days          int            `json:"days"`
		StartLocation *domain.LatLng `json:"startLocation"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.CityID == "" && pkg.CityID != nil {
		req.CityID = *pkg.CityID
	}
	// Foydalanuvchining o'z didi (qiziqish/byudjet/temp), bo'lmasa standart.
	u, _ := s.store.User(r.Context(), userOf(r))
	interests := u.Interests
	budget := 2
	if u.Budget != nil {
		budget = *u.Budget
	}
	pace := "balanced"
	if u.Pace != nil && *u.Pace != "" {
		pace = *u.Pace
	}
	companion := "solo"
	if u.Companion != nil && *u.Companion != "" {
		companion = *u.Companion
	}
	tr := tripReq{CityID: req.CityID, StartDate: req.StartDate, Days: req.Days, Interests: interests,
		Companion: companion, Pace: pace, Budget: budget, StartLocation: req.StartLocation}
	start, fe := tr.validate(s.now())
	if len(fe) > 0 {
		writeValidation(w, r, fe)
		return
	}
	prefs := tr.prefs(start)
	boost := make(map[string]float64, len(pkg.PlaceIDs))
	for _, pid := range pkg.PlaceIDs {
		boost[pid] = 1.0 // paket joylari ustun (ovozning eng yuqori qiymati)
	}
	prefs.Boost = boost
	t, ok := s.planAndSave(w, r, tr, prefs, start)
	if !ok {
		return
	}
	full, err := s.store.Trip(r.Context(), t.ID, userOf(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.writeTrip(w, r, http.StatusCreated, full)
}
