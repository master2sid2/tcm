// Package api exposes the JSON API, the Traefik HTTP-provider endpoint and the embedded UI.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/master2sid2/tcm/internal/auth"
	"github.com/master2sid2/tcm/internal/certs"
	"github.com/master2sid2/tcm/internal/config"
	"github.com/master2sid2/tcm/internal/discovery"
	"github.com/master2sid2/tcm/internal/store"
)

const (
	sessionCookie = "tcm_session"
	csrfHeader    = "X-TCM-CSRF"
	maxBody       = 2 << 20
)

// ProviderHit records the last time the LB Traefik fetched the configuration.
type ProviderHit struct {
	At       time.Time `json:"at"`
	RemoteIP string    `json:"remoteIp"`
	Agent    string    `json:"agent"`
}

// Server is the HTTP application.
type Server struct {
	cfg     *config.Config
	st      *store.Store
	log     *slog.Logger
	access  *slog.Logger
	poller  *discovery.Poller
	certs   *certs.Manager
	web     fs.FS
	limiter *auth.Limiter

	setupMu    sync.Mutex
	setupToken string

	lastHit atomic.Pointer[ProviderHit]
	version string
}

// Deps groups the dependencies of the server.
type Deps struct {
	Config  *config.Config
	Store   *store.Store
	Log     *slog.Logger
	Access  *slog.Logger
	Poller  *discovery.Poller
	Certs   *certs.Manager
	Web     fs.FS
	Version string
}

// New creates the server and prepares first-run state.
func New(ctx context.Context, d Deps) (*Server, error) {
	s := &Server{
		cfg: d.Config, st: d.Store, log: d.Log, access: d.Access, poller: d.Poller, certs: d.Certs, web: d.Web, version: d.Version,
		limiter: auth.NewLimiter(10, 15*time.Minute),
	}
	if err := s.initSetup(ctx); err != nil {
		return nil, err
	}
	if _, err := s.providerToken(ctx); err != nil {
		return nil, err
	}
	return s, nil
}

// initSetup creates a setup token when no user exists yet.
func (s *Server) initSetup(ctx context.Context) error {
	n, err := s.st.CountUsers(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	tok := s.cfg.SetupToken
	if tok == "" {
		tok = auth.RandomToken(24)
	}
	s.setupToken = tok
	path := filepath.Join(s.cfg.DataDir, "setup-token")
	if err := os.WriteFile(path, []byte(tok+"\n"), 0o600); err != nil {
		s.log.Warn("cannot write setup token file", "path", path, "err", err)
	}
	s.log.Warn("no users yet: open the UI and complete the initial setup", "setup_token", tok, "token_file", path)
	return nil
}

func (s *Server) finishSetup() {
	s.setupToken = ""
	_ = os.Remove(filepath.Join(s.cfg.DataDir, "setup-token"))
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /provider/config", s.handleProvider)

	// Public API.
	mux.HandleFunc("GET /api/setup/status", s.handleSetupStatus)
	mux.HandleFunc("GET /api/version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"version": s.version})
	})
	mux.HandleFunc("POST /api/setup", s.handleSetup)
	mux.HandleFunc("POST /api/auth/login", s.handleLogin)

	// Authenticated API.
	viewer := func(p string, h http.HandlerFunc) { mux.Handle(p, s.require(store.RoleViewer, h)) }
	editor := func(p string, h http.HandlerFunc) { mux.Handle(p, s.require(store.RoleEditor, h)) }
	admin := func(p string, h http.HandlerFunc) { mux.Handle(p, s.require(store.RoleAdmin, h)) }

	viewer("POST /api/auth/logout", s.handleLogout)
	viewer("GET /api/auth/me", s.handleMe)
	viewer("POST /api/auth/password", s.handleChangePassword)

	viewer("GET /api/overview", s.handleOverview)

	admin("GET /api/users", s.handleListUsers)
	admin("POST /api/users", s.handleCreateUser)
	admin("PUT /api/users/{id}", s.handleUpdateUser)
	admin("DELETE /api/users/{id}", s.handleDeleteUser)

	viewer("GET /api/servers", s.handleListServers)
	editor("POST /api/servers", s.handleCreateServer)
	editor("POST /api/servers/test", s.handleTestServer)
	viewer("GET /api/servers/{id}", s.handleGetServer)
	editor("PUT /api/servers/{id}", s.handleUpdateServer)
	editor("DELETE /api/servers/{id}", s.handleDeleteServer)
	editor("POST /api/servers/{id}/sync", s.handleSyncServer)
	editor("POST /api/sync", s.handleSyncAll)

	viewer("GET /api/routes", s.handleListRoutes)
	editor("POST /api/routes", s.handleCreateRoute)
	editor("POST /api/routes/bulk", s.handleBulkRoutes)
	editor("POST /api/routes/purge-missing", s.handlePurgeMissing)
	viewer("GET /api/routes/{id}", s.handleGetRoute)
	editor("PUT /api/routes/{id}", s.handleUpdateRoute)
	editor("DELETE /api/routes/{id}", s.handleDeleteRoute)

	viewer("GET /api/middlewares", s.handleListMiddlewares)
	editor("POST /api/middlewares", s.handleCreateMiddleware)
	editor("PUT /api/middlewares/{id}", s.handleUpdateMiddleware)
	editor("DELETE /api/middlewares/{id}", s.handleDeleteMiddleware)

	viewer("GET /api/settings", s.handleGetSettings)
	admin("PUT /api/settings", s.handleSaveSettings)
	admin("POST /api/settings/provider-token", s.handleRotateProviderToken)

	viewer("GET /api/ca", s.handleCAInfo)
	viewer("GET /api/ca/cert.pem", s.handleCACert)
	admin("POST /api/ca/generate", s.handleCAGenerate)
	admin("POST /api/ca/import", s.handleCAImport)
	viewer("GET /api/certs", s.handleListCerts)
	editor("DELETE /api/certs/{id}", s.handleDeleteCert)

	viewer("GET /api/config", s.handleConfigPreview)
	viewer("GET /api/system", s.handleSystem)

	mux.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "not_found", "unknown endpoint")
	}))
	mux.Handle("/", s.static())

	return s.recoverer(s.accessLog(s.securityHeaders(s.csrf(mux))))
}

// --- middleware ------------------------------------------------------------------------

type ctxKey int

const userKey ctxKey = 1

func userFrom(ctx context.Context) *store.User {
	u, _ := ctx.Value(userKey).(*store.User)
	return u
}

var roleRank = map[string]int{store.RoleViewer: 1, store.RoleEditor: 2, store.RoleAdmin: 3}

// require authenticates the request via the session cookie and checks the role.
func (s *Server) require(role string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "authentication required")
			return
		}
		u, err := s.st.SessionUser(r.Context(), auth.HashToken(c.Value))
		if err != nil || u.Disabled {
			writeErr(w, http.StatusUnauthorized, "unauthorized", "session expired")
			return
		}
		if roleRank[u.Role] < roleRank[role] {
			writeErr(w, http.StatusForbidden, "forbidden", "insufficient permissions")
			return
		}
		if rec, ok := w.(*statusRecorder); ok {
			rec.user = u.Username
		}
		h(w, r.WithContext(context.WithValue(r.Context(), userKey, u)))
	})
}

// csrf requires a custom header on state-changing API requests. Browsers cannot send custom
// headers cross-origin without a CORS preflight, which this server never approves.
func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet && r.Method != http.MethodHead {
			if r.Header.Get(csrfHeader) != "1" {
				writeErr(w, http.StatusForbidden, "csrf", "missing "+csrfHeader+" header")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		if !strings.HasPrefix(r.URL.Path, "/api/") && !strings.HasPrefix(r.URL.Path, "/provider/") {
			h.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; font-src 'self'; script-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		}
		next.ServeHTTP(w, r)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
	user   string
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.status == 0 {
		r.status = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r)
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		s.access.LogAttrs(r.Context(), slog.LevelInfo, "request",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", status),
			slog.Int("bytes", rec.bytes),
			slog.Float64("duration_ms", float64(time.Since(start).Microseconds())/1000),
			slog.String("ip", s.clientIP(r)),
			slog.String("user", rec.user),
			slog.String("user_agent", r.UserAgent()),
		)
	})
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}
				s.log.Error("panic in handler", "path", r.URL.Path, "panic", v)
				writeErr(w, http.StatusInternalServerError, "internal", "internal error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) clientIP(r *http.Request) string {
	if s.cfg.TrustProxyHeaders {
		if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
			first, _, _ := strings.Cut(xff, ",")
			return strings.TrimSpace(first)
		}
		if xr := r.Header.Get("X-Real-Ip"); xr != "" {
			return strings.TrimSpace(xr)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// static serves the embedded UI with an SPA fallback to index.html.
func (s *Server) static() http.Handler {
	files := http.FileServerFS(s.web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/")
		if p == "" || p == "index.html" {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, s.web, "index.html")
			return
		}
		if _, err := fs.Stat(s.web, p); err != nil {
			w.Header().Set("Cache-Control", "no-cache")
			http.ServeFileFS(w, r, s.web, "index.html")
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
}

// --- helpers ---------------------------------------------------------------------------

type apiError struct {
	Error   string            `json:"error"`
	Code    string            `json:"code"`
	Details map[string]string `json:"details,omitempty"`
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, apiError{Error: msg, Code: code})
}

// validationErr reports field errors (field -> message).
func validationErr(w http.ResponseWriter, fields map[string]string) {
	writeJSON(w, http.StatusUnprocessableEntity, apiError{Error: "validation failed", Code: "validation", Details: fields})
}

func (s *Server) storeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeErr(w, http.StatusNotFound, "not_found", "not found")
	case errors.Is(err, store.ErrConflict):
		writeErr(w, http.StatusConflict, "conflict", "an object with this name already exists")
	default:
		s.log.Error("store error", "err", err)
		writeErr(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	if err := json.NewDecoder(r.Body).Decode(dst); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid id")
		return 0, false
	}
	return id, true
}
