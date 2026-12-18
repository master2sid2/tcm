package api

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/master2sid2/tcm/internal/auth"
	"github.com/master2sid2/tcm/internal/certs"
	"github.com/master2sid2/tcm/internal/generator"
	"github.com/master2sid2/tcm/internal/staticcfg"
	"github.com/master2sid2/tcm/internal/store"
	"github.com/master2sid2/tcm/internal/traefik"
)

const keyProviderToken = "provider_token"

func (s *Server) providerToken(ctx context.Context) (string, error) {
	if s.cfg.ProviderToken != "" {
		return s.cfg.ProviderToken, nil
	}
	var tok string
	ok, err := s.st.GetKV(ctx, keyProviderToken, &tok)
	if err != nil {
		return "", err
	}
	if ok && tok != "" {
		return tok, nil
	}
	tok = auth.RandomToken(32)
	return tok, s.st.SetKV(ctx, keyProviderToken, tok)
}

// staticInfo returns what was detected in the LB static config (nil when not configured).
func (s *Server) staticInfo() *staticcfg.Info {
	if s.cfg.TraefikStaticConfig == "" {
		return nil
	}
	info := staticcfg.Read(s.cfg.TraefikStaticConfig)
	return &info
}

func effectiveResolvers(set store.Settings, info *staticcfg.Info) []string {
	out := slices.Clone(set.Resolvers)
	if info != nil {
		for _, r := range info.Resolvers {
			if !slices.Contains(out, r) {
				out = append(out, r)
			}
		}
	}
	slices.Sort(out)
	return out
}

// generate builds the LB configuration from the current state.
func (s *Server) generate(ctx context.Context) (*generator.Result, *generator.Input, error) {
	set, err := s.st.GetSettings(ctx)
	if err != nil {
		return nil, nil, err
	}
	info := s.staticInfo()
	in := &generator.Input{Settings: set, Resolvers: effectiveResolvers(set, info)}
	if info != nil {
		for _, ep := range info.EntryPoints {
			in.EntryPoints = append(in.EntryPoints, store.EntryPoint{Name: ep.Name, Address: ep.Address, Port: traefik.PortFromAddress(ep.Address)})
		}
	}
	if in.Servers, err = s.st.ListServers(ctx); err != nil {
		return nil, nil, err
	}
	if in.Routes, err = s.st.ListRoutes(ctx); err != nil {
		return nil, nil, err
	}
	if in.Discovered, err = s.st.ListDiscoveredMiddlewares(ctx, 0); err != nil {
		return nil, nil, err
	}
	if in.Middlewares, err = s.st.ListMiddlewares(ctx); err != nil {
		return nil, nil, err
	}
	return generator.Generate(ctx, in, s.certs), in, nil
}

// handleProvider serves the dynamic configuration to the LB Traefik (providers.http).
func (s *Server) handleProvider(w http.ResponseWriter, r *http.Request) {
	want, err := s.providerToken(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	got := r.Header.Get("X-TCM-Token")
	if got == "" {
		if b, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok {
			got = b
		}
	}
	if got == "" {
		got = r.URL.Query().Get("token")
	}
	if got == "" || !auth.EqualTokens(got, want) {
		writeErr(w, http.StatusUnauthorized, "unauthorized", "invalid provider token")
		return
	}
	res, _, err := s.generate(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	s.lastHit.Store(&ProviderHit{At: time.Now().UTC(), RemoteIP: s.clientIP(r), Agent: r.UserAgent()})
	writeJSON(w, http.StatusOK, res.Config)
}

// redacted returns a copy of the config with private keys hidden.
func redacted(c *generator.Config) *generator.Config {
	if c.TLS == nil {
		return c
	}
	cp := *c
	tls := *c.TLS
	tls.Certificates = nil
	for _, crt := range c.TLS.Certificates {
		tls.Certificates = append(tls.Certificates, generator.Certificate{CertFile: crt.CertFile, KeyFile: "<redacted private key>"})
	}
	cp.TLS = &tls
	return &cp
}

func (s *Server) handleConfigPreview(w http.ResponseWriter, r *http.Request) {
	res, _, err := s.generate(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	cfg := redacted(res.Config)
	if r.URL.Query().Get("format") == "yaml" {
		// Round-trip through JSON so YAML keys match Traefik's camelCase names.
		b, _ := json.Marshal(cfg)
		var generic any
		_ = json.Unmarshal(b, &generic)
		out, err := yaml.Marshal(generic)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "internal", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"text": string(out), "warnings": res.Warnings})
		return
	}
	b, _ := json.MarshalIndent(cfg, "", "  ")
	writeJSON(w, http.StatusOK, map[string]any{"text": string(b), "warnings": res.Warnings})
}

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	res, in, err := s.generate(ctx)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	type serverSummary struct {
		ID         int64      `json:"id"`
		Name       string     `json:"name"`
		Enabled    bool       `json:"enabled"`
		Version    string     `json:"version"`
		LastSyncAt *time.Time `json:"lastSyncAt"`
		LastOKAt   *time.Time `json:"lastOkAt"`
		LastError  string     `json:"lastError"`
		Routes     int        `json:"routes"`
		Published  int        `json:"published"`
	}
	var sum struct {
		Servers     []serverSummary     `json:"servers"`
		Routes      int                 `json:"routes"`
		Published   int                 `json:"published"`
		Disabled    int                 `json:"disabled"`
		Missing     int                 `json:"missing"`
		Manual      int                 `json:"manual"`
		TLS         int                 `json:"tls"`
		Routers     int                 `json:"routers"`
		Middlewares int                 `json:"middlewares"`
		Warnings    []generator.Warning `json:"warnings"`
		Provider    *ProviderHit        `json:"provider"`
		CA          certs.CAInfo        `json:"ca"`
		Certs       int                 `json:"certs"`
	}
	idx := map[int64]int{}
	for _, sv := range in.Servers {
		idx[sv.ID] = len(sum.Servers)
		sum.Servers = append(sum.Servers, serverSummary{ID: sv.ID, Name: sv.Name, Enabled: sv.Enabled, Version: sv.TraefikVersion,
			LastSyncAt: sv.LastSyncAt, LastOKAt: sv.LastOKAt, LastError: sv.LastError})
	}
	for _, rt := range in.Routes {
		sum.Routes++
		plan := res.Plans[rt.ID]
		switch {
		case rt.Missing:
			sum.Missing++
		case !rt.Enabled:
			sum.Disabled++
		}
		if rt.Source == store.SourceManual {
			sum.Manual++
		}
		if plan.Published {
			sum.Published++
			if plan.TLS {
				sum.TLS++
			}
		}
		if rt.ServerID != nil {
			if i, ok := idx[*rt.ServerID]; ok && rt.Source == store.SourceDiscovered {
				sum.Servers[i].Routes++
				if plan.Published {
					sum.Servers[i].Published++
				}
			}
		}
	}
	if c := res.Config; c.HTTP != nil {
		sum.Routers += len(c.HTTP.Routers)
		sum.Middlewares += len(c.HTTP.Middlewares)
	}
	if c := res.Config; c.TCP != nil {
		sum.Routers += len(c.TCP.Routers)
		sum.Middlewares += len(c.TCP.Middlewares)
	}
	if c := res.Config; c.UDP != nil {
		sum.Routers += len(c.UDP.Routers)
	}
	sum.Servers = nonNilSlice(sum.Servers)
	sum.Warnings = res.Warnings
	sum.Provider = s.lastHit.Load()
	sum.CA, _ = s.certs.Info(ctx)
	if list, err := s.certs.List(ctx); err == nil {
		sum.Certs = len(list)
	}
	writeJSON(w, http.StatusOK, sum)
}

// --- settings ------------------------------------------------------------------------------

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	set, err := s.st.GetSettings(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	info := s.staticInfo()
	resp := map[string]any{
		"settings":           set,
		"static":             info,
		"effectiveResolvers": nonNilSlice(effectiveResolvers(set, info)),
		"providerPath":       "/provider/config",
		"baseUrl":            s.cfg.BaseURL,
		"providerTokenFixed": s.cfg.ProviderToken != "",
	}
	// How many published routes use each resolver, so unused or undeclared ones stand out.
	res, _, err := s.generate(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	usage := map[string]int{}
	for _, p := range res.Plans {
		if p.Published && p.CertSource == "resolver" {
			usage[p.CertResolver]++
		}
	}
	resp["resolverUsage"] = usage
	if u := userFrom(r.Context()); u.Role == store.RoleAdmin {
		tok, err := s.providerToken(r.Context())
		if err != nil {
			s.storeErr(w, err)
			return
		}
		resp["providerToken"] = tok
	}
	writeJSON(w, http.StatusOK, resp)
}

var entryPointRe = mwNameRe

// handleSaveSettings stores the settings. Absent fields keep their current value (PATCH-like).
func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	set, err := s.st.GetSettings(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if !decode(w, r, &set) {
		return
	}
	errs := map[string]string{}
	set.HTTPEntryPoint = strings.TrimSpace(set.HTTPEntryPoint)
	set.HTTPSEntryPoint = strings.TrimSpace(set.HTTPSEntryPoint)
	if !entryPointRe.MatchString(set.HTTPEntryPoint) {
		errs["httpEntryPoint"] = "invalid entry point name"
	}
	if !entryPointRe.MatchString(set.HTTPSEntryPoint) {
		errs["httpsEntryPoint"] = "invalid entry point name"
	}
	if !oneOf(set.DefaultCertMode, store.CertResolver, store.CertCA, store.CertNone) {
		errs["defaultCertMode"] = "must be resolver, ca or none"
	}
	if set.DefaultCertMode == store.CertResolver && set.DefaultResolver == "" {
		errs["defaultResolver"] = "required when the default certificate mode is 'resolver'"
	}
	if set.PollInterval != 0 && (set.PollInterval < 2 || set.PollInterval > 86400) {
		errs["pollInterval"] = "0 (use the startup default) or 2-86400 seconds"
	}
	set.MissingAction = cmp.Or(strings.TrimSpace(set.MissingAction), store.MissingKeep)
	if !store.ValidMissingAction(set.MissingAction) {
		errs["missingAction"] = "must be keep, disable or delete"
	}
	if set.RouterPrefix != "" && generator.Sanitize(set.RouterPrefix) != set.RouterPrefix {
		errs["routerPrefix"] = "letters, digits, - and _ only"
	}
	if len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	set.Resolvers = cleanList(set.Resolvers)
	set.GlobalMiddlewares = cleanList(set.GlobalMiddlewares)
	if set.ResolverMap == nil {
		set.ResolverMap = map[string]string{}
	}
	for k, v := range set.ResolverMap {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
			delete(set.ResolverMap, k)
		}
	}
	if err := s.st.SaveSettings(r.Context(), set); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("settings saved", "by", actor(r.Context()))
	writeJSON(w, http.StatusOK, set)
}

func (s *Server) handleRotateProviderToken(w http.ResponseWriter, r *http.Request) {
	if s.cfg.ProviderToken != "" {
		writeErr(w, http.StatusConflict, "token_fixed", "the provider token is set by configuration (TCM_PROVIDER_TOKEN)")
		return
	}
	tok := auth.RandomToken(32)
	if err := s.st.SetKV(r.Context(), keyProviderToken, tok); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Warn("provider token rotated; update providers.http on the LB Traefik", "by", actor(r.Context()))
	writeJSON(w, http.StatusOK, map[string]string{"providerToken": tok})
}

// handleSystem describes the runtime: where state lives and which values come from the environment.
func (s *Server) handleSystem(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version":             s.version,
		"listen":              s.cfg.Listen,
		"dataDir":             s.cfg.DataDir,
		"dbPath":              s.cfg.DBPath,
		"defaultPollInterval": int(s.poller.DefaultInterval().Seconds()),
		"pollTimeout":         int(s.poller.Timeout().Seconds()),
		"staticConfig":        s.cfg.TraefikStaticConfig,
		"providerTokenFixed":  s.cfg.ProviderToken != "",
		"sessionTtlHours":     int(s.cfg.SessionTTL.Hours()),
		"secureCookies":       s.cfg.SecureCookies,
		"appLog":              map[string]string{"output": string(s.cfg.AppLog.Output), "file": s.cfg.AppLog.File, "format": s.cfg.AppLog.Format, "level": s.cfg.AppLog.Level},
		"accessLog":           map[string]string{"output": string(s.cfg.AccessLog.Output), "file": s.cfg.AccessLog.File, "format": s.cfg.AccessLog.Format},
	})
}

// --- CA & certificates -----------------------------------------------------------------------

// routeRef names a route in usage reports.
type routeRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// caUsage tells what relies on the built-in CA.
type caUsage struct {
	// Routes issue (or would issue) certificates from the CA: certificate mode "ca", or "auto"
	// resolved to the CA by the default certificate mode.
	Routes []routeRef `json:"routes"`
	// DefaultCertMode is true when the global default certificate mode is "ca".
	DefaultCertMode bool `json:"defaultCertMode"`
	// byDomains maps a certificate domain key to the routes serving it.
	byDomains map[string][]routeRef
}

func (u *caUsage) inUse() bool { return len(u.Routes) > 0 || u.DefaultCertMode }

// caUsage generates the configuration and collects the routes that use the CA. Routes set to
// certificate mode "ca" count even when disabled: enabling them again needs the CA.
func (s *Server) caUsage(ctx context.Context) (*caUsage, error) {
	res, in, err := s.generate(ctx)
	if err != nil {
		return nil, err
	}
	u := &caUsage{Routes: []routeRef{}, DefaultCertMode: in.Settings.DefaultCertMode == store.CertCA, byDomains: map[string][]routeRef{}}
	for _, rt := range in.Routes {
		ref := routeRef{ID: rt.ID, Name: cmp.Or(rt.Name, rt.SourceName)}
		plan, ok := res.Plans[rt.ID]
		viaPlan := ok && plan.CertSource == "ca"
		if viaPlan || rt.CertMode == store.CertCA {
			u.Routes = append(u.Routes, ref)
		}
		if viaPlan && len(plan.Hosts) > 0 {
			k := certs.DomainKey(plan.Hosts)
			u.byDomains[k] = append(u.byDomains[k], ref)
		}
	}
	return u, nil
}

func (s *Server) handleCAInfo(w http.ResponseWriter, r *http.Request) {
	info, err := s.certs.Info(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	u, err := s.caUsage(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		certs.CAInfo
		Usage *caUsage `json:"usage"`
	}{info, u})
}

// handleCADelete removes the CA and its certificates, refused while anything relies on the CA.
func (s *Server) handleCADelete(w http.ResponseWriter, r *http.Request) {
	u, err := s.caUsage(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if u.inUse() {
		var why []string
		if len(u.Routes) > 0 {
			names := make([]string, 0, len(u.Routes))
			for _, ref := range u.Routes {
				names = append(names, ref.Name)
			}
			why = append(why, fmt.Sprintf("%d route(s) use it: %s", len(names), strings.Join(names, ", ")))
		}
		if u.DefaultCertMode {
			why = append(why, "it is the default certificate mode in the settings")
		}
		writeErr(w, http.StatusConflict, "ca_in_use", "the CA is in use: "+strings.Join(why, "; "))
		return
	}
	if err := s.certs.DeleteCA(r.Context()); err != nil {
		if errors.Is(err, certs.ErrNoCA) {
			writeErr(w, http.StatusNotFound, "no_ca", "no CA configured")
			return
		}
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	s.log.Warn("CA deleted with its certificates", "by", actor(r.Context()))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleCACert(w http.ResponseWriter, r *http.Request) {
	p, err := s.certs.CAPEM(r.Context())
	if err != nil {
		if errors.Is(err, certs.ErrNoCA) {
			writeErr(w, http.StatusNotFound, "no_ca", "no CA configured")
			return
		}
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="tcm-ca.pem"`)
	_, _ = w.Write([]byte(p))
}

func (s *Server) handleCAGenerate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CommonName string `json:"commonName"`
		Years      int    `json:"years"`
	}
	if !decode(w, r, &req) {
		return
	}
	years := min(max(req.Years, 1), 30)
	if err := s.certs.Generate(r.Context(), strings.TrimSpace(req.CommonName), time.Duration(years)*365*24*time.Hour); err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	s.log.Warn("new CA generated; previously issued certificates were dropped", "by", actor(r.Context()))
	s.handleCAInfo(w, r)
}

func (s *Server) handleCAImport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CertPEM string `json:"certPem"`
		KeyPEM  string `json:"keyPem"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := s.certs.Import(r.Context(), req.CertPEM, req.KeyPEM); err != nil {
		validationErr(w, map[string]string{"certPem": err.Error()})
		return
	}
	s.log.Warn("CA imported; previously issued certificates were dropped", "by", actor(r.Context()))
	s.handleCAInfo(w, r)
}

// certItem is an issued certificate with the routes serving it (none: the certificate is unused).
type certItem struct {
	*store.Certificate
	Routes []routeRef `json:"routes"`
}

// certItems lists the issued certificates with their usage.
func (s *Server) certItems(ctx context.Context) ([]certItem, error) {
	u, err := s.caUsage(ctx) // first: generation issues missing certificates
	if err != nil {
		return nil, err
	}
	list, err := s.certs.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]certItem, 0, len(list))
	for _, c := range list {
		out = append(out, certItem{Certificate: c, Routes: nonNilSlice(u.byDomains[c.Domains])})
	}
	return out, nil
}

func (s *Server) handleListCerts(w http.ResponseWriter, r *http.Request) {
	items, err := s.certItems(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// handlePurgeUnusedCerts deletes the certificates no route serves any more.
func (s *Server) handlePurgeUnusedCerts(w http.ResponseWriter, r *http.Request) {
	items, err := s.certItems(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	n := 0
	for _, c := range items {
		if len(c.Routes) > 0 {
			continue
		}
		if err := s.certs.Delete(r.Context(), c.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			s.storeErr(w, err)
			return
		}
		n++
	}
	if n > 0 {
		s.log.Info("unused certificates deleted", "count", n, "by", actor(r.Context()))
	}
	writeJSON(w, http.StatusOK, map[string]int{"deleted": n})
}

func (s *Server) handleDeleteCert(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.certs.Delete(r.Context(), id); err != nil {
		s.storeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
