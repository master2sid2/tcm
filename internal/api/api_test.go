package api

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/master2sid2/tcm/internal/auth"
	"github.com/master2sid2/tcm/internal/certs"
	"github.com/master2sid2/tcm/internal/config"
	"github.com/master2sid2/tcm/internal/discovery"
	"github.com/master2sid2/tcm/internal/store"
	"github.com/master2sid2/tcm/web"
)

// fakeTraefik serves the parts of the Traefik API that TCM reads.
func fakeTraefik(t *testing.T) *httptest.Server {
	t.Helper()
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_, _ = io.WriteString(w, `{"Version":"3.6.0","startDate":"2026-12-01T10:00:00.123456789Z"}`)
		case "/api/entrypoints":
			_, _ = io.WriteString(w, `[{"name":"web","address":":80"},{"name":"pg","address":":5432"},{"name":"dns","address":":53/udp"}]`)
		case "/api/http/routers":
			_, _ = io.WriteString(w, `[{"name":"whoami@docker","provider":"docker","service":"whoami","rule":"Host(`+"`w.test`"+`)","entryPoints":["web"],"status":"enabled"}]`)
		case "/api/tcp/routers":
			// Same name as the HTTP router: protocols are separate namespaces.
			_, _ = io.WriteString(w, `[{"name":"whoami@docker","provider":"docker","service":"pg","rule":"HostSNI(`+"`*`"+`)","entryPoints":["pg"],"status":"enabled"}]`)
		case "/api/udp/routers":
			http.NotFound(w, r) // older Traefik without UDP
		default:
			_, _ = io.WriteString(w, `[]`)
		}
	}))
	t.Cleanup(ts.Close)
	return ts
}

type client struct {
	t      *testing.T
	base   string
	cookie *http.Cookie
	token  string
	csrf   bool
}

func (c *client) do(method, path string, body any) (int, map[string]any) {
	c.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequestWithContext(c.t.Context(), method, c.base+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	if c.csrf {
		req.Header.Set(csrfHeader, "1")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	if len(raw) > 0 && raw[0] == '{' {
		_ = json.Unmarshal(raw, &out)
	}
	return res.StatusCode, out
}

func (c *client) must(want int, method, path string, body any) map[string]any {
	c.t.Helper()
	got, out := c.do(method, path, body)
	if got != want {
		c.t.Fatalf("%s %s: status %d, want %d: %v", method, path, got, want, out)
	}
	return out
}

func newTestServer(t *testing.T) (*httptest.Server, *store.Store, *client) {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir, SessionTTL: time.Hour, SetupToken: "setup-secret", PollTimeout: 2 * time.Second}
	st, err := store.Open(t.Context(), filepath.Join(dir, "tcm.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	log := slog.New(slog.DiscardHandler)
	srv, err := New(t.Context(), Deps{
		Config: cfg, Store: st, Log: log, Access: log, Poller: discovery.NewPoller(st, log, 30*time.Second, 2*time.Second),
		Certs: certs.NewManager(st), Web: web.FS(), Version: "test",
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)

	// Complete the setup and keep the session cookie.
	b, _ := json.Marshal(map[string]string{"token": "setup-secret", "username": "admin", "password": "password123"})
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+"/api/v1/setup", bytes.NewReader(b))
	req.Header.Set(csrfHeader, "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusCreated || len(res.Cookies()) == 0 {
		t.Fatalf("setup: %d", res.StatusCode)
	}
	return ts, st, &client{t: t, base: ts.URL, cookie: res.Cookies()[0], csrf: true}
}

func (c *client) newToken(role string) string {
	c.t.Helper()
	out := c.must(http.StatusCreated, http.MethodPost, "/api/v1/tokens", map[string]any{"name": "t-" + role, "role": role})
	secret, _ := out["secret"].(string)
	if !strings.HasPrefix(secret, tokenPrefix) {
		c.t.Fatalf("secret = %q", secret)
	}
	return secret
}

func TestTokenAuthentication(t *testing.T) {
	ts, st, session := newTestServer(t)
	secret := session.newToken(store.RoleAdmin)
	api := &client{t: t, base: ts.URL, token: secret}

	if me := api.must(http.StatusOK, http.MethodGet, "/api/v1/auth/me", nil); me["role"] != "admin" {
		t.Fatalf("me = %v", me)
	}
	// Tokens need no CSRF header, but cannot manage credentials.
	api.must(http.StatusOK, http.MethodPut, "/api/v1/settings", map[string]any{"pollInterval": 10})
	if _, out := api.do(http.MethodPost, "/api/v1/tokens", map[string]any{"name": "x"}); out["code"] != "session_required" {
		t.Fatalf("token minting a token: %v", out)
	}
	api.must(http.StatusForbidden, http.MethodPost, "/api/v1/auth/password", map[string]any{"current": "a", "new": "b"})

	// The token role caps the owner's role.
	viewer := &client{t: t, base: ts.URL, token: session.newToken(store.RoleViewer)}
	viewer.must(http.StatusOK, http.MethodGet, "/api/v1/servers", nil)
	viewer.must(http.StatusForbidden, http.MethodPut, "/api/v1/middlewares/x", map[string]any{"type": "headers"})
	session.must(http.StatusUnprocessableEntity, http.MethodPost, "/api/v1/tokens", map[string]any{"name": "bad", "role": "root"})

	// Unknown, expired and revoked tokens, and disabled owners, are refused.
	(&client{t: t, base: ts.URL, token: tokenPrefix + "nope"}).must(http.StatusUnauthorized, http.MethodGet, "/api/v1/servers", nil)
	expired := tokenPrefix + "expired-secret"
	if err := st.CreateToken(t.Context(), &store.APIToken{UserID: 1, Name: "old", TokenHash: auth.HashToken(expired), Prefix: "tcm_ex", Role: "admin",
		ExpiresAt: new(time.Now().Add(-time.Hour))}); err != nil {
		t.Fatal(err)
	}
	if _, out := (&client{t: t, base: ts.URL, token: expired}).do(http.MethodGet, "/api/v1/servers", nil); out["error"] != "API token expired" {
		t.Fatalf("expired: %v", out)
	}
	var tokens []map[string]any
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/tokens", nil)
	req.AddCookie(session.cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewDecoder(res.Body).Decode(&tokens)
	_ = res.Body.Close()
	if len(tokens) != 3 {
		t.Fatalf("tokens = %v", tokens)
	}
	for _, tk := range tokens {
		if tk["name"] == "t-admin" && (tk["lastUsedAt"] == nil || tk["expired"] != false) {
			t.Fatalf("used token: %v", tk)
		}
		if tk["name"] == "old" && tk["expired"] != true {
			t.Fatalf("expired token: %v", tk)
		}
		if tk["name"] == "t-viewer" {
			session.must(http.StatusNoContent, http.MethodDelete, "/api/v1/tokens/"+jsonNum(tk["id"]), nil)
		}
	}
	viewer.must(http.StatusUnauthorized, http.MethodGet, "/api/v1/servers", nil)
}

func TestSessionCSRFAndLegacyPaths(t *testing.T) {
	ts, _, session := newTestServer(t)
	noCSRF := &client{t: t, base: ts.URL, cookie: session.cookie}
	if _, out := noCSRF.do(http.MethodPut, "/api/v1/settings", map[string]any{}); out["code"] != "csrf" {
		t.Fatalf("session write without CSRF header: %v", out)
	}
	// The unversioned 0.1 paths keep working.
	session.must(http.StatusOK, http.MethodGet, "/api/servers", nil)
	session.must(http.StatusOK, http.MethodGet, "/api/version", nil)
	// A basic-auth header added by a proxy in front of TCM does not break the session.
	req, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, ts.URL+"/api/v1/auth/me", nil)
	req.AddCookie(session.cookie)
	req.SetBasicAuth("proxy", "user")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("basic auth + cookie: %d", res.StatusCode)
	}
	var doc map[string]any
	res, err = http.Get(ts.URL + "/api/v1/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewDecoder(res.Body).Decode(&doc)
	_ = res.Body.Close()
	if doc["openapi"] != "3.1.0" || doc["info"].(map[string]any)["version"] != "test" {
		t.Fatalf("openapi: %v", doc["info"])
	}
}

func TestIdempotentUpserts(t *testing.T) {
	ts, _, session := newTestServer(t)
	traefik := fakeTraefik(t)
	api := &client{t: t, base: ts.URL, token: session.newToken(store.RoleEditor)}

	// Servers: create by name with defaults, then update partially.
	sv := api.must(http.StatusCreated, http.MethodPut, "/api/v1/servers/app-01", map[string]any{"apiUrl": traefik.URL})
	if sv["enabled"] != true || sv["autoPublish"] != true || sv["upstreamMode"] != "auto" {
		t.Fatalf("defaults: %v", sv)
	}
	api.must(http.StatusOK, http.MethodPut, "/api/v1/servers/app-01", map[string]any{"apiUrl": traefik.URL})
	api.must(http.StatusOK, http.MethodPatch, "/api/v1/servers/app-01", map[string]any{"notes": "rack 3"})
	got := api.must(http.StatusOK, http.MethodGet, "/api/v1/servers/"+jsonNum(sv["id"]), nil)
	if got["notes"] != "rack 3" || got["apiUrl"] != traefik.URL {
		t.Fatalf("partial update lost fields: %v", got)
	}
	api.must(http.StatusUnprocessableEntity, http.MethodPut, "/api/v1/servers/123x", map[string]any{"name": "other", "apiUrl": traefik.URL})
	api.must(http.StatusUnprocessableEntity, http.MethodPost, "/api/v1/servers", map[string]any{"name": "42", "apiUrl": traefik.URL})

	// Discovered routes are found by server and router name.
	api.must(http.StatusOK, http.MethodPost, "/api/v1/servers/app-01/sync", nil)
	routes := api.must(http.StatusOK, http.MethodGet, "/api/v1/routes?server=app-01&name=whoami&protocol=http", nil)["routes"].([]any)
	if len(routes) != 1 {
		t.Fatalf("routes = %v", routes)
	}
	id := jsonNum(routes[0].(map[string]any)["id"])
	if r := api.must(http.StatusOK, http.MethodPatch, "/api/v1/routes/"+id, map[string]any{"enabled": false}); r["enabled"] != false || r["rule"] != "Host(`w.test`)" {
		t.Fatalf("route patch: %v", r)
	}

	// TCP routers are imported next to HTTP ones; the missing UDP endpoint is not an error.
	tcp := api.must(http.StatusOK, http.MethodGet, "/api/v1/routes?server=app-01&protocol=tcp", nil)
	if rs := tcp["routes"].([]any); len(rs) != 1 || rs[0].(map[string]any)["sourceName"] != "whoami@docker" {
		t.Fatalf("tcp routes = %v", tcp["routes"])
	}
	tcpID := jsonNum(tcp["routes"].([]any)[0].(map[string]any)["id"])
	if p := tcp["plans"].(map[string]any)[tcpID].(map[string]any); p["published"] != true || p["protocol"] != "tcp" {
		t.Fatalf("tcp plan = %v", p)
	}
	api.must(http.StatusUnprocessableEntity, http.MethodPatch, "/api/v1/routes/"+tcpID, map[string]any{"protocol": "udp"})

	// Manual TCP and UDP routes take host:port upstreams and an LB entry point.
	ssh := map[string]any{"protocol": "tcp", "rule": "HostSNI(`*`)", "upstreams": []string{"10.0.0.9:22"}, "lbEntryPoints": []string{"ssh"}}
	api.must(http.StatusCreated, http.MethodPut, "/api/v1/routes/ssh", ssh)
	api.must(http.StatusUnprocessableEntity, http.MethodPut, "/api/v1/routes/ssh2",
		map[string]any{"protocol": "tcp", "rule": "HostSNI(`*`)", "upstreams": []string{"http://10.0.0.9:22"}, "lbEntryPoints": []string{"ssh"}})
	api.must(http.StatusUnprocessableEntity, http.MethodPut, "/api/v1/routes/dns", map[string]any{"protocol": "udp", "upstreams": []string{"10.0.0.53:53"}})
	dns := api.must(http.StatusCreated, http.MethodPut, "/api/v1/routes/dns",
		map[string]any{"protocol": "udp", "upstreams": []string{"10.0.0.53:53"}, "lbEntryPoints": []string{"dns"}})
	if dns["rule"] != "" || dns["protocol"] != "udp" {
		t.Fatalf("udp route = %v", dns)
	}
	cfg := api.must(http.StatusOK, http.MethodGet, "/api/v1/config", nil)
	if text := cfg["text"].(string); !strings.Contains(text, `"tcp"`) || !strings.Contains(text, `"udp"`) {
		t.Fatalf("config has no tcp/udp sections: %v", cfg)
	}
	api.must(http.StatusNoContent, http.MethodDelete, "/api/v1/routes/ssh", nil)
	api.must(http.StatusNoContent, http.MethodDelete, "/api/v1/routes/dns", nil)

	// Manual routes: upsert by name, linked to a server by name.
	nas := map[string]any{"rule": "Host(`nas.lan`)", "upstreams": []string{"http://10.0.0.9:5000"}, "server": "app-01"}
	r := api.must(http.StatusCreated, http.MethodPut, "/api/v1/routes/nas", nas)
	if r["serverId"] == nil || r["enabled"] != true || r["passHostHeader"] != true {
		t.Fatalf("manual route: %v", r)
	}
	api.must(http.StatusOK, http.MethodPut, "/api/v1/routes/nas", nas)
	if n := len(api.must(http.StatusOK, http.MethodGet, "/api/v1/routes?source=manual", nil)["routes"].([]any)); n != 1 {
		t.Fatalf("manual routes = %d", n)
	}

	// Middlewares: present maps replace the stored value instead of merging into it.
	api.must(http.StatusCreated, http.MethodPut, "/api/v1/middlewares/sec", map[string]any{"type": "headers", "config": map[string]any{"frameDeny": true}})
	m := api.must(http.StatusOK, http.MethodPut, "/api/v1/middlewares/sec", map[string]any{"config": map[string]any{"stsSeconds": 60}})
	if cfg := m["config"].(map[string]any); cfg["frameDeny"] != nil || m["type"] != "headers" {
		t.Fatalf("middleware = %v", m)
	}
	api.must(http.StatusNoContent, http.MethodDelete, "/api/v1/middlewares/sec", nil)
	api.must(http.StatusNotFound, http.MethodGet, "/api/v1/middlewares/sec", nil)
	api.must(http.StatusNoContent, http.MethodDelete, "/api/v1/routes/nas", nil)

	// Settings: partial update keeps the rest.
	admin := &client{t: t, base: ts.URL, token: session.newToken(store.RoleAdmin)}
	set := admin.must(http.StatusOK, http.MethodPatch, "/api/v1/settings", map[string]any{"pollInterval": 15})
	if set["pollInterval"] != float64(15) || set["httpEntryPoint"] != "web" {
		t.Fatalf("settings = %v", set)
	}

	// Users: upsert by username; a password is required on create only.
	admin.must(http.StatusUnprocessableEntity, http.MethodPut, "/api/v1/users/ci-bot", map[string]any{"role": "editor"})
	admin.must(http.StatusCreated, http.MethodPut, "/api/v1/users/ci-bot", map[string]any{"role": "editor", "password": "long-enough-1"})
	if u := admin.must(http.StatusOK, http.MethodPut, "/api/v1/users/ci-bot", map[string]any{"disabled": true}); u["role"] != "editor" || u["disabled"] != true {
		t.Fatalf("user = %v", u)
	}
	admin.must(http.StatusNoContent, http.MethodDelete, "/api/v1/users/ci-bot", nil)
}

func jsonNum(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestClaimKey(t *testing.T) {
	for _, c := range []struct{ proto, rule, want string }{
		{"", "Host(`a.lan`)", "http|Host(`a.lan`)"},
		{"http", "Host( \"a.lan\" )", "http|Host(`a.lan`)"},
		{"tcp", "HostSNI(`db.lan`)", "tcp|HostSNI(`db.lan`)"},
		{"tcp", "HostSNI(`*`)", ""}, // competes per entry point only
		{"udp", "", ""},
		{"http", "", ""},
	} {
		if got := claimKey(c.proto, c.rule); got != c.want {
			t.Errorf("claimKey(%q, %q) = %q, want %q", c.proto, c.rule, got, c.want)
		}
	}
}

func (c *client) list(path string) []map[string]any {
	c.t.Helper()
	req, _ := http.NewRequestWithContext(c.t.Context(), http.MethodGet, c.base+path, nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer res.Body.Close()
	var out []map[string]any
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		c.t.Fatalf("GET %s: %v", path, err)
	}
	return out
}

func TestCALifecycle(t *testing.T) {
	ts, _, session := newTestServer(t)
	api := &client{t: t, base: ts.URL, token: session.newToken(store.RoleAdmin)}

	api.must(http.StatusNotFound, http.MethodDelete, "/api/v1/ca", nil)
	api.must(http.StatusOK, http.MethodPost, "/api/v1/ca/generate", map[string]any{"commonName": "Test CA", "years": 1})
	nas := map[string]any{"rule": "Host(`nas.lan`)", "upstreams": []string{"http://10.0.0.9:5000"}, "tlsMode": "on", "certMode": "ca"}
	api.must(http.StatusCreated, http.MethodPut, "/api/v1/routes/nas", nas)

	// The route serves a CA certificate, so the CA cannot go.
	certList := api.list("/api/v1/certs")
	if len(certList) != 1 || len(certList[0]["routes"].([]any)) != 1 {
		t.Fatalf("certs = %v", certList)
	}
	if info := api.must(http.StatusOK, http.MethodGet, "/api/v1/ca", nil); len(info["usage"].(map[string]any)["routes"].([]any)) != 1 {
		t.Fatalf("ca usage = %v", info)
	}
	if _, out := api.do(http.MethodDelete, "/api/v1/ca", nil); out["code"] != "ca_in_use" || !strings.Contains(out["error"].(string), "nas") {
		t.Fatalf("delete in use: %v", out)
	}
	if out := api.must(http.StatusOK, http.MethodPost, "/api/v1/certs/purge-unused", nil); out["deleted"] != float64(0) {
		t.Fatalf("purge kept nothing: %v", out)
	}

	// A disabled route still set to "ca" keeps the CA; another certificate mode frees it.
	api.must(http.StatusOK, http.MethodPatch, "/api/v1/routes/nas", map[string]any{"enabled": false})
	api.must(http.StatusConflict, http.MethodDelete, "/api/v1/ca", nil)
	api.must(http.StatusOK, http.MethodPatch, "/api/v1/routes/nas", map[string]any{"certMode": "none"})
	if c := api.list("/api/v1/certs"); len(c) != 1 || len(c[0]["routes"].([]any)) != 0 {
		t.Fatalf("unused cert = %v", c)
	}
	if out := api.must(http.StatusOK, http.MethodPost, "/api/v1/certs/purge-unused", nil); out["deleted"] != float64(1) {
		t.Fatalf("purge = %v", out)
	}

	// The default certificate mode counts as a use too.
	api.must(http.StatusOK, http.MethodPatch, "/api/v1/settings", map[string]any{"defaultCertMode": "ca"})
	api.must(http.StatusConflict, http.MethodDelete, "/api/v1/ca", nil)
	api.must(http.StatusOK, http.MethodPatch, "/api/v1/settings", map[string]any{"defaultCertMode": "none"})
	api.must(http.StatusNoContent, http.MethodDelete, "/api/v1/ca", nil)
	if info := api.must(http.StatusOK, http.MethodGet, "/api/v1/ca", nil); info["configured"] != false {
		t.Fatalf("ca after delete = %v", info)
	}
}

func TestMissingAction(t *testing.T) {
	ts, _, session := newTestServer(t)
	var routers atomic.Value
	routers.Store(`[{"name":"a@docker","provider":"docker","service":"a","rule":"Host(` + "`a.test`" + `)","status":"enabled"},` +
		`{"name":"b@docker","provider":"docker","service":"b","rule":"Host(` + "`b.test`" + `)","status":"enabled"},` +
		`{"name":"catchall@docker","provider":"docker","service":"t","rule":"HostRegexp(` + "`{host:.+}`" + `)","status":"enabled"}]`)
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/version":
			_, _ = io.WriteString(w, `{"Version":"3.6.0","startDate":"2026-12-01T10:00:00Z"}`)
		case "/api/http/routers":
			_, _ = io.WriteString(w, routers.Load().(string))
		default:
			_, _ = io.WriteString(w, `[]`)
		}
	}))
	t.Cleanup(app.Close)
	api := &client{t: t, base: ts.URL, token: session.newToken(store.RoleAdmin)}

	api.must(http.StatusCreated, http.MethodPut, "/api/v1/servers/app", map[string]any{"apiUrl": app.URL, "missingAction": "disable"})
	api.must(http.StatusUnprocessableEntity, http.MethodPatch, "/api/v1/servers/app", map[string]any{"missingAction": "nope"})
	api.must(http.StatusUnprocessableEntity, http.MethodPatch, "/api/v1/settings", map[string]any{"missingAction": "nope"})
	api.must(http.StatusOK, http.MethodPost, "/api/v1/servers/app/sync", nil) // creation may have synced already
	if rs := api.must(http.StatusOK, http.MethodGet, "/api/v1/routes", nil)["routes"].([]any); len(rs) != 2 {
		t.Fatalf("catch-all imported: %v", rs)
	}

	// Server override "disable": b vanishes, is flagged missing and disabled.
	routers.Store(`[{"name":"a@docker","provider":"docker","service":"a","rule":"Host(` + "`a.test`" + `)","status":"enabled"}]`)
	api.must(http.StatusOK, http.MethodPost, "/api/v1/servers/app/sync", nil)
	b := api.must(http.StatusOK, http.MethodGet, "/api/v1/routes?name=b", nil)["routes"].([]any)[0].(map[string]any)
	if b["missing"] != true || b["enabled"] != false {
		t.Fatalf("b = %v", b)
	}

	// Global "delete" applies once the server follows the global setting; already missing routes go too.
	api.must(http.StatusOK, http.MethodPatch, "/api/v1/settings", map[string]any{"missingAction": "delete"})
	api.must(http.StatusOK, http.MethodPatch, "/api/v1/servers/app", map[string]any{"missingAction": ""})
	api.must(http.StatusOK, http.MethodPost, "/api/v1/servers/app/sync", nil) // saving the server may have synced already
	if rs := api.must(http.StatusOK, http.MethodGet, "/api/v1/routes", nil)["routes"].([]any); len(rs) != 1 {
		t.Fatalf("routes = %v", rs)
	}
}
