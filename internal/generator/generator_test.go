package generator

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/master2sid2/tcm/internal/store"
)

type fakeCerts struct{ calls int }

func (f *fakeCerts) CertFor(_ context.Context, hosts []string) (string, string, error) {
	f.calls++
	return "CERT:" + strings.Join(hosts, ","), "KEY", nil
}

func server() *store.Server {
	return &store.Server{
		ID: 1, Name: "App 01", Slug: "app-01", APIURL: "http://10.0.0.5:8080", Enabled: true, UpstreamMode: store.UpstreamAuto,
		EntryPoints: []store.EntryPoint{{Name: "web", Port: 80}, {Name: "websecure", Port: 8443}},
	}
}

func discovered(id int64, name, rule string, tls *store.AppTLS, eps []string, mws ...string) *store.Route {
	return &store.Route{
		ID: id, ServerID: new(int64(1)), Source: store.SourceDiscovered, SourceName: name, Enabled: true, Rule: rule,
		AppTLS: tls, AppEntryPoints: eps, AppMiddlewares: mws, TLSMode: store.ModeAuto, CertMode: store.CertAuto,
		Redirect: store.ModeAuto, MwMode: store.MwInherit, PassHostHeader: true,
	}
}

func gen(t *testing.T, in *Input) *Result {
	t.Helper()
	if in.Settings.HTTPEntryPoint == "" {
		in.Settings = store.DefaultSettings()
	}
	return Generate(t.Context(), in, &fakeCerts{})
}

func TestTLSRouteFollowsAppResolverAndRedirects(t *testing.T) {
	in := &Input{
		Resolvers: []string{"le"},
		Servers:   []*store.Server{server()},
		Routes:    []*store.Route{discovered(1, "whoami@docker", "Host(`a.example.com`)", &store.AppTLS{CertResolver: "le"}, []string{"websecure"})},
	}
	res := gen(t, in)
	r := res.Config.HTTP.Routers["app-01-whoami-docker"]
	if r == nil {
		t.Fatalf("router missing: %v", keys(res.Config.HTTP.Routers))
	}
	if r.TLS == nil || r.TLS.CertResolver != "le" || !slices.Equal(r.EntryPoints, []string{"websecure"}) {
		t.Fatalf("unexpected router: %+v tls=%+v", r, r.TLS)
	}
	redir := res.Config.HTTP.Routers["app-01-whoami-docker-redirect"]
	if redir == nil || !slices.Equal(redir.EntryPoints, []string{"web"}) || redir.Middlewares[0] != "tcm-redirect-https" {
		t.Fatalf("redirect router: %+v", redir)
	}
	svc := res.Config.HTTP.Services["app-01-whoami-docker"]
	if got := svc.LoadBalancer.Servers[0].URL; got != "https://10.0.0.5:8443" {
		t.Fatalf("upstream = %s", got)
	}
	if svc.LoadBalancer.ServersTransport != "tcm-skipverify" {
		t.Fatalf("https upstream must skip verify by default")
	}
	if !res.Plans[1].Published || res.Plans[1].CertResolver != "le" {
		t.Fatalf("plan: %+v", res.Plans[1])
	}
}

func TestPlainRouteAndRedirectOff(t *testing.T) {
	rt := discovered(1, "app@docker", "Host(`b.example.com`)", nil, []string{"web"})
	in := &Input{Servers: []*store.Server{server()}, Routes: []*store.Route{rt}}
	res := gen(t, in)
	r := res.Config.HTTP.Routers["app-01-app-docker"]
	if r.TLS != nil || !slices.Equal(r.EntryPoints, []string{"web"}) {
		t.Fatalf("plain router: %+v", r)
	}
	if res.Config.HTTP.Services["app-01-app-docker"].LoadBalancer.Servers[0].URL != "http://10.0.0.5:80" {
		t.Fatal("plain upstream must use the web entry point")
	}

	// Force TLS without redirect: HTTPS router + plain HTTP router serving the same service.
	rt.TLSMode, rt.Redirect = store.ModeOn, store.ModeOff
	res = gen(t, in)
	if res.Config.HTTP.Routers["app-01-app-docker"].TLS == nil {
		t.Fatal("expected TLS")
	}
	if h := res.Config.HTTP.Routers["app-01-app-docker-http"]; h == nil || len(h.Middlewares) != 0 {
		t.Fatalf("expected plain http router without redirect: %+v", h)
	}
}

func TestUnknownResolverFallsBackToDefault(t *testing.T) {
	in := &Input{
		Settings:  store.DefaultSettings(),
		Resolvers: []string{"lb-le"},
		Servers:   []*store.Server{server()},
		Routes:    []*store.Route{discovered(1, "x@docker", "Host(`x.io`)", &store.AppTLS{CertResolver: "app-le"}, nil)},
	}
	in.Settings.DefaultResolver = "lb-le"
	res := gen(t, in)
	if got := res.Config.HTTP.Routers["app-01-x-docker"].TLS.CertResolver; got != "lb-le" {
		t.Fatalf("resolver = %q", got)
	}
	in.Settings.ResolverMap = map[string]string{"app-le": "mapped"}
	res = gen(t, in)
	if got := res.Config.HTTP.Routers["app-01-x-docker"].TLS.CertResolver; got != "mapped" {
		t.Fatalf("mapped resolver = %q", got)
	}
}

func TestMiddlewareCopyRules(t *testing.T) {
	rt := discovered(1, "x@docker", "Host(`x.io`) && PathPrefix(`/api`)", nil, nil, "auth@docker", "strip@docker", "hdr@docker", "chain1@docker", "gone@docker")
	in := &Input{
		Servers: []*store.Server{server()},
		Routes:  []*store.Route{rt},
		Discovered: []*store.DiscoveredMiddleware{
			{ServerID: 1, Name: "auth@docker", Type: "basicAuth", Config: map[string]any{"users": []any{"u:h"}, "removeHeader": true}},
			{ServerID: 1, Name: "strip@docker", Type: "stripPrefix", Config: map[string]any{"prefixes": []any{"/api"}}},
			{ServerID: 1, Name: "hdr@docker", Type: "headers", Config: map[string]any{"stsSeconds": 1}},
			{ServerID: 1, Name: "chain1@docker", Type: "chain", Config: map[string]any{"middlewares": []any{"hdr", "strip"}}},
		},
		Middlewares: []*store.Middleware{{Name: "sec", Type: "headers", Config: map[string]any{"frameDeny": true}}},
	}
	rt.MwExtra = []string{"sec", "crowdsec@file"}
	res := gen(t, in)
	r := res.Config.HTTP.Routers["app-01-x-docker"]
	want := []string{"app-01-mw-auth-docker", "app-01-mw-hdr-docker", "app-01-mw-chain1-docker", "sec", "crowdsec@file"}
	if !slices.Equal(r.Middlewares, want) {
		t.Fatalf("middlewares = %v, want %v", r.Middlewares, want)
	}
	auth := res.Config.HTTP.Middlewares["app-01-mw-auth-docker"]["basicAuth"].(map[string]any)
	if auth["removeHeader"] != false {
		t.Fatal("removeHeader must be forced to false")
	}
	chain := res.Config.HTTP.Middlewares["app-01-mw-chain1-docker"]["chain"].(map[string]any)
	if got := chain["middlewares"].([]any); len(got) != 1 || got[0] != "app-01-mw-hdr-docker" {
		t.Fatalf("chain members = %v (strip must be dropped)", got)
	}
	statuses := map[string]string{}
	for _, m := range res.Plans[1].Middlewares {
		statuses[m.Name] = m.Status
	}
	if statuses["strip@docker"] != "skipped" || statuses["gone@docker"] != "missing" {
		t.Fatalf("statuses = %v", statuses)
	}

	// Disable one inherited middleware; replace mode drops all inherited ones.
	rt.MwDisabled = []string{"auth@docker"}
	res = gen(t, in)
	if slices.Contains(res.Config.HTTP.Routers["app-01-x-docker"].Middlewares, "app-01-mw-auth-docker") {
		t.Fatal("disabled middleware applied")
	}
	rt.MwMode = store.MwReplace
	res = gen(t, in)
	if got := res.Config.HTTP.Routers["app-01-x-docker"].Middlewares; !slices.Equal(got, []string{"sec", "crowdsec@file"}) {
		t.Fatalf("replace mode = %v", got)
	}
}

func TestCAAndManualRoute(t *testing.T) {
	manual := &store.Route{
		ID: 7, Source: store.SourceManual, Name: "nas", Enabled: true, Rule: "Host(`nas.lan`) || Host(`files.lan`)",
		TLSMode: store.ModeAuto, CertMode: store.CertCA, Redirect: store.ModeOff, Upstreams: []string{"https://10.0.0.9:5001"}, PassHostHeader: false,
	}
	fc := &fakeCerts{}
	in := &Input{Settings: store.DefaultSettings(), Routes: []*store.Route{manual}}
	res := Generate(t.Context(), in, fc)
	if res.Config.TLS == nil || len(res.Config.TLS.Certificates) != 1 || res.Config.TLS.Certificates[0].CertFile != "CERT:files.lan,nas.lan" {
		t.Fatalf("tls = %+v", res.Config.TLS)
	}
	r := res.Config.HTTP.Routers["nas"]
	if r.TLS == nil || r.TLS.CertResolver != "" {
		t.Fatalf("router tls = %+v", r.TLS)
	}
	lb := res.Config.HTTP.Services["nas"].LoadBalancer
	if *lb.PassHostHeader || lb.ServersTransport == "" {
		t.Fatalf("lb = %+v", lb)
	}
}

func TestSkippedRoutes(t *testing.T) {
	sv := server()
	off := discovered(1, "a@docker", "Host(`a`)", nil, nil)
	off.Enabled = false
	missing := discovered(2, "b@docker", "Host(`b`)", nil, nil)
	missing.Missing = true
	res := gen(t, &Input{Servers: []*store.Server{sv}, Routes: []*store.Route{off, missing}})
	if res.Config.HTTP != nil {
		t.Fatalf("expected empty http config, got %v", keys(res.Config.HTTP.Routers))
	}
	if res.Plans[1].Reason == "" || res.Plans[2].Reason == "" {
		t.Fatal("reasons expected")
	}
}

func TestExtractHosts(t *testing.T) {
	got := ExtractHosts("(Host(`B.example.com`) || Host(\"a.example.com\")) && PathPrefix(`/x`) || HostRegexp(`.+`)")
	if !slices.Equal(got, []string{"a.example.com", "b.example.com"}) {
		t.Fatalf("hosts = %v", got)
	}
}

func keys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestRuleConflictsAcrossServers(t *testing.T) {
	a := server()
	b := server()
	b.ID, b.Name, b.Slug = 2, "App 02", "app-02"
	first := discovered(1, "web@docker", "Host(`x.io`)", nil, nil)
	dupe := discovered(2, "web@docker", "Host( \"x.io\" )", nil, nil) // same rule, other formatting
	dupe.ServerID = new(int64(2))
	split := discovered(3, "api@docker", "Host(`x.io`) && PathPrefix(`/api`)", nil, nil)
	split.ServerID = new(int64(2))
	in := &Input{Servers: []*store.Server{a, b}, Routes: []*store.Route{first, dupe, split}}

	res := gen(t, in)
	if !res.Plans[1].Published || res.Plans[2].Published || res.Plans[2].DuplicateOf != 1 {
		t.Fatalf("plans: %+v / %+v", res.Plans[1], res.Plans[2])
	}
	if !res.Plans[3].Published {
		t.Fatal("same host with a different rule must still be published")
	}
	var hostWarn bool
	for _, w := range res.Warnings {
		if w.RouteID == 3 && strings.Contains(w.Message, "host x.io") {
			hostWarn = true
		}
	}
	if !hostWarn {
		t.Fatalf("expected shared-host warning, got %+v", res.Warnings)
	}

	// Disabling the winner lets the duplicate through.
	first.Enabled = false
	res = gen(t, in)
	if !res.Plans[2].Published {
		t.Fatalf("duplicate should be published once the original is disabled: %+v", res.Plans[2])
	}
}
