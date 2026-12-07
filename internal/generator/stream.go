package generator

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/master2sid2/tcm/internal/store"
)

// TCP and UDP routes, and TLS passthrough of HTTP routes.
//
// The LB forwards TCP/UDP to the app Traefik on the port of the app entry point the router
// listens on. TLS that the app Traefik terminates (or passes through itself) is passed through
// by the LB, routed by SNI, so the client talks TLS end to end with the app.

// lbEntryPoints returns the LB entry points of a TCP or UDP route: the ones set on the route,
// else the LB entry point matching each app entry point by name, then by port.
func (g *generator) lbEntryPoints(r *store.Route, sv *store.Server) ([]string, error) {
	known := len(g.in.EntryPoints) > 0
	if len(r.LBEntryPoints) > 0 {
		for _, ep := range r.LBEntryPoints {
			if known && !slices.ContainsFunc(g.in.EntryPoints, func(e store.EntryPoint) bool { return e.Name == ep }) {
				g.warn(r.ID, SevWarn, "entry point %q is not declared in the LB static configuration", ep)
			}
		}
		return slices.Clone(r.LBEntryPoints), nil
	}
	if r.Source == store.SourceManual || sv == nil {
		return nil, errors.New("no LB entry point set")
	}
	if len(r.AppEntryPoints) == 0 {
		return nil, errors.New("the app router has no entry points; set the LB entry point on the route")
	}
	var out []string
	for _, name := range r.AppEntryPoints {
		port := appPort(sv, []string{name})
		lb := ""
		switch {
		case !known:
			lb = name
		case slices.ContainsFunc(g.in.EntryPoints, func(e store.EntryPoint) bool { return e.Name == name }):
			lb = name
		default:
			for _, e := range g.in.EntryPoints {
				if port > 0 && e.Port == port && udpAddress(e.Address) == (protocolOf(r) == store.ProtoUDP) {
					lb = e.Name
					break
				}
			}
		}
		if lb == "" {
			return nil, fmt.Errorf("no LB entry point matches app entry point %q (port %d); set the LB entry point on the route", name, port)
		}
		if !slices.Contains(out, lb) {
			out = append(out, lb)
		}
	}
	if !known {
		g.warn(r.ID, SevInfo, "LB entry points are unknown (no static configuration): assuming the LB has entry point %s",
			strings.Join(out, ", "))
	}
	return out, nil
}

// udpAddress reports whether an entry point address listens on UDP (":53/udp").
func udpAddress(addr string) bool { return strings.HasSuffix(strings.ToLower(addr), "/udp") }

// addresses returns the host:port targets of a TCP or UDP route.
func (g *generator) addresses(r *store.Route, sv *store.Server) ([]string, error) {
	if len(r.Upstreams) > 0 {
		out := make([]string, 0, len(r.Upstreams))
		for _, a := range r.Upstreams {
			if err := ValidAddress(a); err != nil {
				return nil, err
			}
			out = append(out, strings.TrimSpace(a))
		}
		return out, nil
	}
	if sv == nil {
		return nil, errors.New("no upstream configured")
	}
	port := appPort(sv, r.AppEntryPoints)
	if port == 0 {
		return nil, fmt.Errorf("the port of app entry point %s is unknown; set the upstream address on the route",
			strings.Join(r.AppEntryPoints, ", "))
	}
	return []string{net.JoinHostPort(UpstreamHost(sv), strconv.Itoa(port))}, nil
}

// ValidAddress checks a TCP/UDP target of the form host:port.
func ValidAddress(a string) error {
	host, port, err := net.SplitHostPort(strings.TrimSpace(a))
	if err != nil || host == "" {
		return fmt.Errorf("invalid address %q: use host:port", a)
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return fmt.Errorf("invalid port in %q", a)
	}
	return nil
}

var catchAllSNI = regexp.MustCompile("^HostSNI\\(`\\*`\\)$")

func (g *generator) emitTCP(r *store.Route, sv *store.Server, plan *RoutePlan) {
	set := g.in.Settings
	norm := NormalizeRule(plan.Rule)
	catchAll := catchAllSNI.MatchString(norm)

	// TLS: passthrough when the app expects TLS, terminated on the LB, or plain.
	mode := cmp.Or(r.TLSMode, store.ModeAuto)
	if mode == store.ModeAuto {
		mode = store.ModeOff
		if r.AppTLS != nil {
			mode = store.ModePassthrough
		}
	}
	switch {
	case catchAll && (slices.Contains(plan.EntryPoints, set.HTTPEntryPoint) || slices.Contains(plan.EntryPoints, set.HTTPSEntryPoint)):
		plan.Reason = fmt.Sprintf("HostSNI(`*`) on the HTTP entry points (%s, %s) would capture all their traffic; use a dedicated LB entry point",
			set.HTTPEntryPoint, set.HTTPSEntryPoint)
	case mode == store.ModeOff && !catchAll:
		plan.Reason = "without TLS a TCP router can only match HostSNI(`*`): there is no SNI to route by"
	}
	if plan.Reason != "" {
		g.warn(r.ID, SevWarn, "TCP route %s is not published: %s", cmp.Or(r.Name, r.SourceName), plan.Reason)
		return
	}

	addrs, err := g.addresses(r, sv)
	if err != nil {
		plan.Reason = err.Error()
		g.warn(r.ID, SevWarn, "TCP route %s: %v", cmp.Or(r.Name, r.SourceName), err)
		return
	}
	base := g.routerName(r, sv)
	router := &TCPRouter{EntryPoints: plan.EntryPoints, Rule: plan.Rule, Priority: r.Priority, Service: base,
		Middlewares: g.routeMiddlewares(r, sv, plan)}
	if r.RuleOverride == "" {
		router.RuleSyntax = r.RuleSyntax
	}
	switch mode {
	case store.ModePassthrough:
		router.TLS = &TCPRouterTLS{Passthrough: true}
		plan.TLS, plan.Passthrough, plan.CertSource = true, true, "app"
	case store.ModeOn:
		t := g.routerTLS(r, plan)
		router.TLS = &TCPRouterTLS{CertResolver: t.CertResolver, Domains: t.Domains}
		plan.TLS = true
	}
	svc := &TCPService{LoadBalancer: &TCPLoadBalancer{}}
	for _, a := range addrs {
		svc.LoadBalancer.Servers = append(svc.LoadBalancer.Servers, AddressServer{Address: a})
	}
	g.cfg.TCP.Routers[base] = router
	g.cfg.TCP.Services[base] = svc
	plan.Upstreams = addrs
	plan.Routers = append(plan.Routers, base)
	plan.Published = true
}

func (g *generator) emitUDP(r *store.Route, sv *store.Server, plan *RoutePlan) {
	addrs, err := g.addresses(r, sv)
	if err != nil {
		plan.Reason = err.Error()
		g.warn(r.ID, SevWarn, "UDP route %s: %v", cmp.Or(r.Name, r.SourceName), err)
		return
	}
	base := g.routerName(r, sv)
	svc := &UDPService{LoadBalancer: &UDPLoadBalancer{}}
	for _, a := range addrs {
		svc.LoadBalancer.Servers = append(svc.LoadBalancer.Servers, AddressServer{Address: a})
	}
	g.cfg.UDP.Routers[base] = &UDPRouter{EntryPoints: plan.EntryPoints, Service: base}
	g.cfg.UDP.Services[base] = svc
	plan.Upstreams = addrs
	plan.Routers = append(plan.Routers, base)
	plan.Published = true
}

// hostOnlyRule matches rules made only of Host() matchers joined by ||.
var hostOnlyRule = regexp.MustCompile(`^(\(*Host\([^)]*\)\)*(\|\|)?)+$`)

// emitPassthrough publishes an HTTP route as a TCP router with TLS passthrough on the HTTPS
// entry point, routed by the SNI of its hosts. The app Traefik terminates TLS and applies the
// rest of the rule and its middlewares. HTTP requests are redirected to HTTPS when enabled.
func (g *generator) emitPassthrough(r *store.Route, sv *store.Server, plan *RoutePlan, base string) {
	set := g.in.Settings
	if len(plan.Hosts) == 0 {
		plan.Reason = "TLS passthrough routes by SNI and needs Host() matchers in the rule"
		g.warn(r.ID, SevWarn, "%s is not published: %s", base, plan.Reason)
		return
	}
	addr, err := g.passthroughAddress(r, sv)
	if err != nil {
		plan.Reason = err.Error()
		g.warn(r.ID, SevWarn, "%s is not published: %v", base, err)
		return
	}
	if !hostOnlyRule.MatchString(NormalizeRule(plan.Rule)) {
		g.warn(r.ID, SevInfo, "TLS passthrough: the LB routes by host name only (%s); the rest of the rule applies on the app Traefik",
			strings.Join(plan.Hosts, ", "))
	}
	sni := make([]string, len(plan.Hosts))
	for i, h := range plan.Hosts {
		sni[i] = "HostSNI(`" + h + "`)"
	}
	name := g.uniqueIn(store.ProtoTCP, base)
	g.cfg.TCP.Routers[name] = &TCPRouter{EntryPoints: []string{set.HTTPSEntryPoint}, Rule: strings.Join(sni, " || "),
		Priority: r.Priority, Service: name, TLS: &TCPRouterTLS{Passthrough: true}}
	g.cfg.TCP.Services[name] = &TCPService{LoadBalancer: &TCPLoadBalancer{Servers: []AddressServer{{Address: addr}}}}
	plan.Routers = append(plan.Routers, name)
	plan.Upstreams = []string{addr}
	plan.TLS, plan.Passthrough, plan.CertSource = true, true, "app"
	plan.Published = true

	// HTTP middlewares cannot run on a TLS stream the LB does not decrypt.
	for _, m := range r.AppMiddlewares {
		plan.Middlewares = append(plan.Middlewares, MiddlewarePlan{Name: m, Origin: "inherited", Status: "skipped",
			Note: "TLS passthrough: the app Traefik applies it"})
	}
	for _, m := range r.MwExtra {
		plan.Middlewares = append(plan.Middlewares, MiddlewarePlan{Name: m, Origin: "extra", Status: "skipped",
			Note: "TLS passthrough: HTTP middlewares cannot run on the LB"})
	}

	plan.Redirect = RedirectEnabled(&set, r)
	if plan.Redirect {
		rn := g.unique(base + "-redirect")
		g.ensureRedirectMw()
		g.cfg.HTTP.Routers[rn] = &Router{EntryPoints: []string{set.HTTPEntryPoint}, Rule: plan.Rule, Priority: r.Priority,
			Service: noopService, Middlewares: []string{g.prefix() + redirectMwName}}
		plan.Routers = append(plan.Routers, rn)
	}
}

// passthroughAddress is the TLS port of the app Traefik (or the upstream override) as host:port.
func (g *generator) passthroughAddress(r *store.Route, sv *store.Server) (string, error) {
	if len(r.Upstreams) > 0 {
		u, err := url.Parse(r.Upstreams[0])
		if err != nil || u.Hostname() == "" {
			return "", fmt.Errorf("invalid upstream URL %q", r.Upstreams[0])
		}
		if u.Scheme != "https" {
			return "", errors.New("TLS passthrough needs an https upstream")
		}
		return net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "443")), nil
	}
	if sv == nil {
		return "", errors.New("no upstream configured")
	}
	if sv.UpstreamMode == store.UpstreamFixed {
		if sv.UpstreamScheme != "https" {
			return "", errors.New("TLS passthrough needs TLS on the app server, but its upstream is fixed to http")
		}
		return net.JoinHostPort(UpstreamHost(sv), strconv.Itoa(cmp.Or(sv.UpstreamPort, 443))), nil
	}
	if r.AppTLS == nil {
		return "", errors.New("TLS passthrough needs TLS on the app router (tls=true in its labels)")
	}
	return net.JoinHostPort(UpstreamHost(sv), strconv.Itoa(cmp.Or(appPort(sv, r.AppEntryPoints), 443))), nil
}
