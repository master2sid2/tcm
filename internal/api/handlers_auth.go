package api

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/master2sid2/tcm/internal/auth"
	"github.com/master2sid2/tcm/internal/store"
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9._@-]{2,64}$`)

func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.CountUsers(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"needsSetup": n == 0})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Token    string `json:"token"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	ip := s.clientIP(r)
	if !s.limiter.Allowed(ip) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "too many attempts, try again later")
		return
	}

	s.setupMu.Lock()
	defer s.setupMu.Unlock()
	if s.setupToken == "" {
		writeErr(w, http.StatusConflict, "setup_done", "setup is already completed")
		return
	}
	if !auth.EqualTokens(strings.TrimSpace(req.Token), s.setupToken) {
		s.limiter.Fail(ip)
		writeErr(w, http.StatusForbidden, "invalid_setup_token", "invalid setup token")
		return
	}
	if errs := validateCredentials(req.Username, req.Password); len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		validationErr(w, map[string]string{"password": err.Error()})
		return
	}
	u := &store.User{Username: req.Username, PasswordHash: hash, Role: store.RoleAdmin}
	if err := s.st.CreateFirstUser(r.Context(), u); err != nil {
		if errors.Is(err, store.ErrConflict) {
			s.finishSetup()
			writeErr(w, http.StatusConflict, "setup_done", "setup is already completed")
			return
		}
		s.storeErr(w, err)
		return
	}
	s.finishSetup()
	s.log.Info("initial admin created", "username", u.Username, "ip", ip)
	s.startSession(w, r, u)
	writeJSON(w, http.StatusCreated, u)
}

func validateCredentials(username, password string) map[string]string {
	errs := map[string]string{}
	if !usernameRe.MatchString(username) {
		errs["username"] = "2-64 characters: letters, digits, . _ @ -"
	}
	if len([]rune(password)) < auth.MinPasswordLength || len(password) > 72 {
		errs["password"] = auth.ErrWeakPassword.Error()
	}
	return errs
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decode(w, r, &req) {
		return
	}
	ip := s.clientIP(r)
	if !s.limiter.Allowed(ip) {
		writeErr(w, http.StatusTooManyRequests, "rate_limited", "too many attempts, try again later")
		return
	}
	u, err := s.st.GetUserByName(r.Context(), strings.TrimSpace(req.Username))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			s.storeErr(w, err)
			return
		}
		auth.BurnTime(req.Password)
		s.limiter.Fail(ip)
		s.log.Warn("login failed", "username", req.Username, "ip", ip, "reason", "unknown user")
		writeErr(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	}
	if !auth.CheckPassword(u.PasswordHash, req.Password) || u.Disabled {
		s.limiter.Fail(ip)
		s.log.Warn("login failed", "username", u.Username, "ip", ip, "reason", "bad password or disabled")
		writeErr(w, http.StatusUnauthorized, "invalid_credentials", "invalid username or password")
		return
	}
	s.limiter.Reset(ip)
	_ = s.st.TouchLogin(r.Context(), u.ID)
	s.startSession(w, r, u)
	s.log.Info("login", "username", u.Username, "ip", ip)
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) startSession(w http.ResponseWriter, r *http.Request, u *store.User) {
	tok := auth.RandomToken(32)
	t := time.Now().UTC()
	ua := r.UserAgent()
	if len(ua) > 255 {
		ua = ua[:255]
	}
	if err := s.st.CreateSession(r.Context(), &store.Session{
		TokenHash: auth.HashToken(tok), UserID: u.ID, CreatedAt: t, ExpiresAt: t.Add(s.cfg.SessionTTL),
		IP: s.clientIP(r), UserAgent: ua,
	}); err != nil {
		s.log.Error("create session", "err", err)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: tok, Path: "/", HttpOnly: true, Secure: s.cfg.SecureCookies,
		SameSite: http.SameSiteLaxMode, MaxAge: int(s.cfg.SessionTTL.Seconds()),
	})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		_ = s.st.DeleteSession(r.Context(), auth.HashToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", HttpOnly: true, Secure: s.cfg.SecureCookies, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, userFrom(r.Context()))
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Current string `json:"current"`
		New     string `json:"new"`
	}
	if !decode(w, r, &req) {
		return
	}
	u := userFrom(r.Context())
	if !auth.CheckPassword(u.PasswordHash, req.Current) {
		validationErr(w, map[string]string{"current": "current password is incorrect"})
		return
	}
	hash, err := auth.HashPassword(req.New)
	if err != nil {
		validationErr(w, map[string]string{"new": err.Error()})
		return
	}
	u.PasswordHash = hash
	if err := s.st.UpdateUser(r.Context(), u); err != nil {
		s.storeErr(w, err)
		return
	}
	keep := ""
	if c, err := r.Cookie(sessionCookie); err == nil {
		keep = auth.HashToken(c.Value)
	}
	_ = s.st.DeleteUserSessions(r.Context(), u.ID, keep)
	s.log.Info("password changed", "username", u.Username)
	w.WriteHeader(http.StatusNoContent)
}

// --- users -------------------------------------------------------------------------------

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	users, err := s.st.ListUsers(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, nonNilSlice(users))
}

type userReq struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Role     string `json:"role"`
	Disabled bool   `json:"disabled"`
}

// userByRef loads the user named by the {ref} path value: an ID or a username.
func (s *Server) userByRef(r *http.Request) (u *store.User, name string, err error) {
	id, name := pathRef(r)
	if id > 0 {
		u, err = s.st.GetUser(r.Context(), id)
		return u, "", err
	}
	u, err = s.st.GetUserByName(r.Context(), name)
	return u, name, err
}

func (s *Server) handleGetUser(w http.ResponseWriter, r *http.Request) {
	u, _, err := s.userByRef(r)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	req := userReq{Role: store.RoleViewer}
	if !decode(w, r, &req) {
		return
	}
	s.createUser(w, r, &req)
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request, req *userReq) {
	errs := validateCredentials(req.Username, req.Password)
	if isNumber(req.Username) {
		errs["username"] = "must not be a number"
	}
	if !store.ValidRole(req.Role) {
		errs["role"] = "unknown role"
	}
	if len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		validationErr(w, map[string]string{"password": err.Error()})
		return
	}
	u := &store.User{Username: req.Username, PasswordHash: hash, Role: req.Role, Disabled: req.Disabled}
	if err := s.st.CreateUser(r.Context(), u); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("user created", "username", u.Username, "role", u.Role, "by", actor(r.Context()))
	writeJSON(w, http.StatusCreated, u)
}

// handlePutUser updates a user by ID or username, or creates the user when addressed by a
// username that does not exist yet (a password is then required). The username itself cannot
// be changed; an empty password keeps the current one.
func (s *Server) handlePutUser(w http.ResponseWriter, r *http.Request) {
	u, name, err := s.userByRef(r)
	if errors.Is(err, store.ErrNotFound) && name != "" {
		req := userReq{Username: name, Role: store.RoleViewer}
		if !decode(w, r, &req) {
			return
		}
		if !strings.EqualFold(req.Username, name) {
			validationErr(w, map[string]string{"username": "must match the username in the path"})
			return
		}
		s.createUser(w, r, &req)
		return
	}
	if err != nil {
		s.storeErr(w, err)
		return
	}
	req := userReq{Username: u.Username, Role: u.Role, Disabled: u.Disabled}
	if !decode(w, r, &req) {
		return
	}
	if !store.ValidRole(req.Role) {
		validationErr(w, map[string]string{"role": "unknown role"})
		return
	}
	// Never lock everybody out: the last active admin cannot be demoted or disabled.
	if u.Role == store.RoleAdmin && !u.Disabled && (req.Role != store.RoleAdmin || req.Disabled) {
		n, err := s.st.CountActiveAdmins(r.Context())
		if err != nil {
			s.storeErr(w, err)
			return
		}
		if n <= 1 {
			writeErr(w, http.StatusConflict, "last_admin", "the last active admin cannot be demoted or disabled")
			return
		}
	}
	u.Role, u.Disabled = req.Role, req.Disabled
	if req.Password != "" {
		hash, err := auth.HashPassword(req.Password)
		if err != nil {
			validationErr(w, map[string]string{"password": err.Error()})
			return
		}
		u.PasswordHash = hash
	}
	if err := s.st.UpdateUser(r.Context(), u); err != nil {
		s.storeErr(w, err)
		return
	}
	if req.Password != "" || req.Disabled {
		_ = s.st.DeleteUserSessions(r.Context(), u.ID, "")
	}
	s.log.Info("user updated", "username", u.Username, "role", u.Role, "disabled", u.Disabled, "by", actor(r.Context()))
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	u, _, err := s.userByRef(r)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if u.ID == userFrom(r.Context()).ID {
		writeErr(w, http.StatusConflict, "self_delete", "you cannot delete your own account")
		return
	}
	if u.Role == store.RoleAdmin && !u.Disabled {
		n, err := s.st.CountActiveAdmins(r.Context())
		if err != nil {
			s.storeErr(w, err)
			return
		}
		if n <= 1 {
			writeErr(w, http.StatusConflict, "last_admin", "the last active admin cannot be deleted")
			return
		}
	}
	if err := s.st.DeleteUser(r.Context(), u.ID); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("user deleted", "username", u.Username, "by", actor(r.Context()))
	w.WriteHeader(http.StatusNoContent)
}

func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
