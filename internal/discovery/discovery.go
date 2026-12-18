// Package discovery polls app Traefik instances and stores what they expose.
package discovery

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/master2sid2/tcm/internal/store"
	"github.com/master2sid2/tcm/internal/traefik"
)

// Poller syncs every enabled server on its own schedule.
//
// A scheduler ticks every second and starts a sync for each server whose interval has elapsed
// since its last attempt. The interval is the server's own value, else the global setting, else
// the -poll-interval flag. A server is never polled twice concurrently.
type Poller struct {
	st          *store.Store
	log         *slog.Logger
	defInterval time.Duration
	timeout     time.Duration

	mu          sync.Mutex
	locks       map[int64]*sync.Mutex
	running     map[int64]bool
	lastAttempt map[int64]time.Time
	kick        chan struct{}
}

// NewPoller creates a poller. defInterval is used when neither the server nor the settings set one.
func NewPoller(st *store.Store, log *slog.Logger, defInterval, timeout time.Duration) *Poller {
	return &Poller{
		st: st, log: log, defInterval: defInterval, timeout: timeout,
		locks: map[int64]*sync.Mutex{}, running: map[int64]bool{}, lastAttempt: map[int64]time.Time{},
		kick: make(chan struct{}, 1),
	}
}

// DefaultInterval is the fallback interval from the command line / environment.
func (p *Poller) DefaultInterval() time.Duration { return p.defInterval }

// Timeout is the per-request timeout used against the Traefik API.
func (p *Poller) Timeout() time.Duration { return p.timeout }

// Interval returns the effective polling interval of a server.
func (p *Poller) Interval(set store.Settings, sv *store.Server) time.Duration {
	switch {
	case sv.PollInterval > 0:
		return time.Duration(sv.PollInterval) * time.Second
	case set.PollInterval > 0:
		return time.Duration(set.PollInterval) * time.Second
	}
	return p.defInterval
}

// Run schedules syncs until ctx is cancelled.
func (p *Poller) Run(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.schedule(ctx, false)
		case <-p.kick:
			p.schedule(ctx, true)
		}
	}
}

// Kick requests an immediate sync of all servers.
func (p *Poller) Kick() {
	select {
	case p.kick <- struct{}{}:
	default:
	}
}

func (p *Poller) schedule(ctx context.Context, force bool) {
	servers, err := p.st.ListServers(ctx)
	if err != nil {
		p.log.Error("list servers", "err", err)
		return
	}
	set, err := p.st.GetSettings(ctx)
	if err != nil {
		p.log.Error("load settings", "err", err)
		return
	}
	now := time.Now()
	for _, sv := range servers {
		if !sv.Enabled {
			continue
		}
		p.mu.Lock()
		last, ok := p.lastAttempt[sv.ID]
		if !ok && sv.LastSyncAt != nil {
			last = *sv.LastSyncAt
		}
		due := force || now.Sub(last) >= p.Interval(set, sv)
		if !due || p.running[sv.ID] {
			p.mu.Unlock()
			continue
		}
		p.running[sv.ID] = true
		p.mu.Unlock()
		go func() {
			defer func() {
				p.mu.Lock()
				delete(p.running, sv.ID)
				p.mu.Unlock()
			}()
			if _, err := p.Sync(ctx, sv); err != nil {
				p.log.Warn("sync failed", "server", sv.Name, "err", err)
			}
		}()
	}
}

func (p *Poller) lock(id int64) *sync.Mutex {
	p.mu.Lock()
	defer p.mu.Unlock()
	l, ok := p.locks[id]
	if !ok {
		l = &sync.Mutex{}
		p.locks[id] = l
	}
	return l
}

// Sync polls one server and stores the result. On failure the last known state is kept,
// so a temporarily unreachable host does not drop its routes from the LB.
func (p *Poller) Sync(ctx context.Context, sv *store.Server) (store.SyncStats, error) {
	l := p.lock(sv.ID)
	l.Lock()
	defer l.Unlock()
	start := time.Now()
	p.mu.Lock()
	p.lastAttempt[sv.ID] = start
	p.mu.Unlock()

	snap, err := Fetch(ctx, sv, p.timeout)
	if err != nil {
		_ = p.st.SetServerError(ctx, sv.ID, err.Error(), int(time.Since(start).Milliseconds()))
		return store.SyncStats{}, err
	}
	// The same Traefik added twice (e.g. by IP and by DNS name) would duplicate every route:
	// only the server added first is synchronised.
	if other, err := p.st.ServerByInstance(ctx, snap.Version.InstanceID(), sv.ID); err == nil && other.ID < sv.ID {
		err := fmt.Errorf("duplicate: this is the same Traefik instance as server %q; remove one of them", other.Name)
		_ = p.st.SetServerError(ctx, sv.ID, err.Error(), int(time.Since(start).Milliseconds()))
		return store.SyncStats{}, err
	}
	res := Convert(sv, snap)
	res.DurationMs = int(time.Since(start).Milliseconds())
	set, err := p.st.GetSettings(ctx)
	if err != nil {
		return store.SyncStats{}, err
	}
	res.MissingAction = set.EffectiveMissingAction(sv)
	stats, err := p.st.ApplySync(ctx, sv, res)
	if err != nil {
		_ = p.st.SetServerError(ctx, sv.ID, "store: "+err.Error(), res.DurationMs)
		return stats, err
	}
	if stats.Added+stats.Updated+stats.Missing+stats.Deleted > 0 {
		p.log.Info("server synced", "server", sv.Name, "routers", len(res.Routes), "added", stats.Added,
			"updated", stats.Updated, "missing", stats.Missing, "deleted", stats.Deleted, "duration_ms", res.DurationMs)
	} else {
		p.log.Debug("server synced", "server", sv.Name, "routers", len(res.Routes), "duration_ms", res.DurationMs)
	}
	return stats, nil
}

// Fetch reads a snapshot from the server's Traefik API.
func Fetch(ctx context.Context, sv *store.Server, timeout time.Duration) (*traefik.Snapshot, error) {
	c, err := traefik.NewClient(sv.APIURL, traefik.Auth{
		Type: sv.AuthType, Username: sv.AuthUsername, Password: sv.AuthPassword, Token: sv.AuthToken,
	}, sv.APISkipVerify, timeout)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout*4)
	defer cancel()
	return c.Fetch(ctx)
}

// Convert filters the snapshot according to the server rules and maps it to store types.
func Convert(sv *store.Server, snap *traefik.Snapshot) *store.SyncResult {
	res := &store.SyncResult{Version: snap.Version.Version, InstanceID: snap.Version.InstanceID()}
	for _, ep := range snap.EntryPoints {
		res.EntryPoints = append(res.EntryPoints, store.EntryPoint{Name: ep.Name, Address: ep.Address, Port: traefik.PortFromAddress(ep.Address)})
	}
	for _, r := range snap.Routers {
		if !Included(sv, &r) {
			continue
		}
		route := &store.Route{
			Protocol:       cmp.Or(r.Protocol, store.ProtoHTTP),
			SourceName:     r.Name,
			AppStatus:      r.Status,
			Rule:           r.Rule,
			RuleSyntax:     r.RuleSyntax,
			Priority:       r.Priority,
			AppEntryPoints: slices.Clone(r.EntryPoints),
			AppService:     qualify(r.Service, r.Provider),
		}
		if len(r.Using) > 0 {
			route.AppEntryPoints = slices.Clone(r.Using)
		}
		for _, m := range r.Middlewares {
			route.AppMiddlewares = append(route.AppMiddlewares, qualify(m, r.Provider))
		}
		if r.TLS != nil {
			t := &store.AppTLS{Passthrough: r.TLS.Passthrough, CertResolver: r.TLS.CertResolver, Options: r.TLS.Options}
			for _, d := range r.TLS.Domains {
				t.Domains = append(t.Domains, store.TLSDomain{Main: d.Main, SANs: d.SANs})
			}
			route.AppTLS = t
		}
		res.Routes = append(res.Routes, route)
	}
	for _, m := range snap.Middlewares {
		if m.Provider == "internal" || m.Type == "" {
			continue
		}
		res.Middlewares = append(res.Middlewares, &store.DiscoveredMiddleware{
			ServerID: sv.ID, Protocol: cmp.Or(m.Protocol, store.ProtoHTTP), Name: qualify(m.Name, m.Provider), Type: m.Type, Config: m.Config,
		})
	}
	return res
}

// Duplicate explains why a server is considered the same Traefik as an existing one.
type Duplicate struct {
	ServerID   int64  `json:"serverId"`
	ServerName string `json:"serverName"`
	// Reason is "instance" (same process: version and start time match) or
	// "endpoint" (the API URL resolves to the same address and port).
	Reason string `json:"reason"`
}

// FindDuplicate checks sv against the other servers. snap is optional: without it only the
// resolved API endpoint is compared.
func FindDuplicate(ctx context.Context, st *store.Store, sv *store.Server, snap *traefik.Snapshot) (*Duplicate, error) {
	if snap != nil {
		other, err := st.ServerByInstance(ctx, snap.Version.InstanceID(), sv.ID)
		if err == nil {
			return &Duplicate{ServerID: other.ID, ServerName: other.Name, Reason: "instance"}, nil
		}
		if !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
	}
	mine := Endpoints(ctx, sv.APIURL)
	if len(mine) == 0 {
		return nil, nil
	}
	servers, err := st.ListServers(ctx)
	if err != nil {
		return nil, err
	}
	for _, o := range servers {
		if o.ID == sv.ID {
			continue
		}
		for _, e := range Endpoints(ctx, o.APIURL) {
			if slices.Contains(mine, e) {
				return &Duplicate{ServerID: o.ID, ServerName: o.Name, Reason: "endpoint"}, nil
			}
		}
	}
	return nil, nil
}

// Endpoints resolves an API URL to "ip:port" pairs (best effort, short timeout).
func Endpoints(ctx context.Context, apiURL string) []string {
	u, err := url.Parse(apiURL)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	host := u.Hostname()
	ips := []string{host}
	if net.ParseIP(host) == nil {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if ips, err = net.DefaultResolver.LookupHost(ctx, host); err != nil {
			return nil
		}
	}
	out := make([]string, 0, len(ips))
	for _, ip := range ips {
		if p := net.ParseIP(ip); p != nil {
			out = append(out, net.JoinHostPort(p.String(), port))
		}
	}
	return out
}

// Reasons why a router is not imported.
const (
	ReasonInternal = "internal" // Traefik internal router or service (api, dashboard, noop redirects)
	ReasonProvider = "provider" // provider not in the server's allow-list
	ReasonExcluded = "excluded" // name matches an exclusion pattern
	ReasonCatchAll = "catchall" // HTTP router matching any host (e.g. an app-wide HTTP -> HTTPS redirect)
)

// Included reports whether an app router should be imported for this server.
func Included(sv *store.Server, r *traefik.Router) bool {
	ok, _, _ := Check(sv, r)
	return ok
}

// Check is Included with the reason (and the matching detail, e.g. the pattern) when skipped.
func Check(sv *store.Server, r *traefik.Router) (ok bool, reason, detail string) {
	if r.Provider == "internal" || strings.HasSuffix(r.Service, "@internal") || strings.HasSuffix(r.Name, "@internal") {
		return false, ReasonInternal, r.Service
	}
	if len(sv.Providers) > 0 && !slices.Contains(sv.Providers, r.Provider) {
		return false, ReasonProvider, r.Provider
	}
	if cmp.Or(r.Protocol, store.ProtoHTTP) == store.ProtoHTTP && IsCatchAll(r.Rule) {
		return false, ReasonCatchAll, r.Rule
	}
	short, _, _ := strings.Cut(r.Name, "@")
	for _, pat := range sv.Exclude {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if m, _ := path.Match(pat, r.Name); m {
			return false, ReasonExcluded, pat
		}
		if m, _ := path.Match(pat, short); m {
			return false, ReasonExcluded, pat
		}
	}
	return true, "", ""
}

// qualify appends "@provider" to a name that has no provider suffix.
func qualify(name, provider string) string {
	if name == "" || strings.Contains(name, "@") || provider == "" {
		return name
	}
	return name + "@" + provider
}

var (
	literalHost   = regexp.MustCompile(`\bHost\s*\(`)
	hostRegexp    = regexp.MustCompile(`\bHostRegexp\s*\(\s*(?:` + "`([^`]*)`" + `|"([^"]*)")`)
	v2Placeholder = regexp.MustCompile(`^\{[A-Za-z0-9_-]+:(.*)\}$`)
	rootPrefix    = regexp.MustCompile("^PathPrefix\\(\\s*(?:`/`|\"/\")\\s*\\)$")
	// catchAllProbe holds unrelated host names: a host regexp matching all of them matches any host.
	catchAllProbe = []string{"example.com", "a.b.c.example.org", "localhost", "x-1.test"}
)

// IsCatchAll reports whether an HTTP rule matches requests for any host: a rule without a
// literal Host() whose HostRegexp() matchers accept any name (e.g. HostRegexp(`{host:.+}`)),
// or a bare PathPrefix(`/`). On the LB such a router would capture traffic of every other route,
// so it is not imported; app-wide redirects like this are the LB's own job.
func IsCatchAll(rule string) bool {
	rule = strings.TrimSpace(rule)
	if rootPrefix.MatchString(rule) {
		return true
	}
	if literalHost.MatchString(rule) {
		return false
	}
	ms := hostRegexp.FindAllStringSubmatch(rule, -1)
	if len(ms) == 0 {
		return false
	}
	for _, m := range ms {
		if !matchesAnyHost(cmp.Or(m[1], m[2])) {
			return false
		}
	}
	return true
}

func matchesAnyHost(expr string) bool {
	if m := v2Placeholder.FindStringSubmatch(expr); m != nil {
		expr = m[1] // Traefik v2 syntax: {name:regexp}
	}
	re, err := regexp.Compile("^(?:" + strings.TrimSuffix(strings.TrimPrefix(expr, "^"), "$") + ")$")
	if err != nil {
		return false
	}
	for _, h := range catchAllProbe {
		if !re.MatchString(h) {
			return false
		}
	}
	return true
}
