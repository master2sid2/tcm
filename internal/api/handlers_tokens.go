package api

import (
	"cmp"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/master2sid2/tcm/internal/auth"
	"github.com/master2sid2/tcm/internal/store"
)

// tokenView adds computed state to a token.
type tokenView struct {
	*store.APIToken
	Expired bool `json:"expired"`
}

// handleListTokens lists the caller's API tokens; admins may pass ?all=1 to list everybody's.
func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	me := userFrom(r.Context())
	owner := me.ID
	if r.URL.Query().Get("all") == "1" {
		if me.Role != store.RoleAdmin {
			writeErr(w, http.StatusForbidden, "forbidden", "insufficient permissions")
			return
		}
		owner = 0
	}
	list, err := s.st.ListTokens(r.Context(), owner)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	out := make([]tokenView, 0, len(list))
	for _, t := range list {
		out = append(out, tokenView{APIToken: t, Expired: t.Expired()})
	}
	writeJSON(w, http.StatusOK, out)
}

// handleCreateToken issues an API token for the caller. The secret is returned only here.
func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	me := userFrom(r.Context())
	var req struct {
		Name string `json:"name"`
		// Role caps what the token may do; it defaults to, and cannot exceed, the caller's role.
		Role string `json:"role"`
		// ExpiresInDays is the lifetime in days; 0 means the token never expires.
		ExpiresInDays int `json:"expiresInDays"`
	}
	if !decode(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Role = cmp.Or(req.Role, me.Role)
	errs := map[string]string{}
	if n := utf8.RuneCountInString(req.Name); n < 1 || n > 64 {
		errs["name"] = "1-64 characters"
	}
	switch {
	case !store.ValidRole(req.Role):
		errs["role"] = "unknown role"
	case roleRank[req.Role] > roleRank[me.Role]:
		errs["role"] = "cannot exceed your own role (" + me.Role + ")"
	}
	if req.ExpiresInDays < 0 || req.ExpiresInDays > 3650 {
		errs["expiresInDays"] = "0 (never) or 1-3650 days"
	}
	if len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	secret := tokenPrefix + auth.RandomToken(32)
	t := &store.APIToken{
		UserID: me.ID, Username: me.Username, Name: req.Name, TokenHash: auth.HashToken(secret),
		Prefix: secret[:len(tokenPrefix)+6], Role: req.Role,
	}
	if req.ExpiresInDays > 0 {
		t.ExpiresAt = new(time.Now().UTC().Truncate(time.Second).AddDate(0, 0, req.ExpiresInDays))
	}
	if err := s.st.CreateToken(r.Context(), t); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("API token created", "token", t.Name, "role", t.Role, "expires", t.ExpiresAt, "by", me.Username)
	writeJSON(w, http.StatusCreated, map[string]any{"token": tokenView{APIToken: t}, "secret": secret})
}

// handleDeleteToken revokes a token of the caller; admins may revoke anybody's.
func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	me := userFrom(r.Context())
	t, err := s.st.GetToken(r.Context(), id)
	if err != nil || (t.UserID != me.ID && me.Role != store.RoleAdmin) {
		writeErr(w, http.StatusNotFound, "not_found", "not found")
		return
	}
	if err := s.st.DeleteToken(r.Context(), id); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("API token revoked", "token", t.Name, "owner", t.Username, "by", me.Username)
	w.WriteHeader(http.StatusNoContent)
}
