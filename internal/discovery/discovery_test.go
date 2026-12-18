package discovery

import (
	"testing"
	"time"

	"github.com/master2sid2/tcm/internal/store"
	"github.com/master2sid2/tcm/internal/traefik"
)

func TestConvertFilters(t *testing.T) {
	sv := &store.Server{ID: 3, Providers: []string{"docker"}, Exclude: []string{"secret-*"}}
	snap := &traefik.Snapshot{
		Version:     traefik.Version{Version: "3.2.0"},
		EntryPoints: []traefik.EntryPoint{{Name: "web", Address: ":80"}, {Name: "websecure", Address: ":443/tcp"}},
		Routers: []traefik.Router{
			{Name: "api@internal", Provider: "internal", Service: "api@internal"},
			{Name: "catchall@file", Provider: "file", Service: "noop@internal"},
			{Name: "app@file", Provider: "file", Service: "app"},
			{Name: "secret-x@docker", Provider: "docker", Service: "x"},
			{Name: "whoami@docker", Provider: "docker", Service: "whoami", Rule: "Host(`w`)", EntryPoints: []string{"websecure"},
				Middlewares: []string{"auth", "hdr@file"}, TLS: &traefik.RouterTLS{CertResolver: "le"}},
		},
		Middlewares: []traefik.Middleware{
			{Name: "auth", Provider: "docker", Type: "basicAuth", Config: map[string]any{}},
			{Name: "stripprefix", Provider: "internal", Type: "stripPrefix"},
		},
	}
	res := Convert(sv, snap)
	if len(res.Routes) != 1 {
		t.Fatalf("routes = %d", len(res.Routes))
	}
	r := res.Routes[0]
	if r.SourceName != "whoami@docker" || r.AppService != "whoami@docker" || r.AppTLS.CertResolver != "le" {
		t.Fatalf("route = %+v", r)
	}
	if r.AppMiddlewares[0] != "auth@docker" || r.AppMiddlewares[1] != "hdr@file" {
		t.Fatalf("middlewares = %v", r.AppMiddlewares)
	}
	if res.EntryPoints[1].Port != 443 {
		t.Fatalf("port = %d", res.EntryPoints[1].Port)
	}
	if len(res.Middlewares) != 1 || res.Middlewares[0].Name != "auth@docker" {
		t.Fatalf("middlewares = %+v", res.Middlewares)
	}
}

func TestCheckReasonsAndInterval(t *testing.T) {
	sv := &store.Server{Providers: []string{"docker"}, Exclude: []string{"*-internal"}}
	cases := []struct {
		r      traefik.Router
		reason string
	}{
		{traefik.Router{Name: "dashboard@internal", Provider: "internal"}, ReasonInternal},
		{traefik.Router{Name: "x@file", Provider: "file", Service: "x"}, ReasonProvider},
		{traefik.Router{Name: "db-internal@docker", Provider: "docker", Service: "db"}, ReasonExcluded},
		{traefik.Router{Name: "web@docker", Provider: "docker", Service: "web"}, ""},
		{traefik.Router{Name: "http-catchall@docker", Provider: "docker", Service: "traefik", Rule: "HostRegexp(`{host:.+}`)"}, ReasonCatchAll},
		{traefik.Router{Name: "tcp-all@docker", Provider: "docker", Service: "db", Protocol: "tcp", Rule: "HostSNI(`*`)"}, ""},
	}
	for _, c := range cases {
		if _, reason, _ := Check(sv, &c.r); reason != c.reason {
			t.Errorf("%s: reason %q, want %q", c.r.Name, reason, c.reason)
		}
	}

	p := NewPoller(nil, nil, 30*time.Second, time.Second)
	if got := p.Interval(store.Settings{}, &store.Server{}); got != 30*time.Second {
		t.Fatalf("default interval = %v", got)
	}
	if got := p.Interval(store.Settings{PollInterval: 10}, &store.Server{}); got != 10*time.Second {
		t.Fatalf("global interval = %v", got)
	}
	if got := p.Interval(store.Settings{PollInterval: 10}, &store.Server{PollInterval: 5}); got != 5*time.Second {
		t.Fatalf("server interval = %v", got)
	}
}

func TestEndpointsAndInstanceID(t *testing.T) {
	got := Endpoints(t.Context(), "http://127.0.0.1:8080")
	if len(got) != 1 || got[0] != "127.0.0.1:8080" {
		t.Fatalf("endpoints = %v", got)
	}
	if got := Endpoints(t.Context(), "https://[::1]"); len(got) != 1 || got[0] != "[::1]:443" {
		t.Fatalf("ipv6 endpoints = %v", got)
	}
	v := traefik.Version{Version: "3.8.0", StartDate: "2026-11-24T21:41:42.045114945Z"}
	if v.InstanceID() != "3.8.0@2026-11-24T21:41:42.045114945Z" || (traefik.Version{Version: "2.0"}).InstanceID() != "" {
		t.Fatal("instance id")
	}
}

func TestIsCatchAll(t *testing.T) {
	cases := map[string]bool{
		"HostRegexp(`{host:.+}`)":                          true,
		"HostRegexp(`{any:.*}`)":                           true,
		"HostRegexp(`^.+$`)":                               true,
		"HostRegexp(`.+`) && PathPrefix(`/`)":              true,
		"PathPrefix(`/`)":                                  true,
		"HostRegexp(`{sub:[a-z]+}.example.com`)":           false,
		"HostRegexp(`^.+\\.example\\.com$`)":               false,
		"Host(`a.example.com`) || HostRegexp(`{host:.+}`)": false,
		"Host(`a.example.com`)":                            false,
		"PathPrefix(`/api`)":                               false,
		"HostRegexp(`[`)":                                  false,
	}
	for rule, want := range cases {
		if got := IsCatchAll(rule); got != want {
			t.Errorf("IsCatchAll(%s) = %v, want %v", rule, got, want)
		}
	}
}
