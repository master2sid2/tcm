package generator

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/master2sid2/tcm/internal/certs"
	"github.com/master2sid2/tcm/internal/store"
)

// CertSource issues certificates from the built-in CA.
type CertSource interface {
	CertFor(ctx context.Context, hosts []string) (certPEM, keyPEM string, err error)
}

// ErrNoCA is returned (possibly wrapped) by CertSource when no CA is configured.
var ErrNoCA = certs.ErrNoCA

// Input is everything needed to build the LB configuration.
type Input struct {
	Settings    store.Settings
	Resolvers   []string // effective resolver names known on the LB (settings + detected)
	Servers     []*store.Server
	Routes      []*store.Route
	Discovered  []*store.DiscoveredMiddleware
	Middlewares []*store.Middleware
	// EntryPoints of the LB Traefik (from its static config). Empty when unknown: TCP and UDP
	// routes then assume the LB has entry points named like the app ones.
	EntryPoints []store.EntryPoint
}

const (
	redirectMwName  = "tcm-redirect-https"
	skipVerifyTrans = "tcm-skipverify"
	// noopService is Traefik's built-in service for routers that only redirect.
	noopService = "noop@internal"
)

// pathMutating middlewares change the request path. Copying them to the LB would break the
// routing on the app Traefik (its rule matches the original path), and the app applies them anyway.
var pathMutating = map[string]bool{
	"stripPrefix": true, "stripPrefixRegex": true, "addPrefix": true, "replacePath": true, "replacePathRegex": true,
}

// generator holds the per-run state.
type generator struct {
	ctx      context.Context
	in       *Input
	certs    CertSource
	servers  map[int64]*store.Server
	disc     map[int64]map[string]*store.DiscoveredMiddleware
	custom   map[string]*store.Middleware
	cfg      *Config
	res      *Result
	names    map[string]bool // used router names, keyed "protocol/name"
	copied   map[string]string
	certKeys map[string]bool
}

// Generate builds the configuration. It never fails as a whole: problems are reported as warnings
// and the affected routes are left out.
func Generate(ctx context.Context, in *Input, certs CertSource) *Result {
	g := &generator{
		ctx:   ctx,
		in:    in,
		certs: certs,
		cfg: &Config{
			HTTP: &HTTP{
				Routers: map[string]*Router{}, Services: map[string]*Service{},
				Middlewares: map[string]map[string]any{}, ServersTransports: map[string]*ServersTransport{},
			},
			TCP: &TCP{Routers: map[string]*TCPRouter{}, Services: map[string]*TCPService{}, Middlewares: map[string]map[string]any{}},
			UDP: &UDP{Routers: map[string]*UDPRouter{}, Services: map[string]*UDPService{}},
		},
		res:      &Result{Plans: map[int64]RoutePlan{}, Warnings: []Warning{}},
		servers:  map[int64]*store.Server{},
		disc:     map[int64]map[string]*store.DiscoveredMiddleware{},
		custom:   map[string]*store.Middleware{},
		names:    map[string]bool{},
		copied:   map[string]string{},
		certKeys: map[string]bool{},
	}
	for _, s := range in.Servers {
		g.servers[s.ID] = s
	}
	for _, m := range in.Discovered {
		if g.disc[m.ServerID] == nil {
			g.disc[m.ServerID] = map[string]*store.DiscoveredMiddleware{}
		}
		g.disc[m.ServerID][mwKey(m.Protocol, m.Name)] = m
	}
	for _, m := range in.Middlewares {
		g.custom[m.Name] = m
	}
	g.run()
	g.res.Config = g.cfg
	return g.res
}

func (g *generator) prefix() string { return g.in.Settings.RouterPrefix }

// mwKey identifies a discovered middleware: HTTP and TCP middlewares are separate namespaces.
func mwKey(protocol, name string) string { return cmp.Or(protocol, store.ProtoHTTP) + "/" + name }

func protocolOf(r *store.Route) string { return cmp.Or(r.Protocol, store.ProtoHTTP) }

func (g *generator) warn(routeID int64, sev, format string, args ...any) {
	g.res.Warnings = append(g.res.Warnings, Warning{RouteID: routeID, Severity: sev, Message: fmt.Sprintf(format, args...)})
}

// claim records which route publishes a rule or host, for conflict detection.
type claim struct {
	id     int64
	source string // "s<id>" for a server, "m<id>" for a manual route
	label  string
}

func (g *generator) claimOf(r *store.Route, sv *store.Server) claim {
	if r.Source == store.SourceManual || sv == nil {
		return claim{id: r.ID, source: "m" + strconv.FormatInt(r.ID, 10), label: "manual route " + r.Name}
	}
	return claim{id: r.ID, source: "s" + strconv.FormatInt(sv.ID, 10), label: sv.Name + " / " + r.SourceName}
}

// NormalizeRule makes rules comparable: whitespace is dropped and quotes unified.
func NormalizeRule(rule string) string {
	rule = strings.ReplaceAll(rule, `"`, "`")
	return strings.Join(strings.Fields(rule), "")
}

func (g *generator) run() {
	routes := slices.Clone(g.in.Routes)
	// Stable order: older routes win name collisions and rule conflicts.
	slices.SortStableFunc(routes, func(a, b *store.Route) int { return int(a.ID - b.ID) })
	ruleOwner := map[string]claim{}
	hostOwners := map[string][]claim{}

	for _, r := range routes {
		proto := protocolOf(r)
		plan := RoutePlan{Protocol: proto, Rule: r.EffectiveRule(), Routers: []string{}, Upstreams: []string{}, Middlewares: []MiddlewarePlan{}}
		if proto == store.ProtoUDP {
			plan.Rule = ""
		}
		plan.Hosts = ExtractHosts(plan.Rule)
		var sv *store.Server
		if r.ServerID != nil {
			sv = g.servers[*r.ServerID]
		}
		switch {
		case !r.Enabled:
			plan.Reason = "disabled"
		case r.Missing:
			plan.Reason = "missing on app server"
		case r.Source == store.SourceDiscovered && sv == nil:
			plan.Reason = "server not found"
		case r.Source == store.SourceDiscovered && !sv.Enabled:
			plan.Reason = "server disabled"
		case proto != store.ProtoUDP && strings.TrimSpace(plan.Rule) == "":
			plan.Reason = "empty rule"
		}
		if plan.Reason == "" && proto != store.ProtoHTTP {
			eps, err := g.lbEntryPoints(r, sv)
			if err != nil {
				plan.Reason = err.Error()
			}
			plan.EntryPoints = eps
		}
		if plan.Reason != "" {
			g.res.Plans[r.ID] = plan
			continue
		}

		// The same rule coming from another server (or a manual route) would make two LB
		// routers fight for the same requests: the older route wins, this one is held back.
		// TCP rules only compete on the same entry points; UDP has no rules at all.
		me := g.claimOf(r, sv)
		norm := NormalizeRule(plan.Rule)
		what := "the same rule " + plan.Rule
		switch proto {
		case store.ProtoTCP:
			norm = "tcp|" + strings.Join(plan.EntryPoints, ",") + "|" + norm
			what += " on entry point " + strings.Join(plan.EntryPoints, ", ")
		case store.ProtoUDP:
			norm = "udp|" + strings.Join(plan.EntryPoints, ",")
			what = "UDP on entry point " + strings.Join(plan.EntryPoints, ", ")
		}
		if owner, ok := ruleOwner[norm]; ok && owner.source != me.source {
			plan.Reason = fmt.Sprintf("duplicate: route #%d (%s) already publishes %s", owner.id, owner.label, what)
			plan.DuplicateOf = owner.id
			g.warn(r.ID, SevWarn, "%s is not published: route #%d (%s) already publishes %s; disable one of them",
				me.label, owner.id, owner.label, what)
			g.res.Plans[r.ID] = plan
			continue
		}

		switch proto {
		case store.ProtoTCP:
			g.emitTCP(r, sv, &plan)
		case store.ProtoUDP:
			g.emitUDP(r, sv, &plan)
		default:
			g.emitRoute(r, sv, &plan)
		}
		g.res.Plans[r.ID] = plan
		if !plan.Published {
			continue
		}
		if _, ok := ruleOwner[norm]; !ok {
			ruleOwner[norm] = me
		}
		// Same host with a different rule may be a deliberate split by path: warn only.
		for _, h := range plan.Hosts {
			for _, o := range hostOwners[h] {
				if o.source != me.source {
					g.warn(r.ID, SevWarn, "host %s is also published by route #%d (%s) with a different rule; make sure the rules do not overlap",
						h, o.id, o.label)
				}
			}
			hostOwners[h] = append(hostOwners[h], me)
		}
	}

	if len(g.cfg.HTTP.Routers) == 0 {
		g.cfg.HTTP = nil
	}
	if len(g.cfg.TCP.Routers) == 0 {
		g.cfg.TCP = nil
	}
	if len(g.cfg.UDP.Routers) == 0 {
		g.cfg.UDP = nil
	}
}

func (g *generator) emitRoute(r *store.Route, sv *store.Server, plan *RoutePlan) {
	set := g.in.Settings
	base := g.routerName(r, sv)
	if r.TLSMode == store.ModePassthrough {
		g.emitPassthrough(r, sv, plan, base)
		return
	}

	// Upstreams.
	ups, skipVerify, err := g.upstreams(r, sv)
	if err != nil {
		plan.Reason = err.Error()
		g.warn(r.ID, SevWarn, "%s: %v", base, err)
		return
	}
	plan.Upstreams = ups

	// Middlewares.
	mws := g.routeMiddlewares(r, sv, plan)

	// TLS.
	plan.TLS = TLSEnabled(&set, r)
	var rtls *RouterTLS
	if plan.TLS {
		rtls = g.routerTLS(r, plan)
	}

	svc := &Service{LoadBalancer: &LoadBalancer{PassHostHeader: new(r.PassHostHeader)}}
	for _, u := range ups {
		svc.LoadBalancer.Servers = append(svc.LoadBalancer.Servers, LBServer{URL: u})
	}
	if skipVerify {
		svc.LoadBalancer.ServersTransport = g.prefix() + skipVerifyTrans
		g.cfg.HTTP.ServersTransports[g.prefix()+skipVerifyTrans] = &ServersTransport{InsecureSkipVerify: true}
	}
	g.cfg.HTTP.Services[base] = svc
	plan.Published = true

	ruleSyntax := r.RuleSyntax
	if r.RuleOverride != "" {
		ruleSyntax = ""
	}
	mk := func(eps []string, middlewares []string, t *RouterTLS) *Router {
		return &Router{EntryPoints: eps, Rule: plan.Rule, RuleSyntax: ruleSyntax, Priority: r.Priority, Service: base,
			Middlewares: slices.Clone(middlewares), TLS: t}
	}

	if !plan.TLS {
		g.cfg.HTTP.Routers[base] = mk([]string{set.HTTPEntryPoint}, mws, nil)
		plan.Routers = append(plan.Routers, base)
		return
	}
	g.cfg.HTTP.Routers[base] = mk([]string{set.HTTPSEntryPoint}, mws, rtls)
	plan.Routers = append(plan.Routers, base)

	plan.Redirect = RedirectEnabled(&set, r)
	if plan.Redirect {
		name := g.unique(base + "-redirect")
		g.ensureRedirectMw()
		g.cfg.HTTP.Routers[name] = mk([]string{set.HTTPEntryPoint}, []string{g.prefix() + redirectMwName}, nil)
		plan.Routers = append(plan.Routers, name)
	} else {
		name := g.unique(base + "-http")
		g.cfg.HTTP.Routers[name] = mk([]string{set.HTTPEntryPoint}, mws, nil)
		plan.Routers = append(plan.Routers, name)
	}
}

func (g *generator) ensureRedirectMw() {
	name := g.prefix() + redirectMwName
	if _, ok := g.cfg.HTTP.Middlewares[name]; ok {
		return
	}
	g.cfg.HTTP.Middlewares[name] = map[string]any{
		"redirectScheme": map[string]any{"scheme": "https", "permanent": g.in.Settings.RedirectPermanent},
	}
}

// --- naming ------------------------------------------------------------------------

var nameSanitizer = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// Sanitize makes s safe to use as a Traefik object name.
func Sanitize(s string) string {
	s = nameSanitizer.ReplaceAllString(s, "-")
	return strings.Trim(s, "-")
}

// routerName returns a unique LB router (and service) name in the route's protocol namespace.
func (g *generator) routerName(r *store.Route, sv *store.Server) string {
	var n string
	if r.Source == store.SourceManual {
		n = g.prefix() + Sanitize(cmp.Or(r.Name, "route-"+strconv.FormatInt(r.ID, 10)))
	} else {
		short, provider, _ := strings.Cut(r.SourceName, "@")
		n = g.prefix() + Sanitize(sv.Slug) + "-" + Sanitize(short)
		if provider != "" {
			n += "-" + Sanitize(provider)
		}
	}
	return g.uniqueIn(protocolOf(r), n)
}

// unique reserves an HTTP router name.
func (g *generator) unique(n string) string { return g.uniqueIn(store.ProtoHTTP, n) }

// uniqueIn reserves a name in a protocol namespace, adding -2, -3... on collisions.
func (g *generator) uniqueIn(protocol, n string) string {
	for i := 1; ; i++ {
		c := n
		if i > 1 {
			c = n + "-" + strconv.Itoa(i)
		}
		if !g.names[protocol+"/"+c] {
			g.names[protocol+"/"+c] = true
			return c
		}
	}
}

// --- upstreams ----------------------------------------------------------------------

func (g *generator) upstreams(r *store.Route, sv *store.Server) ([]string, bool, error) {
	if len(r.Upstreams) > 0 {
		var out []string
		https := false
		for _, u := range r.Upstreams {
			u = strings.TrimSpace(u)
			if u == "" {
				continue
			}
			pu, err := url.Parse(u)
			if err != nil || (pu.Scheme != "http" && pu.Scheme != "https" && pu.Scheme != "h2c") || pu.Host == "" {
				return nil, false, fmt.Errorf("invalid upstream URL %q", u)
			}
			https = https || pu.Scheme == "https"
			out = append(out, u)
		}
		if len(out) > 0 {
			verify := sv != nil && sv.UpstreamVerify && r.Source == store.SourceDiscovered
			return out, https && !verify, nil
		}
	}
	if sv == nil {
		return nil, false, errors.New("no upstream configured")
	}
	u := ServerUpstream(sv, r)
	return []string{u}, strings.HasPrefix(u, "https://") && !sv.UpstreamVerify, nil
}

// UpstreamHost is the host the LB forwards to for a server: the configured upstream host, else
// the host of its API URL.
func UpstreamHost(sv *store.Server) string {
	if sv.UpstreamHost != "" {
		return sv.UpstreamHost
	}
	if u, err := url.Parse(sv.APIURL); err == nil {
		return u.Hostname()
	}
	return ""
}

// appPort is the port of the first app entry point of eps that the server reported (0 if none).
func appPort(sv *store.Server, eps []string) int {
	for _, name := range eps {
		for _, ep := range sv.EntryPoints {
			if ep.Name == name && ep.Port > 0 {
				return ep.Port
			}
		}
	}
	return 0
}

// ServerUpstream computes the URL of the app Traefik for a discovered route.
func ServerUpstream(sv *store.Server, r *store.Route) string {
	host := UpstreamHost(sv)
	if sv.UpstreamMode == store.UpstreamFixed {
		scheme := cmp.Or(sv.UpstreamScheme, "http")
		port := sv.UpstreamPort
		if port == 0 {
			port = defaultPort(scheme)
		}
		return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port))
	}
	scheme := "http"
	if r.AppTLS != nil {
		scheme = "https"
	}
	port := appPort(sv, r.AppEntryPoints)
	if port == 0 {
		port = defaultPort(scheme)
	}
	return scheme + "://" + net.JoinHostPort(host, strconv.Itoa(port))
}

func defaultPort(scheme string) int {
	if scheme == "https" {
		return 443
	}
	return 80
}

// --- TLS -----------------------------------------------------------------------------

// TLSEnabled decides whether the LB router terminates TLS.
func TLSEnabled(set *store.Settings, r *store.Route) bool {
	switch r.TLSMode {
	case store.ModeOn:
		return true
	case store.ModeOff:
		return false
	}
	if r.Source == store.SourceManual {
		return true
	}
	return r.AppTLS != nil || set.PlainRoutesTLS
}

// RedirectEnabled decides whether HTTP requests are redirected to HTTPS.
func RedirectEnabled(set *store.Settings, r *store.Route) bool {
	switch r.Redirect {
	case store.ModeOn:
		return true
	case store.ModeOff:
		return false
	}
	return set.RedirectDefault
}

func (g *generator) routerTLS(r *store.Route, plan *RoutePlan) *RouterTLS {
	set := g.in.Settings
	t := &RouterTLS{}
	mode := cmp.Or(r.CertMode, store.CertAuto)
	resolver := ""

	switch mode {
	case store.CertResolver:
		resolver = r.CertResolver
		if resolver == "" {
			g.warn(r.ID, SevWarn, "route %q: certificate mode is 'resolver' but no resolver is selected", plan.Rule)
		}
	case store.CertCA:
		g.attachCA(r, plan)
		return t
	case store.CertNone:
	default: // auto
		if r.AppTLS != nil && r.AppTLS.CertResolver != "" {
			app := r.AppTLS.CertResolver
			switch {
			case set.ResolverMap[app] != "":
				resolver = set.ResolverMap[app]
			case slices.Contains(g.in.Resolvers, app):
				resolver = app
			case set.DefaultResolver != "":
				resolver = set.DefaultResolver
				g.warn(r.ID, SevInfo, "app resolver %q is unknown on the LB, using default %q", app, resolver)
			default:
				g.warn(r.ID, SevWarn, "app resolver %q is unknown on the LB and no default resolver is set; the default certificate will be used", app)
			}
		} else {
			switch set.DefaultCertMode {
			case store.CertResolver:
				resolver = set.DefaultResolver
			case store.CertCA:
				g.attachCA(r, plan)
				return t
			}
		}
	}

	if resolver != "" {
		if len(g.in.Resolvers) > 0 && !slices.Contains(g.in.Resolvers, resolver) {
			g.warn(r.ID, SevWarn, "resolver %q is not declared in the LB static configuration", resolver)
		}
		t.CertResolver = resolver
		plan.CertSource, plan.CertResolver = "resolver", resolver
		if r.AppTLS != nil && r.RuleOverride == "" {
			for _, d := range r.AppTLS.Domains {
				t.Domains = append(t.Domains, Domain{Main: d.Main, SANs: slices.Clone(d.SANs)})
			}
		}
		return t
	}
	plan.CertSource = "default"
	return t
}

func (g *generator) attachCA(r *store.Route, plan *RoutePlan) {
	plan.CertSource = "ca"
	if len(plan.Hosts) == 0 {
		g.warn(r.ID, SevWarn, "route rule %q has no Host() matcher, cannot issue a CA certificate", plan.Rule)
		return
	}
	if g.certs == nil {
		return
	}
	certPEM, keyPEM, err := g.certs.CertFor(g.ctx, plan.Hosts)
	if err != nil {
		if errors.Is(err, ErrNoCA) {
			g.warn(r.ID, SevWarn, "built-in CA is not configured; generate or import one on the Certificates page")
		} else {
			g.warn(r.ID, SevWarn, "issue certificate for %s: %v", strings.Join(plan.Hosts, ", "), err)
		}
		return
	}
	key := strings.Join(plan.Hosts, ",")
	if g.certKeys[key] {
		return
	}
	g.certKeys[key] = true
	if g.cfg.TLS == nil {
		g.cfg.TLS = &TLS{}
	}
	g.cfg.TLS.Certificates = append(g.cfg.TLS.Certificates, Certificate{CertFile: certPEM, KeyFile: keyPEM})
}

var (
	hostMatcher = regexp.MustCompile(`\bHost(?:SNI)?\s*\(([^)]*)\)`)
	quoted      = regexp.MustCompile("`([^`]*)`|\"([^\"]*)\"")
)

// ExtractHosts returns the literal host names used in Host() and HostSNI() matchers of a rule
// (the HostSNI catch-all "*" excluded).
func ExtractHosts(rule string) []string {
	var out []string
	for _, m := range hostMatcher.FindAllStringSubmatch(rule, -1) {
		for _, q := range quoted.FindAllStringSubmatch(m[1], -1) {
			h := strings.ToLower(strings.TrimSpace(q[1] + q[2]))
			if h != "" && h != "*" && !slices.Contains(out, h) {
				out = append(out, h)
			}
		}
	}
	slices.Sort(out)
	return out
}

// --- middlewares -----------------------------------------------------------------------

// routeMiddlewares resolves the middlewares of an HTTP or TCP route. Global middlewares are
// HTTP middlewares and do not apply to TCP routes.
func (g *generator) routeMiddlewares(r *store.Route, sv *store.Server, plan *RoutePlan) []string {
	set := g.in.Settings
	proto := protocolOf(r)
	var out []string
	add := func(name string) {
		if name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}

	for _, m := range set.GlobalMiddlewares {
		if proto != store.ProtoHTTP {
			break
		}
		mp := MiddlewarePlan{Name: m, Origin: "global"}
		mp.LBName, mp.Status, mp.Note = g.resolveRef(m, proto)
		if mp.Status == "applied" {
			add(mp.LBName)
		} else {
			g.warn(r.ID, SevWarn, "global middleware %q: %s", m, mp.Note)
		}
		plan.Middlewares = append(plan.Middlewares, mp)
	}

	inherit := r.Source == store.SourceDiscovered && cmp.Or(r.MwMode, store.MwInherit) == store.MwInherit
	for _, m := range r.AppMiddlewares {
		mp := MiddlewarePlan{Name: m, Origin: "inherited"}
		switch {
		case !inherit:
			mp.Status, mp.Note = "disabled", "route replaces inherited middlewares"
		case !set.CopyMiddlewares:
			mp.Status, mp.Note = "disabled", "copying middlewares is disabled globally"
		case slices.Contains(r.MwDisabled, m):
			mp.Status, mp.Note = "disabled", "disabled for this route"
		default:
			mp.LBName, mp.Status, mp.Note = g.copyMiddleware(sv, proto, m, 0)
			if mp.Status == "applied" {
				add(mp.LBName)
			}
		}
		plan.Middlewares = append(plan.Middlewares, mp)
	}

	for _, m := range r.MwExtra {
		mp := MiddlewarePlan{Name: m, Origin: "extra"}
		mp.LBName, mp.Status, mp.Note = g.resolveRef(m, proto)
		if mp.Status == "applied" {
			add(mp.LBName)
		} else {
			g.warn(r.ID, SevWarn, "middleware %q: %s", m, mp.Note)
		}
		plan.Middlewares = append(plan.Middlewares, mp)
	}
	return out
}

// resolveRef resolves a user reference: "name@provider" is passed through as an LB-side
// middleware from another provider; a bare name must be a TCM-managed (HTTP) middleware.
func (g *generator) resolveRef(ref, proto string) (lbName, status, note string) {
	if strings.Contains(ref, "@") {
		return ref, "applied", "external LB middleware"
	}
	if proto != store.ProtoHTTP {
		return "", "skipped", "TCM middlewares are HTTP middlewares; reference a TCP middleware as name@provider"
	}
	m, ok := g.custom[ref]
	if !ok {
		return "", "missing", "unknown middleware"
	}
	name := g.prefix() + Sanitize(m.Name)
	if _, done := g.cfg.HTTP.Middlewares[name]; !done {
		g.cfg.HTTP.Middlewares[name] = map[string]any{m.Type: deepCopy(m.Config)}
	}
	return name, "applied", ""
}

// copyMiddleware copies an app middleware definition (HTTP or TCP) to the LB under a namespaced name.
func (g *generator) copyMiddleware(sv *store.Server, proto, qualified string, depth int) (lbName, status, note string) {
	if sv == nil {
		return "", "missing", "server not found"
	}
	if depth > 8 {
		return "", "skipped", "chain is nested too deeply"
	}
	key := strconv.FormatInt(sv.ID, 10) + "/" + mwKey(proto, qualified)
	if n, ok := g.copied[key]; ok {
		return n, "applied", ""
	}
	d := g.disc[sv.ID][mwKey(proto, qualified)]
	if d == nil {
		if strings.HasSuffix(qualified, "@internal") {
			return "", "skipped", "Traefik internal middleware"
		}
		return "", "missing", "definition not found on the app server"
	}
	if pathMutating[d.Type] {
		return "", "skipped", "modifies the request path; it stays on the app Traefik only"
	}
	if d.Type == "errors" {
		return "", "skipped", "references an app-side service"
	}

	cfg := deepCopy(d.Config)
	note = ""
	switch d.Type {
	case "chain":
		_, provider, _ := strings.Cut(qualified, "@")
		var members []any
		if list, ok := cfg["middlewares"].([]any); ok {
			for _, it := range list {
				ref, _ := it.(string)
				if !strings.Contains(ref, "@") && provider != "" {
					ref += "@" + provider
				}
				n, st, _ := g.copyMiddleware(sv, proto, ref, depth+1)
				if st == "applied" {
					members = append(members, n)
				}
			}
		}
		if len(members) == 0 {
			return "", "skipped", "chain has no copyable members"
		}
		cfg["middlewares"] = members
	case "basicAuth", "digestAuth":
		// The app Traefik checks the credentials again, so they must be forwarded.
		if rm, _ := cfg["removeHeader"].(bool); rm {
			cfg["removeHeader"] = false
			note = "removeHeader forced to false so the app Traefik can authenticate too"
		}
		if f, _ := cfg["usersFile"].(string); f != "" {
			note = "usersFile refers to a path on the app server; it must exist on the LB as well"
		}
	case "forwardAuth":
		note = "auth address must be reachable from the LB"
	case "plugin":
		note = "the plugin must be installed on the LB Traefik"
	}

	short, provider, _ := strings.Cut(qualified, "@")
	name := g.prefix() + Sanitize(sv.Slug) + "-mw-" + Sanitize(short)
	if provider != "" {
		name += "-" + Sanitize(provider)
	}
	g.copied[key] = name
	if proto == store.ProtoTCP {
		g.cfg.TCP.Middlewares[name] = map[string]any{d.Type: cfg}
	} else {
		g.cfg.HTTP.Middlewares[name] = map[string]any{d.Type: cfg}
	}
	return name, "applied", note
}

func deepCopy(m map[string]any) map[string]any {
	b, err := json.Marshal(m)
	if err != nil {
		return map[string]any{}
	}
	out := map[string]any{}
	_ = json.Unmarshal(b, &out)
	return out
}
