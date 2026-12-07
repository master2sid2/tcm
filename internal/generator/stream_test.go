package generator

import (
	"slices"
	"strings"
	"testing"

	"github.com/master2sid2/tcm/internal/store"
)

func streamServer() *store.Server {
	sv := server()
	sv.EntryPoints = append(sv.EntryPoints,
		store.EntryPoint{Name: "postgres", Address: ":5432", Port: 5432},
		store.EntryPoint{Name: "dns", Address: ":53/udp", Port: 53},
		store.EntryPoint{Name: "mqtts", Address: ":8883", Port: 8883},
	)
	return sv
}

func tcpRoute(id int64, name, rule string, tls *store.AppTLS, eps ...string) *store.Route {
	r := discovered(id, name, rule, tls, eps)
	r.Protocol = store.ProtoTCP
	return r
}

func TestTCPRoutePassthroughAndPlain(t *testing.T) {
	in := &Input{
		Servers: []*store.Server{streamServer()},
		Routes: []*store.Route{
			tcpRoute(1, "mqtt@docker", "HostSNI(`mqtt.example.com`)", &store.AppTLS{Passthrough: true}, "mqtts"),
			tcpRoute(2, "pg@docker", "HostSNI(`*`)", nil, "postgres"),
		},
	}
	res := gen(t, in)
	if res.Config.HTTP != nil {
		t.Fatalf("no HTTP section expected: %+v", res.Config.HTTP)
	}
	mq := res.Config.TCP.Routers["app-01-mqtt-docker"]
	if mq == nil || mq.TLS == nil || !mq.TLS.Passthrough || !slices.Equal(mq.EntryPoints, []string{"mqtts"}) {
		t.Fatalf("mqtt router: %+v", mq)
	}
	if got := res.Config.TCP.Services["app-01-mqtt-docker"].LoadBalancer.Servers[0].Address; got != "10.0.0.5:8883" {
		t.Fatalf("mqtt address = %s", got)
	}
	pg := res.Config.TCP.Routers["app-01-pg-docker"]
	if pg == nil || pg.TLS != nil || pg.Rule != "HostSNI(`*`)" {
		t.Fatalf("postgres router: %+v", pg)
	}
	if !res.Plans[1].Passthrough || res.Plans[2].Passthrough || !res.Plans[2].Published {
		t.Fatalf("plans: %+v %+v", res.Plans[1], res.Plans[2])
	}
}

func TestTCPEntryPointMapping(t *testing.T) {
	// The LB names the port differently: the app entry point is matched by port.
	in := &Input{
		Servers:     []*store.Server{streamServer()},
		EntryPoints: []store.EntryPoint{{Name: "web", Port: 80}, {Name: "websecure", Port: 443}, {Name: "pg", Address: ":5432", Port: 5432}},
		Routes: []*store.Route{
			tcpRoute(1, "pg@docker", "HostSNI(`*`)", nil, "postgres"),
			tcpRoute(2, "mqtt@docker", "HostSNI(`mqtt.example.com`)", &store.AppTLS{Passthrough: true}, "mqtts"),
		},
	}
	res := gen(t, in)
	if r := res.Config.TCP.Routers["app-01-pg-docker"]; r == nil || !slices.Equal(r.EntryPoints, []string{"pg"}) {
		t.Fatalf("pg router: %+v", r)
	}
	if p := res.Plans[2]; p.Published || !strings.Contains(p.Reason, "no LB entry point matches") {
		t.Fatalf("unmapped route must be held back: %+v", p)
	}

	// An explicit LB entry point wins.
	in.Routes[1].LBEntryPoints = []string{"websecure"}
	res = gen(t, in)
	if r := res.Config.TCP.Routers["app-01-mqtt-docker"]; r == nil || !slices.Equal(r.EntryPoints, []string{"websecure"}) {
		t.Fatalf("explicit entry point: %+v / %+v", r, res.Plans[2])
	}
}

func TestTCPCatchAllOnHTTPEntryPointIsRefused(t *testing.T) {
	r := tcpRoute(1, "raw@docker", "HostSNI(`*`)", nil, "postgres")
	r.LBEntryPoints = []string{"websecure"}
	res := gen(t, &Input{Servers: []*store.Server{streamServer()}, Routes: []*store.Route{r}})
	if p := res.Plans[1]; p.Published || !strings.Contains(p.Reason, "capture all") {
		t.Fatalf("plan: %+v", p)
	}
}

func TestTCPSNIWithoutTLSIsRefused(t *testing.T) {
	r := tcpRoute(1, "x@docker", "HostSNI(`x.example.com`)", nil, "postgres")
	res := gen(t, &Input{Servers: []*store.Server{streamServer()}, Routes: []*store.Route{r}})
	if p := res.Plans[1]; p.Published || !strings.Contains(p.Reason, "no SNI") {
		t.Fatalf("plan: %+v", p)
	}
}

func TestUDPRouteAndConflict(t *testing.T) {
	sv2 := streamServer()
	sv2.ID, sv2.Slug, sv2.APIURL = 2, "app-02", "http://10.0.0.6:8080"
	a := discovered(1, "dns@docker", "", nil, []string{"dns"})
	a.Protocol = store.ProtoUDP
	b := discovered(2, "dns@docker", "", nil, []string{"dns"})
	b.Protocol, b.ServerID = store.ProtoUDP, new(int64(2))
	res := gen(t, &Input{Servers: []*store.Server{streamServer(), sv2}, Routes: []*store.Route{a, b}})
	u := res.Config.UDP.Routers["app-01-dns-docker"]
	if u == nil || !slices.Equal(u.EntryPoints, []string{"dns"}) {
		t.Fatalf("udp router: %+v", res.Config.UDP)
	}
	if got := res.Config.UDP.Services["app-01-dns-docker"].LoadBalancer.Servers[0].Address; got != "10.0.0.5:53" {
		t.Fatalf("udp address = %s", got)
	}
	if p := res.Plans[2]; p.Published || p.DuplicateOf != 1 {
		t.Fatalf("second UDP route on the same entry point must be a duplicate: %+v", p)
	}
}

func TestManualTCPRoute(t *testing.T) {
	r := &store.Route{ID: 1, Source: store.SourceManual, Protocol: store.ProtoTCP, Name: "ssh", Enabled: true,
		Rule: "HostSNI(`*`)", TLSMode: store.ModeAuto, Upstreams: []string{"10.0.0.9:22"}, LBEntryPoints: []string{"ssh"}}
	res := gen(t, &Input{Routes: []*store.Route{r}})
	if s := res.Config.TCP.Services["ssh"]; s == nil || s.LoadBalancer.Servers[0].Address != "10.0.0.9:22" {
		t.Fatalf("service: %+v plan=%+v", s, res.Plans[1])
	}
	r.Upstreams = []string{"http://10.0.0.9:22"}
	res = gen(t, &Input{Routes: []*store.Route{r}})
	if p := res.Plans[1]; p.Published || !strings.Contains(p.Reason, "host:port") {
		t.Fatalf("URL upstream must be refused: %+v", p)
	}
	r.Upstreams, r.LBEntryPoints = []string{"10.0.0.9:22"}, nil
	res = gen(t, &Input{Routes: []*store.Route{r}})
	if p := res.Plans[1]; p.Published || !strings.Contains(p.Reason, "entry point") {
		t.Fatalf("manual route without entry point: %+v", p)
	}
}

func TestHTTPRoutePassthrough(t *testing.T) {
	r := discovered(1, "vault@docker", "Host(`vault.example.com`) && PathPrefix(`/ui`)", &store.AppTLS{CertResolver: "le"}, []string{"websecure"}, "auth@docker")
	r.TLSMode = store.ModePassthrough
	res := gen(t, &Input{Servers: []*store.Server{server()}, Routes: []*store.Route{r}})
	tr := res.Config.TCP.Routers["app-01-vault-docker"]
	if tr == nil || tr.Rule != "HostSNI(`vault.example.com`)" || !tr.TLS.Passthrough || !slices.Equal(tr.EntryPoints, []string{"websecure"}) {
		t.Fatalf("passthrough router: %+v", res.Config.TCP)
	}
	if got := res.Config.TCP.Services["app-01-vault-docker"].LoadBalancer.Servers[0].Address; got != "10.0.0.5:8443" {
		t.Fatalf("address = %s", got)
	}
	redir := res.Config.HTTP.Routers["app-01-vault-docker-redirect"]
	if redir == nil || redir.Service != noopService || !slices.Equal(redir.EntryPoints, []string{"web"}) {
		t.Fatalf("redirect: %+v", res.Config.HTTP)
	}
	if _, ok := res.Config.HTTP.Routers["app-01-vault-docker"]; ok {
		t.Fatalf("no HTTPS router expected for a passthrough route")
	}
	p := res.Plans[1]
	if !p.Passthrough || p.Middlewares[0].Status != "skipped" {
		t.Fatalf("plan: %+v", p)
	}
	if !slices.ContainsFunc(res.Warnings, func(w Warning) bool { return strings.Contains(w.Message, "host name only") }) {
		t.Fatalf("expected a note about the path matcher: %+v", res.Warnings)
	}

	// No TLS on the app: nothing to pass through.
	r.AppTLS = nil
	res = gen(t, &Input{Servers: []*store.Server{server()}, Routes: []*store.Route{r}})
	if p := res.Plans[1]; p.Published {
		t.Fatalf("plain app router cannot be passed through: %+v", p)
	}
}

func TestHTTPAndTCPNamesDoNotCollide(t *testing.T) {
	h := discovered(1, "db@docker", "Host(`db.example.com`)", nil, []string{"web"})
	c := tcpRoute(2, "db@docker", "HostSNI(`*`)", nil, "postgres")
	res := gen(t, &Input{Servers: []*store.Server{streamServer()}, Routes: []*store.Route{h, c}})
	if res.Config.HTTP.Routers["app-01-db-docker"] == nil || res.Config.TCP.Routers["app-01-db-docker"] == nil {
		t.Fatalf("both routers keep their name: http=%v tcp=%v", keys(res.Config.HTTP.Routers), keys(res.Config.TCP.Routers))
	}
}
