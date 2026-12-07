package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"yoldosh/internal/store"
)

// Do'kon talablari (Apple 1.2): bloklash va ochiq paketga shikoyat.

type blockDTO struct {
	AuthorID  string  `json:"authorId"`
	Name      *string `json:"name"`
	BlockedAt string  `json:"blockedAt"`
}

func (s *Server) listBlocks(w http.ResponseWriter, r *http.Request) {
	bs, err := s.store.Blocks(r.Context(), userOf(r))
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	out := make([]blockDTO, 0, len(bs))
	for _, b := range bs {
		out = append(out, blockDTO{AuthorID: b.AuthorID, Name: b.Name, BlockedAt: b.CreatedAt.UTC().Format(time.RFC3339)})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": out})
}

func (s *Server) blockUser(w http.ResponseWriter, r *http.Request) {
	var req struct {
		AuthorID string `json:"authorId"`
		UserID   string `json:"userId"` // muqobil nom
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	id := strings.TrimSpace(req.AuthorID)
	if id == "" {
		id = strings.TrimSpace(req.UserID)
	}
	if id == "" {
		writeValidation(w, r, fieldErrors{"authorId": "required"})
		return
	}
	err := s.store.BlockUser(r.Context(), userOf(r), id)
	switch {
	case errors.Is(err, store.ErrSelfBlock):
		writeValidation(w, r, fieldErrors{"authorId": "can't block yourself"})
	case isNotFound(err):
		writeError(w, r, http.StatusNotFound, "user_not_found", false)
	case err != nil:
		s.internalError(w, r, err)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *Server) unblockUser(w http.ResponseWriter, r *http.Request) {
	err := s.store.UnblockUser(r.Context(), userOf(r), r.PathValue("authorId"))
	if isNotFound(err) {
		writeError(w, r, http.StatusNotFound, "user_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) reportPackage(w http.ResponseWriter, r *http.Request) {
	id, ok := packageID(w, r)
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason"`
	}
	if !decodeJSON(w, r, &req) {
		return
	}
	reason, valid := reportReason(req.Reason)
	if !valid {
		writeValidation(w, r, fieldErrors{"reason": strings.Join(reportReasons, " | ")})
		return
	}
	p, err := s.store.Package(r.Context(), id)
	if isNotFound(err) || (err == nil && p.UserID != userOf(r) && !p.IsPublic) {
		writeError(w, r, http.StatusNotFound, "package_not_found", false)
		return
	}
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	if p.UserID == userOf(r) {
		writeValidation(w, r, fieldErrors{"package": "can't report your own package"})
		return
	}
	if _, err := s.store.ReportPackage(r.Context(), id, userOf(r), reason); err != nil {
		s.internalError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

// ---------- Admin ----------

func (s *Server) adminPackages(w http.ResponseWriter, r *http.Request) {
	status := r.URL.Query().Get("status")
	if status == "" {
		status = "reported"
	}
	if status != "reported" && status != "hidden" {
		writeValidation(w, r, fieldErrors{"status": "reported | hidden"})
		return
	}
	off, ok := decodeCursor(r.URL.Query().Get("cursor"))
	if !ok {
		writeValidation(w, r, fieldErrors{"cursor": "invalid"})
		return
	}
	ps, err := s.store.AdminPackages(r.Context(), status, 50, off)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	type item struct {
		packageDTO
		OwnerName *string  `json:"ownerName"`
		Hidden    bool     `json:"hidden"`
		Reports   int      `json:"reports"`
		Reasons   []string `json:"reasons"`
	}
	items := make([]item, 0, len(ps))
	for _, rp := range ps {
		d, err := s.packageDTO(r, rp.Package, true)
		if err != nil {
			s.internalError(w, r, err)
			return
		}
		items = append(items, item{d, rp.OwnerName, rp.Hidden, rp.Reports, nonNil(rp.Reasons)})
	}
	var next *string
	if len(ps) == 50 {
		next = encodeCursor(off + 50)
	}
	writeJSON(w, http.StatusOK, page[item]{Items: items, NextCursor: next})
}

func (s *Server) adminPackageHidden(hide bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := packageID(w, r)
		if !ok {
			return
		}
		if err := s.store.AdminSetPackageHidden(r.Context(), adminOf(r).ID, id, hide); isNotFound(err) {
			writeError(w, r, http.StatusNotFound, "package_not_found", false)
			return
		} else if err != nil {
			s.internalError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"hidden": hide})
	}
}

func (s *Server) adminBlocks(w http.ResponseWriter, r *http.Request) {
	off, ok := decodeCursor(r.URL.Query().Get("cursor"))
	if !ok {
		writeValidation(w, r, fieldErrors{"cursor": "invalid"})
		return
	}
	bs, err := s.store.AdminBlockedUsers(r.Context(), 50, off)
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	type item struct {
		AuthorID    string  `json:"authorId"`
		Name        *string `json:"name"`
		Blocks      int     `json:"blocks"`
		LastBlocked string  `json:"lastBlockedAt"`
	}
	items := make([]item, 0, len(bs))
	for _, b := range bs {
		items = append(items, item{b.AuthorID, b.Name, b.Blocks, b.LastBlocked.UTC().Format(time.RFC3339)})
	}
	var next *string
	if len(bs) == 50 {
		next = encodeCursor(off + 50)
	}
	writeJSON(w, http.StatusOK, page[item]{Items: items, NextCursor: next})
}
