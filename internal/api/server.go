// Package api exposes the JSON API, the Traefik HTTP-provider endpoint and the embedded UI.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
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
	apiPrefix     = "/api/v1"
	// tokenPrefix starts every API token secret, so tokens are recognizable (and scannable) in code and logs.
	tokenPrefix = "tcm_"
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

	// routes lists the registered API patterns ("METHOD /path"), checked against the OpenAPI document in tests.
	routes []string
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

	// api registers an API route; pattern is "METHOD /path" relative to apiPrefix.
	s.routes = s.routes[:0]
	api := func(pattern string, h http.Handler) {
		method, path, _ := strings.Cut(pattern, " ")
		mux.Handle(method+" "+apiPrefix+path, h)
		s.routes = append(s.routes, pattern)
	}
	public := func(p string, h http.HandlerFunc) { api(p, h) }
	viewer := func(p string, h http.HandlerFunc) { api(p, s.require(store.RoleViewer, h)) }
	editor := func(p string, h http.HandlerFunc) { api(p, s.require(store.RoleEditor, h)) }
	admin := func(p string, h http.HandlerFunc) { api(p, s.require(store.RoleAdmin, h)) }
	// Endpoints that manage credentials are not available to API tokens.
	session := func(p string, h http.HandlerFunc) { api(p, s.require(store.RoleViewer, s.sessionOnly(h))) }

	public("GET /setup/status", s.handleSetupStatus)
	public("GET /version", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"version": s.version})
	})
	public("GET /openapi.json", s.handleOpenAPI)
	public("POST /setup", s.handleSetup)
	public("POST /auth/login", s.handleLogin)

	session("POST /auth/logout", s.handleLogout)
	viewer("GET /auth/me", s.handleMe)
	session("POST /auth/password", s.handleChangePassword)

	session("GET /tokens", s.handleListTokens)
	session("POST /tokens", s.handleCreateToken)
	session("DELETE /tokens/{id}", s.handleDeleteToken)

	viewer("GET /overview", s.handleOverview)

	admin("GET /users", s.handleListUsers)
	admin("POST /users", s.handleCreateUser)
	admin("GET /users/{ref}", s.handleGetUser)
	admin("PUT /users/{ref}", s.handlePutUser)
	admin("PATCH /users/{ref}", s.handlePutUser)
	admin("DELETE /users/{ref}", s.handleDeleteUser)

	viewer("GET /servers", s.handleListServers)
	editor("POST /servers", s.handleCreateServer)
	editor("POST /servers/test", s.handleTestServer)
	viewer("GET /servers/{ref}", s.handleGetServer)
	editor("PUT /servers/{ref}", s.handlePutServer)
	editor("PATCH /servers/{ref}", s.handlePutServer)
	editor("DELETE /servers/{ref}", s.handleDeleteServer)
	editor("POST /servers/{ref}/sync", s.handleSyncServer)
	editor("POST /sync", s.handleSyncAll)

	viewer("GET /routes", s.handleListRoutes)
	editor("POST /routes", s.handleCreateRoute)
	editor("POST /routes/bulk", s.handleBulkRoutes)
	editor("POST /routes/purge-missing", s.handlePurgeMissing)
	viewer("GET /routes/{ref}", s.handleGetRoute)
	editor("PUT /routes/{ref}", s.handlePutRoute)
	editor("PATCH /routes/{ref}", s.handlePutRoute)
	editor("DELETE /routes/{ref}", s.handleDeleteRoute)

	viewer("GET /middlewares", s.handleListMiddlewares)
	editor("POST /middlewares", s.handleCreateMiddleware)
	viewer("GET /middlewares/{ref}", s.handleGetMiddleware)
	editor("PUT /middlewares/{ref}", s.handlePutMiddleware)
	editor("PATCH /middlewares/{ref}", s.handlePutMiddleware)
	editor("DELETE /middlewares/{ref}", s.handleDeleteMiddleware)

	viewer("GET /settings", s.handleGetSettings)
	admin("PUT /settings", s.handleSaveSettings)
	admin("PATCH /settings", s.handleSaveSettings)
	admin("POST /settings/provider-token", s.handleRotateProviderToken)

	viewer("GET /ca", s.handleCAInfo)
	viewer("GET /ca/cert.pem", s.handleCACert)
	admin("POST /ca/generate", s.handleCAGenerate)
	admin("POST /ca/import", s.handleCAImport)
	admin("DELETE /ca", s.handleCADelete)
	viewer("GET /certs", s.handleListCerts)
	editor("DELETE /certs/{id}", s.handleDeleteCert)
	editor("POST /certs/purge-unused", s.handlePurgeUnusedCerts)

	viewer("GET /config", s.handleConfigPreview)
	viewer("GET /system", s.handleSystem)

	mux.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeErr(w, http.StatusNotFound, "not_found", "unknown endpoint")
	}))
	mux.Handle("/", s.static())

	return s.recoverer(s.accessLog(legacyAPI(s.securityHeaders(s.csrf(mux)))))
}

// legacyAPI serves the unversioned /api/... paths of TCM 0.1 as aliases of /api/v1/....
func legacyAPI(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rest, ok := strings.CutPrefix(r.URL.Path, "/api/"); ok && rest != "v1" && !strings.HasPrefix(rest, "v1/") {
			r = r.Clone(r.Context())
			r.URL.Path = apiPrefix + "/" + rest
			r.URL.RawPath = ""
		}
		next.ServeHTTP(w, r)
	})
}

// --- middleware ------------------------------------------------------------------------

type ctxKey int

const (
	userKey ctxKey = iota + 1
	tokenKey
)

// userFrom returns the authenticated user. For API tokens its Role is the effective role of the token.
func userFrom(ctx context.Context) *store.User {
	u, _ := ctx.Value(userKey).(*store.User)
	return u
}

// tokenFrom returns the API token of the request, or nil for a browser session.
func tokenFrom(ctx context.Context) *store.APIToken {
	t, _ := ctx.Value(tokenKey).(*store.APIToken)
	return t
}

var roleRank = map[string]int{store.RoleViewer: 1, store.RoleEditor: 2, store.RoleAdmin: 3}

// bearerToken returns the API token secret of an "Authorization: Bearer tcm_..." header.
// Other Authorization headers (e.g. basic auth added by a proxy in front of TCM) are ignored.
func bearerToken(r *http.Request) (string, bool) {
	v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	v = strings.TrimSpace(v)
	return v, ok && strings.HasPrefix(v, tokenPrefix)
}

// authenticate resolves the caller from an API token or the session cookie. On failure the
// returned user is nil and msg explains why.
func (s *Server) authenticate(r *http.Request) (u *store.User, tok *store.APIToken, msg string) {
	ctx := r.Context()
	if secret, ok := bearerToken(r); ok {
		t, owner, err := s.st.TokenByHash(ctx, auth.HashToken(secret))
		switch {
		case err != nil:
			if !errors.Is(err, store.ErrNotFound) {
				s.log.Error("token lookup", "err", err)
			}
			return nil, nil, "invalid API token"
		case t.Expired():
			return nil, nil, "API token expired"
		case owner.Disabled:
			return nil, nil, "the token owner is disabled"
		}
		if t.LastUsedAt == nil || time.Since(*t.LastUsedAt) > time.Minute {
			if err := s.st.TouchToken(ctx, t.ID, s.clientIP(r)); err != nil {
				s.log.Warn("touch token", "err", err)
			}
		}
		eff := *owner
		if roleRank[t.Role] < roleRank[eff.Role] {
			eff.Role = t.Role
		}
		return &eff, t, ""
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil, nil, "authentication required"
	}
	u, err = s.st.SessionUser(ctx, auth.HashToken(c.Value))
	if err != nil || u.Disabled {
		return nil, nil, "session expired"
	}
	return u, nil, ""
}

// require authenticates the request (API token or session cookie) and checks the role.
func (s *Server) require(role string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, tok, msg := s.authenticate(r)
		if u == nil {
			writeErr(w, http.StatusUnauthorized, "unauthorized", msg)
			return
		}
		if roleRank[u.Role] < roleRank[role] {
			writeErr(w, http.StatusForbidden, "forbidden", "insufficient permissions")
			return
		}
		ctx := context.WithValue(r.Context(), userKey, u)
		if tok != nil {
			ctx = context.WithValue(ctx, tokenKey, tok)
		}
		if rec, ok := w.(*statusRecorder); ok {
			rec.user = actor(ctx)
		}
		h(w, r.WithContext(ctx))
	})
}

// actor names the caller in logs: the username, plus the token name for API tokens.
func actor(ctx context.Context) string {
	u := userFrom(ctx)
	if u == nil {
		return ""
	}
	if t := tokenFrom(ctx); t != nil {
		return u.Username + " (token " + t.Name + ")"
	}
	return u.Username
}

// sessionOnly refuses API tokens: credentials (password, tokens) are managed from the UI only,
// so a leaked token cannot mint new tokens or lock the owner out.
func (s *Server) sessionOnly(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if tokenFrom(r.Context()) != nil {
			writeErr(w, http.StatusForbidden, "session_required", "this endpoint is not available to API tokens")
			return
		}
		h(w, r)
	}
}

// csrf requires a custom header on state-changing API requests made with the session cookie.
// Browsers cannot send custom headers cross-origin without a CORS preflight, which this server
// never approves. Requests authenticated with an API token carry no ambient credentials and
// are exempt.
func (s *Server) csrf(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") && r.Method != http.MethodGet && r.Method != http.MethodHead {
			if _, isToken := bearerToken(r); !isToken && r.Header.Get(csrfHeader) != "1" {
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

// decode reads a JSON object into dst. When dst already holds values (the current state on
// update, the defaults on create) the body is merged onto them at the top level: absent fields
// keep their value, present ones (including whole lists and maps) replace it. PUT and PATCH
// therefore both accept partial objects.
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	var patch map[string]json.RawMessage
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil || patch == nil {
		msg := "expected a JSON object"
		if err != nil {
			msg = "invalid JSON: " + err.Error()
		}
		writeErr(w, http.StatusBadRequest, "bad_request", msg)
		return false
	}
	base, err := json.Marshal(dst)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return false
	}
	merged := map[string]json.RawMessage{}
	_ = json.Unmarshal(base, &merged)
	for k, v := range patch {
		// encoding/json matches keys case-insensitively: drop the current value under any spelling.
		maps.DeleteFunc(merged, func(mk string, _ json.RawMessage) bool { return strings.EqualFold(mk, k) })
		merged[k] = v
	}
	b, _ := json.Marshal(merged)
	reflect.ValueOf(dst).Elem().SetZero()
	if err := json.Unmarshal(b, dst); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid JSON: "+err.Error())
		return false
	}
	return true
}

// pathRef splits the {ref} path value into a numeric ID or, when it is not a number, a name.
func pathRef(r *http.Request) (id int64, name string) {
	ref := r.PathValue("ref")
	if n, err := strconv.ParseInt(ref, 10, 64); err == nil && n > 0 {
		return n, ""
	}
	return 0, ref
}

// isNumber reports whether s is all digits; such names would be ambiguous with IDs in {ref}.
func isNumber(s string) bool {
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}

func pathID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeErr(w, http.StatusBadRequest, "bad_request", "invalid id")
		return 0, false
	}
	return id, true
}
