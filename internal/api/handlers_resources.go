package api

import (
	"cmp"
	"context"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/master2sid2/tcm/internal/discovery"
	"github.com/master2sid2/tcm/internal/generator"
	"github.com/master2sid2/tcm/internal/store"
)

// --- servers -----------------------------------------------------------------------------

// serverView hides credentials from API responses.
type serverView struct {
	*store.Server
	AuthPasswordSet bool `json:"authPasswordSet"`
	AuthTokenSet    bool `json:"authTokenSet"`
	RouteCount      int  `json:"routeCount"`
	PublishedCount  int  `json:"publishedCount"`
	// EffectiveInterval is the polling interval actually used (seconds).
	EffectiveInterval int        `json:"effectiveInterval"`
	NextSyncAt        *time.Time `json:"nextSyncAt"`
}

// withSchedule fills the polling schedule of a server view.
func (s *Server) withSchedule(v *serverView, set store.Settings) {
	iv := s.poller.Interval(set, v.Server)
	v.EffectiveInterval = int(iv.Seconds())
	if v.Enabled {
		next := time.Now().UTC()
		if v.LastSyncAt != nil && v.LastSyncAt.Add(iv).After(next) {
			next = v.LastSyncAt.Add(iv)
		}
		v.NextSyncAt = &next
	}
}

func viewServer(sv *store.Server) serverView {
	c := *sv
	v := serverView{Server: &c, AuthPasswordSet: sv.AuthPassword != "", AuthTokenSet: sv.AuthToken != ""}
	c.AuthPassword, c.AuthToken = "", ""
	return v
}

func (s *Server) handleListServers(w http.ResponseWriter, r *http.Request) {
	servers, err := s.st.ListServers(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	routes, err := s.st.ListRoutes(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	set, err := s.st.GetSettings(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	out := make([]serverView, 0, len(servers))
	for _, sv := range servers {
		v := viewServer(sv)
		s.withSchedule(&v, set)
		for _, rt := range routes {
			if rt.ServerID != nil && *rt.ServerID == sv.ID && rt.Source == store.SourceDiscovered {
				v.RouteCount++
				if rt.Enabled && !rt.Missing {
					v.PublishedCount++
				}
			}
		}
		out = append(out, v)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetServer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	sv, err := s.st.GetServer(r.Context(), id)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, viewServer(sv))
}

// serverReq is the editable part of a server. Empty password/token keep the stored value
// unless the matching clear flag is set.
type serverReq struct {
	Name           string   `json:"name"`
	APIURL         string   `json:"apiUrl"`
	AuthType       string   `json:"authType"`
	AuthUsername   string   `json:"authUsername"`
	AuthPassword   string   `json:"authPassword"`
	AuthToken      string   `json:"authToken"`
	APISkipVerify  bool     `json:"apiSkipVerify"`
	UpstreamHost   string   `json:"upstreamHost"`
	UpstreamMode   string   `json:"upstreamMode"`
	UpstreamScheme string   `json:"upstreamScheme"`
	UpstreamPort   int      `json:"upstreamPort"`
	UpstreamVerify bool     `json:"upstreamVerify"`
	AutoPublish    bool     `json:"autoPublish"`
	Providers      []string `json:"providers"`
	Exclude        []string `json:"exclude"`
	Enabled        bool     `json:"enabled"`
	PollInterval   int      `json:"pollInterval"`
	Notes          string   `json:"notes"`
}

func (req *serverReq) apply(sv *store.Server) map[string]string {
	errs := map[string]string{}
	sv.Name = strings.TrimSpace(req.Name)
	sv.Slug = strings.ToLower(generator.Sanitize(sv.Name))
	if sv.Name == "" || sv.Slug == "" {
		errs["name"] = "required (letters or digits)"
	}
	sv.APIURL = strings.TrimRight(strings.TrimSpace(req.APIURL), "/")
	if u, err := url.Parse(sv.APIURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		errs["apiUrl"] = "must be an http(s) URL, e.g. http://10.0.0.5:8080"
	}
	sv.AuthType = cmp.Or(req.AuthType, store.AuthNone)
	switch sv.AuthType {
	case store.AuthNone:
		sv.AuthUsername, sv.AuthPassword, sv.AuthToken = "", "", ""
	case store.AuthBasic:
		sv.AuthUsername = req.AuthUsername
		if req.AuthPassword != "" {
			sv.AuthPassword = req.AuthPassword
		}
		sv.AuthToken = ""
		if sv.AuthUsername == "" {
			errs["authUsername"] = "required for basic auth"
		}
	case store.AuthBearer:
		if req.AuthToken != "" {
			sv.AuthToken = req.AuthToken
		}
		sv.AuthUsername, sv.AuthPassword = "", ""
		if sv.AuthToken == "" {
			errs["authToken"] = "required for bearer auth"
		}
	default:
		errs["authType"] = "unknown auth type"
	}
	sv.APISkipVerify = req.APISkipVerify
	sv.UpstreamHost = strings.TrimSpace(req.UpstreamHost)
	sv.UpstreamMode = cmp.Or(req.UpstreamMode, store.UpstreamAuto)
	if sv.UpstreamMode != store.UpstreamAuto && sv.UpstreamMode != store.UpstreamFixed {
		errs["upstreamMode"] = "must be auto or fixed"
	}
	sv.UpstreamScheme = cmp.Or(req.UpstreamScheme, "http")
	if sv.UpstreamScheme != "http" && sv.UpstreamScheme != "https" {
		errs["upstreamScheme"] = "must be http or https"
	}
	sv.UpstreamPort = req.UpstreamPort
	if sv.UpstreamPort == 0 {
		sv.UpstreamPort = map[string]int{"http": 80, "https": 443}[sv.UpstreamScheme]
	}
	if sv.UpstreamPort < 1 || sv.UpstreamPort > 65535 {
		errs["upstreamPort"] = "must be 1-65535"
	}
	sv.UpstreamVerify = req.UpstreamVerify
	sv.AutoPublish = req.AutoPublish
	sv.Providers = cleanList(req.Providers)
	sv.Exclude = cleanList(req.Exclude)
	sv.Enabled = req.Enabled
	sv.PollInterval = req.PollInterval
	if sv.PollInterval != 0 && (sv.PollInterval < 2 || sv.PollInterval > 86400) {
		errs["pollInterval"] = "0 (global default) or 2-86400 seconds"
	}
	sv.Notes = req.Notes
	return errs
}

func cleanList(in []string) []string {
	out := []string{}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func (s *Server) handleCreateServer(w http.ResponseWriter, r *http.Request) {
	var req serverReq
	if !decode(w, r, &req) {
		return
	}
	sv := &store.Server{}
	if errs := req.apply(sv); len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	if s.rejectDuplicate(w, r, sv) {
		return
	}
	if err := s.st.CreateServer(r.Context(), sv); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("server created", "server", sv.Name, "api", sv.APIURL, "by", userFrom(r.Context()).Username)
	if sv.Enabled {
		s.syncAsync(sv)
	}
	writeJSON(w, http.StatusCreated, viewServer(sv))
}

func (s *Server) handleUpdateServer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req serverReq
	if !decode(w, r, &req) {
		return
	}
	sv, err := s.st.GetServer(r.Context(), id)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if errs := req.apply(sv); len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	if s.rejectDuplicate(w, r, sv) {
		return
	}
	if err := s.st.UpdateServer(r.Context(), sv); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("server updated", "server", sv.Name, "by", userFrom(r.Context()).Username)
	if sv.Enabled {
		s.syncAsync(sv)
	}
	writeJSON(w, http.StatusOK, viewServer(sv))
}

// rejectDuplicate refuses to store a server that is the same Traefik as an existing one.
// The API is queried with a short timeout; when it is unreachable only the resolved address is compared.
func (s *Server) rejectDuplicate(w http.ResponseWriter, r *http.Request, sv *store.Server) bool {
	if !sv.Enabled {
		return false // a disabled duplicate is harmless and must stay editable (e.g. to switch it off)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	snap, _ := discovery.Fetch(ctx, sv, min(s.cfg.PollTimeout, 3*time.Second))
	dup, err := discovery.FindDuplicate(ctx, s.st, sv, snap)
	if err != nil || dup == nil {
		return false
	}
	writeJSON(w, http.StatusConflict, apiError{
		Error:   "this Traefik instance is already added as server \"" + dup.ServerName + "\"",
		Code:    "duplicate_server",
		Details: map[string]string{"name": dup.ServerName, "reason": dup.Reason},
	})
	return true
}

func (s *Server) syncAsync(sv *store.Server) {
	go func() {
		if _, err := s.poller.Sync(context.Background(), sv); err != nil {
			s.log.Warn("sync failed", "server", sv.Name, "err", err)
		}
	}()
}

func (s *Server) handleDeleteServer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteServer(r.Context(), id); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("server deleted", "id", id, "by", userFrom(r.Context()).Username)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSyncServer(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	sv, err := s.st.GetServer(r.Context(), id)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	stats, err := s.poller.Sync(r.Context(), sv)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "sync_failed", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleSyncAll(w http.ResponseWriter, r *http.Request) {
	s.poller.Kick()
	w.WriteHeader(http.StatusAccepted)
}

// handleTestServer checks connectivity without saving and previews what would be imported.
func (s *Server) handleTestServer(w http.ResponseWriter, r *http.Request) {
	var req struct {
		serverReq
		ID int64 `json:"id"`
	}
	if !decode(w, r, &req) {
		return
	}
	sv := &store.Server{}
	if req.ID > 0 {
		if existing, err := s.st.GetServer(r.Context(), req.ID); err == nil {
			sv = existing
		}
	}
	errs := req.apply(sv)
	delete(errs, "name") // the name is irrelevant for a connectivity test
	if len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	start := time.Now()
	snap, err := discovery.Fetch(r.Context(), sv, s.cfg.PollTimeout)
	took := time.Since(start).Milliseconds()
	if err != nil {
		dup, _ := discovery.FindDuplicate(r.Context(), s.st, sv, nil)
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error(), "apiUrl": sv.APIURL, "durationMs": took, "duplicate": dup})
		return
	}
	dup, err := discovery.FindDuplicate(r.Context(), s.st, sv, snap)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	published, err := s.publishedClaims(r.Context(), sv.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	res := discovery.Convert(sv, snap)
	type item struct {
		Name     string `json:"name"`
		Provider string `json:"provider"`
		Rule     string `json:"rule"`
		TLS      bool   `json:"tls"`
		Included bool   `json:"included"`
		Reason   string `json:"reason,omitempty"`
		Detail   string `json:"detail,omitempty"`
		// Conflict is "rule" (an identical rule is already published elsewhere: this router
		// will not be published) or "host" (same host, different rule: warning only).
		Conflict     string `json:"conflict,omitempty"`
		ConflictWith string `json:"conflictWith,omitempty"`
	}
	items := []item{}
	for _, rt := range snap.Routers {
		ok, reason, detail := discovery.Check(sv, &rt)
		it := item{Name: rt.Name, Provider: rt.Provider, Rule: rt.Rule, TLS: rt.TLS != nil, Included: ok, Reason: reason, Detail: detail}
		if ok {
			if c, hit := published.rules[generator.NormalizeRule(rt.Rule)]; hit {
				it.Conflict, it.ConflictWith = "rule", c
			} else {
				for _, h := range generator.ExtractHosts(rt.Rule) {
					if c, hit := published.hosts[h]; hit {
						it.Conflict, it.ConflictWith = "host", h+" — "+c
						break
					}
				}
			}
		}
		items = append(items, it)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok": true, "apiUrl": sv.APIURL, "durationMs": took, "version": snap.Version.Version, "entryPoints": res.EntryPoints,
		"routers": items, "included": len(res.Routes), "middlewares": len(res.Middlewares), "duplicate": dup,
	})
}

// claims maps normalized rules and hosts of currently published routes to a readable owner.
type claims struct {
	rules map[string]string
	hosts map[string]string
}

// publishedClaims collects what is published now, ignoring routes of excludeServer.
func (s *Server) publishedClaims(ctx context.Context, excludeServer int64) (claims, error) {
	c := claims{rules: map[string]string{}, hosts: map[string]string{}}
	res, in, err := s.generate(ctx)
	if err != nil {
		return c, err
	}
	names := map[int64]string{}
	for _, sv := range in.Servers {
		names[sv.ID] = sv.Name
	}
	for _, rt := range in.Routes {
		plan := res.Plans[rt.ID]
		if !plan.Published || (rt.ServerID != nil && *rt.ServerID == excludeServer && rt.Source == store.SourceDiscovered) {
			continue
		}
		label := "manual route " + rt.Name
		if rt.Source == store.SourceDiscovered && rt.ServerID != nil {
			label = names[*rt.ServerID] + " / " + rt.SourceName
		}
		c.rules[generator.NormalizeRule(plan.Rule)] = label
		for _, h := range plan.Hosts {
			c.hosts[h] = label
		}
	}
	return c, nil
}

// --- routes ------------------------------------------------------------------------------

func (s *Server) handleListRoutes(w http.ResponseWriter, r *http.Request) {
	res, in, err := s.generate(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"routes":   nonNilSlice(in.Routes),
		"plans":    res.Plans,
		"warnings": res.Warnings,
	})
}

func (s *Server) handleGetRoute(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rt, err := s.st.GetRoute(r.Context(), id)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	res, _, err := s.generate(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	var warns []generator.Warning
	for _, wr := range res.Warnings {
		if wr.RouteID == id {
			warns = append(warns, wr)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"route": rt, "plan": res.Plans[id], "warnings": nonNilSlice(warns)})
}

type routeReq struct {
	ServerID       *int64   `json:"serverId"`
	Name           string   `json:"name"`
	Enabled        bool     `json:"enabled"`
	Rule           string   `json:"rule"`
	RuleOverride   string   `json:"ruleOverride"`
	Priority       int      `json:"priority"`
	TLSMode        string   `json:"tlsMode"`
	CertMode       string   `json:"certMode"`
	CertResolver   string   `json:"certResolver"`
	Redirect       string   `json:"redirect"`
	MwMode         string   `json:"mwMode"`
	MwDisabled     []string `json:"mwDisabled"`
	MwExtra        []string `json:"mwExtra"`
	Upstreams      []string `json:"upstreams"`
	PassHostHeader *bool    `json:"passHostHeader"`
	Notes          string   `json:"notes"`
}

var routeNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`)

func oneOf(v string, allowed ...string) bool { return slices.Contains(allowed, v) }

func (req *routeReq) apply(rt *store.Route) map[string]string {
	errs := map[string]string{}
	manual := rt.Source == store.SourceManual
	rt.Enabled = req.Enabled
	rt.TLSMode = cmp.Or(req.TLSMode, store.ModeAuto)
	rt.CertMode = cmp.Or(req.CertMode, store.CertAuto)
	rt.CertResolver = strings.TrimSpace(req.CertResolver)
	rt.Redirect = cmp.Or(req.Redirect, store.ModeAuto)
	rt.MwMode = cmp.Or(req.MwMode, store.MwInherit)
	rt.MwDisabled = cleanList(req.MwDisabled)
	rt.MwExtra = cleanList(req.MwExtra)
	rt.Upstreams = cleanList(req.Upstreams)
	rt.RuleOverride = strings.TrimSpace(req.RuleOverride)
	rt.Notes = req.Notes
	if req.PassHostHeader != nil {
		rt.PassHostHeader = *req.PassHostHeader
	} else if rt.ID == 0 {
		rt.PassHostHeader = true
	}

	if !oneOf(rt.TLSMode, store.ModeAuto, store.ModeOn, store.ModeOff) {
		errs["tlsMode"] = "must be auto, on or off"
	}
	if !oneOf(rt.Redirect, store.ModeAuto, store.ModeOn, store.ModeOff) {
		errs["redirect"] = "must be auto, on or off"
	}
	if !oneOf(rt.CertMode, store.CertAuto, store.CertResolver, store.CertCA, store.CertNone) {
		errs["certMode"] = "unknown certificate mode"
	}
	if rt.CertMode == store.CertResolver && rt.CertResolver == "" {
		errs["certResolver"] = "select a resolver"
	}
	if !oneOf(rt.MwMode, store.MwInherit, store.MwReplace) {
		errs["mwMode"] = "must be inherit or replace"
	}
	for _, u := range rt.Upstreams {
		pu, err := url.Parse(u)
		if err != nil || !oneOf(pu.Scheme, "http", "https", "h2c") || pu.Host == "" {
			errs["upstreams"] = "invalid URL: " + u
			break
		}
	}

	if manual {
		rt.ServerID = req.ServerID
		rt.Name = strings.TrimSpace(req.Name)
		rt.Rule = strings.TrimSpace(req.Rule)
		rt.Priority = req.Priority
		rt.RuleOverride = ""
		rt.MwMode = store.MwReplace
		if !routeNameRe.MatchString(rt.Name) {
			errs["name"] = "1-63 characters: letters, digits, - and _"
		}
		if rt.Rule == "" {
			errs["rule"] = "required"
		}
		if len(rt.Upstreams) == 0 {
			errs["upstreams"] = "at least one upstream URL is required"
		}
	}
	return errs
}

func (s *Server) handleCreateRoute(w http.ResponseWriter, r *http.Request) {
	var req routeReq
	if !decode(w, r, &req) {
		return
	}
	rt := &store.Route{Source: store.SourceManual}
	if errs := req.apply(rt); len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	if rt.ServerID != nil {
		if _, err := s.st.GetServer(r.Context(), *rt.ServerID); err != nil {
			validationErr(w, map[string]string{"serverId": "unknown server"})
			return
		}
	}
	if err := s.st.CreateManualRoute(r.Context(), rt); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("manual route created", "name", rt.Name, "rule", rt.Rule, "by", userFrom(r.Context()).Username)
	created, err := s.st.GetRoute(r.Context(), rt.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateRoute(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req routeReq
	if !decode(w, r, &req) {
		return
	}
	rt, err := s.st.GetRoute(r.Context(), id)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if errs := req.apply(rt); len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	if err := s.st.UpdateRoute(r.Context(), rt); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("route updated", "id", rt.ID, "source", rt.SourceName+rt.Name, "enabled", rt.Enabled, "by", userFrom(r.Context()).Username)
	writeJSON(w, http.StatusOK, rt)
}

func (s *Server) handleBulkRoutes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		IDs     []int64 `json:"ids"`
		Enabled bool    `json:"enabled"`
	}
	if !decode(w, r, &req) {
		return
	}
	if err := s.st.SetRoutesEnabled(r.Context(), req.IDs, req.Enabled); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("routes toggled", "count", len(req.IDs), "enabled", req.Enabled, "by", userFrom(r.Context()).Username)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePurgeMissing(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.DeleteMissingRoutes(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("missing routes purged", "count", n, "by", userFrom(r.Context()).Username)
	writeJSON(w, http.StatusOK, map[string]int64{"deleted": n})
}

func (s *Server) handleDeleteRoute(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	rt, err := s.st.GetRoute(r.Context(), id)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if rt.Source == store.SourceDiscovered && !rt.Missing {
		writeErr(w, http.StatusConflict, "route_active", "discovered routes can only be deleted once they are missing; disable it instead")
		return
	}
	if err := s.st.DeleteRoute(r.Context(), id); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("route deleted", "id", id, "by", userFrom(r.Context()).Username)
	w.WriteHeader(http.StatusNoContent)
}

// --- middlewares ---------------------------------------------------------------------------

func (s *Server) handleListMiddlewares(w http.ResponseWriter, r *http.Request) {
	custom, err := s.st.ListMiddlewares(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	disc, err := s.st.ListDiscoveredMiddlewares(r.Context(), 0)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"custom": nonNilSlice(custom), "discovered": nonNilSlice(disc)})
}

var mwNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`)

type mwReq struct {
	Name        string         `json:"name"`
	Type        string         `json:"type"`
	Config      map[string]any `json:"config"`
	Description string         `json:"description"`
}

func (req *mwReq) apply(m *store.Middleware) map[string]string {
	errs := map[string]string{}
	m.Name = strings.TrimSpace(req.Name)
	m.Type = strings.TrimSpace(req.Type)
	m.Config = req.Config
	m.Description = req.Description
	if !mwNameRe.MatchString(m.Name) {
		errs["name"] = "1-63 characters: letters, digits, - and _"
	}
	if m.Type == "" {
		errs["type"] = "required"
	}
	if m.Config == nil {
		m.Config = map[string]any{}
	}
	return errs
}

func (s *Server) handleCreateMiddleware(w http.ResponseWriter, r *http.Request) {
	var req mwReq
	if !decode(w, r, &req) {
		return
	}
	m := &store.Middleware{}
	if errs := req.apply(m); len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	if err := s.st.CreateMiddleware(r.Context(), m); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("middleware created", "name", m.Name, "type", m.Type, "by", userFrom(r.Context()).Username)
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) handleUpdateMiddleware(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	var req mwReq
	if !decode(w, r, &req) {
		return
	}
	m, err := s.st.GetMiddleware(r.Context(), id)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if errs := req.apply(m); len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	if err := s.st.UpdateMiddleware(r.Context(), m); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("middleware updated", "name", m.Name, "by", userFrom(r.Context()).Username)
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleDeleteMiddleware(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r)
	if !ok {
		return
	}
	if err := s.st.DeleteMiddleware(r.Context(), id); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("middleware deleted", "id", id, "by", userFrom(r.Context()).Username)
	w.WriteHeader(http.StatusNoContent)
}
