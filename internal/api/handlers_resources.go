package api

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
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
	sv, _, err := s.serverByRef(r)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	set, err := s.st.GetSettings(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	v := viewServer(sv)
	s.withSchedule(&v, set)
	writeJSON(w, http.StatusOK, v)
}

// serverByRef loads the server named by the {ref} path value: an ID or a server name.
// name is set when ref is not a number.
func (s *Server) serverByRef(r *http.Request) (sv *store.Server, name string, err error) {
	id, name := pathRef(r)
	if id > 0 {
		sv, err = s.st.GetServer(r.Context(), id)
		return sv, "", err
	}
	sv, err = s.st.GetServerByName(r.Context(), name)
	return sv, name, err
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
	MissingAction  string   `json:"missingAction"`
	Notes          string   `json:"notes"`
}

// defaultServerReq holds the values of fields omitted when a server is created.
func defaultServerReq() serverReq {
	return serverReq{
		AuthType: store.AuthNone, UpstreamMode: store.UpstreamAuto, UpstreamScheme: "http", AutoPublish: true,
		Providers: []string{"docker"}, Exclude: []string{}, Enabled: true,
	}
}

// serverReqOf returns the editable state of a stored server. Secrets stay empty, which keeps them.
func serverReqOf(sv *store.Server) serverReq {
	return serverReq{
		Name: sv.Name, APIURL: sv.APIURL, AuthType: sv.AuthType, AuthUsername: sv.AuthUsername, APISkipVerify: sv.APISkipVerify,
		UpstreamHost: sv.UpstreamHost, UpstreamMode: sv.UpstreamMode, UpstreamScheme: sv.UpstreamScheme, UpstreamPort: sv.UpstreamPort,
		UpstreamVerify: sv.UpstreamVerify, AutoPublish: sv.AutoPublish, Providers: sv.Providers, Exclude: sv.Exclude,
		Enabled: sv.Enabled, PollInterval: sv.PollInterval, MissingAction: sv.MissingAction, Notes: sv.Notes,
	}
}

func (req *serverReq) apply(sv *store.Server) map[string]string {
	errs := map[string]string{}
	sv.Name = strings.TrimSpace(req.Name)
	sv.Slug = strings.ToLower(generator.Sanitize(sv.Name))
	switch {
	case sv.Name == "" || sv.Slug == "":
		errs["name"] = "required (letters or digits)"
	case isNumber(sv.Name):
		errs["name"] = "must not be a number"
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
	sv.MissingAction = strings.TrimSpace(req.MissingAction)
	if sv.MissingAction != "" && !store.ValidMissingAction(sv.MissingAction) {
		errs["missingAction"] = "empty (global default), keep, disable or delete"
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
	req := defaultServerReq()
	if !decode(w, r, &req) {
		return
	}
	s.saveServer(w, r, &store.Server{}, &req, true)
}

// handlePutServer updates a server by ID or name, or creates it when addressed by a name that
// does not exist yet (idempotent upsert for automation). Absent fields keep their value.
func (s *Server) handlePutServer(w http.ResponseWriter, r *http.Request) {
	sv, name, err := s.serverByRef(r)
	create := errors.Is(err, store.ErrNotFound) && name != ""
	if err != nil && !create {
		s.storeErr(w, err)
		return
	}
	req := defaultServerReq()
	if create {
		sv, req.Name = &store.Server{}, name
	} else {
		req = serverReqOf(sv)
	}
	if !decode(w, r, &req) {
		return
	}
	if create && !strings.EqualFold(strings.TrimSpace(req.Name), name) {
		validationErr(w, map[string]string{"name": "must match the name in the path"})
		return
	}
	s.saveServer(w, r, sv, &req, create)
}

func (s *Server) saveServer(w http.ResponseWriter, r *http.Request, sv *store.Server, req *serverReq, create bool) {
	if errs := req.apply(sv); len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	if s.rejectDuplicate(w, r, sv) {
		return
	}
	var err error
	if create {
		err = s.st.CreateServer(r.Context(), sv)
	} else {
		err = s.st.UpdateServer(r.Context(), sv)
	}
	if err != nil {
		s.storeErr(w, err)
		return
	}
	status, verb := http.StatusOK, "server updated"
	if create {
		status, verb = http.StatusCreated, "server created"
	}
	s.log.Info(verb, "server", sv.Name, "api", sv.APIURL, "by", actor(r.Context()))
	if sv.Enabled {
		s.syncAsync(sv)
	}
	writeJSON(w, status, viewServer(sv))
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
	sv, _, err := s.serverByRef(r)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if err := s.st.DeleteServer(r.Context(), sv.ID); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("server deleted", "server", sv.Name, "by", actor(r.Context()))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSyncServer(w http.ResponseWriter, r *http.Request) {
	sv, _, err := s.serverByRef(r)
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
	req := struct {
		serverReq
		ID int64 `json:"id"`
	}{serverReq: defaultServerReq()}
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
		Protocol string `json:"protocol"`
		Rule     string `json:"rule"`
		TLS      bool   `json:"tls"`
		// Passthrough is set for TCP routers that pass TLS through.
		Passthrough bool   `json:"passthrough"`
		Included    bool   `json:"included"`
		Reason      string `json:"reason,omitempty"`
		Detail      string `json:"detail,omitempty"`
		// Conflict is "rule" (an identical rule is already published elsewhere: this router
		// will not be published) or "host" (same host, different rule: warning only).
		Conflict     string `json:"conflict,omitempty"`
		ConflictWith string `json:"conflictWith,omitempty"`
	}
	items := []item{}
	for _, rt := range snap.Routers {
		ok, reason, detail := discovery.Check(sv, &rt)
		proto := cmp.Or(rt.Protocol, store.ProtoHTTP)
		it := item{Name: rt.Name, Provider: rt.Provider, Protocol: proto, Rule: rt.Rule, TLS: rt.TLS != nil,
			Passthrough: rt.TLS != nil && rt.TLS.Passthrough, Included: ok, Reason: reason, Detail: detail}
		if ok {
			if c, hit := published.rules[claimKey(proto, rt.Rule)]; hit && claimKey(proto, rt.Rule) != "" {
				it.Conflict, it.ConflictWith = "rule", c
			} else if proto == store.ProtoHTTP {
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

// claimKey identifies a rule for the conflict preview. UDP routes and the TCP catch-all
// HostSNI(`*`) compete per LB entry point, which the preview does not resolve: no key.
func claimKey(protocol, rule string) string {
	protocol = cmp.Or(protocol, store.ProtoHTTP)
	norm := generator.NormalizeRule(rule)
	if norm == "" || protocol == store.ProtoUDP || (protocol == store.ProtoTCP && norm == "HostSNI(`*`)") {
		return ""
	}
	return protocol + "|" + norm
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
		if key := claimKey(rt.Protocol, plan.Rule); key != "" {
			c.rules[key] = label
		}
		if cmp.Or(rt.Protocol, store.ProtoHTTP) == store.ProtoHTTP {
			for _, h := range plan.Hosts {
				c.hosts[h] = label
			}
		}
	}
	return c, nil
}

// --- routes ------------------------------------------------------------------------------

// handleListRoutes lists routes with their effective plans. Optional filters:
// server (name or ID), source (discovered|manual), protocol (http|tcp|udp) and name (manual
// route name, or the app router name with or without the @provider suffix).
func (s *Server) handleListRoutes(w http.ResponseWriter, r *http.Request) {
	res, in, err := s.generate(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	q := r.URL.Query()
	fServer, fSource, fName, fProto := q.Get("server"), q.Get("source"), q.Get("name"), q.Get("protocol")
	var serverID int64 = -1
	if fServer != "" {
		serverID = 0 // matches nothing unless found
		for _, sv := range in.Servers {
			if strconv.FormatInt(sv.ID, 10) == fServer || strings.EqualFold(sv.Name, fServer) {
				serverID = sv.ID
			}
		}
	}
	routes := []*store.Route{}
	plans := map[int64]generator.RoutePlan{}
	for _, rt := range in.Routes {
		if serverID >= 0 && (rt.ServerID == nil || *rt.ServerID != serverID) {
			continue
		}
		if fSource != "" && rt.Source != fSource {
			continue
		}
		if fProto != "" && rt.Protocol != fProto {
			continue
		}
		if fName != "" {
			base, _, _ := strings.Cut(rt.SourceName, "@")
			if rt.Name != fName && rt.SourceName != fName && base != fName {
				continue
			}
		}
		routes = append(routes, rt)
		plans[rt.ID] = res.Plans[rt.ID]
	}
	warnings := []generator.Warning{}
	for _, wr := range res.Warnings {
		if _, ok := plans[wr.RouteID]; ok || (wr.RouteID == 0 && len(q) == 0) {
			warnings = append(warnings, wr)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"routes": routes, "plans": plans, "warnings": warnings})
}

// routeByRef loads the route named by the {ref} path value: an ID (any route) or the name of
// a manual route. name is set when ref is not a number.
func (s *Server) routeByRef(r *http.Request) (rt *store.Route, name string, err error) {
	id, name := pathRef(r)
	if id > 0 {
		rt, err = s.st.GetRoute(r.Context(), id)
		return rt, "", err
	}
	rt, err = s.st.GetManualRouteByName(r.Context(), name)
	return rt, name, err
}

func (s *Server) handleGetRoute(w http.ResponseWriter, r *http.Request) {
	rt, _, err := s.routeByRef(r)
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
		if wr.RouteID == rt.ID {
			warns = append(warns, wr)
		}
	}
	writeJSON(w, http.StatusOK, routeDetail{Route: rt, Plan: res.Plans[rt.ID], Warnings: nonNilSlice(warns)})
}

// routeDetail is a route with its effective plan, so GET returns the same object shape as PUT.
type routeDetail struct {
	*store.Route
	Plan     generator.RoutePlan `json:"plan"`
	Warnings []generator.Warning `json:"warnings"`
}

type routeReq struct {
	ServerID *int64 `json:"serverId"`
	// Server links a manual route to a server by name (alternative to serverId).
	Server string `json:"server,omitempty"`
	// Protocol (http, tcp, udp) is set when a manual route is created and cannot change.
	Protocol       string   `json:"protocol"`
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
	LBEntryPoints  []string `json:"lbEntryPoints"`
	PassHostHeader *bool    `json:"passHostHeader"`
	Notes          string   `json:"notes"`
}

// defaultRouteReq holds the values of fields omitted when a manual route is created.
func defaultRouteReq() routeReq {
	return routeReq{
		Protocol: store.ProtoHTTP, Enabled: true, TLSMode: store.ModeAuto, CertMode: store.CertAuto, Redirect: store.ModeAuto,
		MwMode: store.MwReplace, MwDisabled: []string{}, MwExtra: []string{}, Upstreams: []string{}, LBEntryPoints: []string{},
		PassHostHeader: new(true),
	}
}

// routeReqOf returns the editable state of a stored route.
func routeReqOf(rt *store.Route) routeReq {
	return routeReq{
		ServerID: rt.ServerID, Protocol: rt.Protocol, Name: rt.Name, Enabled: rt.Enabled, Rule: rt.Rule, RuleOverride: rt.RuleOverride,
		Priority: rt.Priority, TLSMode: rt.TLSMode, CertMode: rt.CertMode, CertResolver: rt.CertResolver,
		Redirect: rt.Redirect, MwMode: rt.MwMode, MwDisabled: rt.MwDisabled, MwExtra: rt.MwExtra,
		Upstreams: rt.Upstreams, LBEntryPoints: rt.LBEntryPoints, PassHostHeader: new(rt.PassHostHeader), Notes: rt.Notes,
	}
}

var (
	routeNameRe      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`)
	entryPointNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
)

func oneOf(v string, allowed ...string) bool { return slices.Contains(allowed, v) }

func (req *routeReq) apply(rt *store.Route) map[string]string {
	errs := map[string]string{}
	manual := rt.Source == store.SourceManual
	proto := cmp.Or(req.Protocol, store.ProtoHTTP)
	switch {
	case !store.ValidProtocol(proto):
		errs["protocol"] = "must be http, tcp or udp"
	case rt.ID != 0 && proto != cmp.Or(rt.Protocol, store.ProtoHTTP):
		errs["protocol"] = "cannot be changed; create a new route"
	default:
		rt.Protocol = proto
	}
	rt.Enabled = req.Enabled
	rt.TLSMode = cmp.Or(req.TLSMode, store.ModeAuto)
	rt.CertMode = cmp.Or(req.CertMode, store.CertAuto)
	rt.CertResolver = strings.TrimSpace(req.CertResolver)
	rt.Redirect = cmp.Or(req.Redirect, store.ModeAuto)
	rt.MwMode = cmp.Or(req.MwMode, store.MwInherit)
	rt.MwDisabled = cleanList(req.MwDisabled)
	rt.MwExtra = cleanList(req.MwExtra)
	rt.Upstreams = cleanList(req.Upstreams)
	rt.LBEntryPoints = cleanList(req.LBEntryPoints)
	rt.RuleOverride = strings.TrimSpace(req.RuleOverride)
	rt.Notes = req.Notes
	if req.PassHostHeader != nil {
		rt.PassHostHeader = *req.PassHostHeader
	} else if rt.ID == 0 {
		rt.PassHostHeader = true
	}

	switch rt.Protocol {
	case store.ProtoUDP:
		// UDP has no rules, TLS or middlewares.
		rt.TLSMode, rt.Redirect, rt.RuleOverride = store.ModeAuto, store.ModeAuto, ""
		rt.MwDisabled, rt.MwExtra = []string{}, []string{}
	default:
		if !oneOf(rt.TLSMode, store.ModeAuto, store.ModeOn, store.ModeOff, store.ModePassthrough) {
			errs["tlsMode"] = "must be auto, on, off or passthrough"
		}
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
		if rt.Protocol != store.ProtoHTTP {
			if err := generator.ValidAddress(u); err != nil {
				errs["upstreams"] = err.Error()
				break
			}
			continue
		}
		pu, err := url.Parse(u)
		if err != nil || !oneOf(pu.Scheme, "http", "https", "h2c") || pu.Host == "" {
			errs["upstreams"] = "invalid URL: " + u
			break
		}
	}
	for _, ep := range rt.LBEntryPoints {
		if !entryPointNameRe.MatchString(ep) {
			errs["lbEntryPoints"] = "invalid entry point name: " + ep
			break
		}
	}
	if rt.Protocol == store.ProtoHTTP && len(rt.LBEntryPoints) > 0 {
		errs["lbEntryPoints"] = "HTTP routes use the entry points from the settings"
	}

	if manual {
		rt.ServerID = req.ServerID
		rt.Name = strings.TrimSpace(req.Name)
		rt.Rule = strings.TrimSpace(req.Rule)
		rt.Priority = req.Priority
		rt.RuleOverride = ""
		rt.MwMode = store.MwReplace
		switch {
		case !routeNameRe.MatchString(rt.Name):
			errs["name"] = "1-63 characters: letters, digits, - and _"
		case isNumber(rt.Name):
			errs["name"] = "must not be a number"
		}
		switch {
		case rt.Protocol == store.ProtoUDP:
			rt.Rule = ""
		case rt.Rule == "":
			errs["rule"] = "required"
		}
		if len(rt.Upstreams) == 0 && errs["upstreams"] == "" {
			errs["upstreams"] = "at least one upstream is required"
		}
		if rt.Protocol != store.ProtoHTTP && len(rt.LBEntryPoints) == 0 && errs["lbEntryPoints"] == "" {
			errs["lbEntryPoints"] = "at least one LB entry point is required"
		}
	}
	return errs
}

func (s *Server) handleCreateRoute(w http.ResponseWriter, r *http.Request) {
	req := defaultRouteReq()
	if !decode(w, r, &req) {
		return
	}
	s.saveRoute(w, r, &store.Route{Source: store.SourceManual}, &req, true)
}

// handlePutRoute updates a route by ID (discovered or manual) or manual route name, or
// creates a manual route when addressed by a name that does not exist yet.
func (s *Server) handlePutRoute(w http.ResponseWriter, r *http.Request) {
	rt, name, err := s.routeByRef(r)
	create := errors.Is(err, store.ErrNotFound) && name != ""
	if err != nil && !create {
		s.storeErr(w, err)
		return
	}
	req := defaultRouteReq()
	if create {
		rt, req.Name = &store.Route{Source: store.SourceManual}, name
	} else {
		req = routeReqOf(rt)
	}
	if !decode(w, r, &req) {
		return
	}
	if create && req.Name != name {
		validationErr(w, map[string]string{"name": "must match the name in the path"})
		return
	}
	s.saveRoute(w, r, rt, &req, create)
}

func (s *Server) saveRoute(w http.ResponseWriter, r *http.Request, rt *store.Route, req *routeReq, create bool) {
	ctx := r.Context()
	if req.Server != "" {
		sv, err := s.st.GetServerByName(ctx, req.Server)
		if err != nil {
			validationErr(w, map[string]string{"server": "unknown server"})
			return
		}
		req.ServerID = &sv.ID
	}
	if errs := req.apply(rt); len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	if rt.Source == store.SourceManual && rt.ServerID != nil {
		if _, err := s.st.GetServer(ctx, *rt.ServerID); err != nil {
			validationErr(w, map[string]string{"serverId": "unknown server"})
			return
		}
	}
	var err error
	if create {
		err = s.st.CreateManualRoute(ctx, rt)
	} else {
		err = s.st.UpdateRoute(ctx, rt)
	}
	if err != nil {
		s.storeErr(w, err)
		return
	}
	saved, err := s.st.GetRoute(ctx, rt.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if create {
		s.log.Info("manual route created", "name", rt.Name, "rule", rt.Rule, "by", actor(ctx))
		writeJSON(w, http.StatusCreated, saved)
		return
	}
	s.log.Info("route updated", "id", rt.ID, "route", cmp.Or(rt.Name, rt.SourceName), "enabled", rt.Enabled, "by", actor(ctx))
	writeJSON(w, http.StatusOK, saved)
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
	s.log.Info("routes toggled", "count", len(req.IDs), "enabled", req.Enabled, "by", actor(r.Context()))
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePurgeMissing(w http.ResponseWriter, r *http.Request) {
	n, err := s.st.DeleteMissingRoutes(r.Context())
	if err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("missing routes purged", "count", n, "by", actor(r.Context()))
	writeJSON(w, http.StatusOK, map[string]int64{"deleted": n})
}

func (s *Server) handleDeleteRoute(w http.ResponseWriter, r *http.Request) {
	rt, _, err := s.routeByRef(r)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if rt.Source == store.SourceDiscovered && !rt.Missing {
		writeErr(w, http.StatusConflict, "route_active", "discovered routes can only be deleted once they are missing; disable it instead")
		return
	}
	if err := s.st.DeleteRoute(r.Context(), rt.ID); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("route deleted", "id", rt.ID, "route", cmp.Or(rt.Name, rt.SourceName), "by", actor(r.Context()))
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
	switch {
	case !mwNameRe.MatchString(m.Name):
		errs["name"] = "1-63 characters: letters, digits, - and _"
	case isNumber(m.Name):
		errs["name"] = "must not be a number"
	}
	if m.Type == "" {
		errs["type"] = "required"
	}
	if m.Config == nil {
		m.Config = map[string]any{}
	}
	return errs
}

// middlewareByRef loads the LB middleware named by the {ref} path value: an ID or a name.
func (s *Server) middlewareByRef(r *http.Request) (m *store.Middleware, name string, err error) {
	id, name := pathRef(r)
	if id > 0 {
		m, err = s.st.GetMiddleware(r.Context(), id)
		return m, "", err
	}
	m, err = s.st.GetMiddlewareByName(r.Context(), name)
	return m, name, err
}

func (s *Server) handleGetMiddleware(w http.ResponseWriter, r *http.Request) {
	m, _, err := s.middlewareByRef(r)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (s *Server) handleCreateMiddleware(w http.ResponseWriter, r *http.Request) {
	req := mwReq{Config: map[string]any{}}
	if !decode(w, r, &req) {
		return
	}
	s.saveMiddleware(w, r, &store.Middleware{}, &req, true)
}

// handlePutMiddleware updates a middleware by ID or name, or creates it when addressed by a
// name that does not exist yet.
func (s *Server) handlePutMiddleware(w http.ResponseWriter, r *http.Request) {
	m, name, err := s.middlewareByRef(r)
	create := errors.Is(err, store.ErrNotFound) && name != ""
	if err != nil && !create {
		s.storeErr(w, err)
		return
	}
	req := mwReq{Name: name, Config: map[string]any{}}
	if create {
		m = &store.Middleware{}
	} else {
		req = mwReq{Name: m.Name, Type: m.Type, Config: m.Config, Description: m.Description}
	}
	if !decode(w, r, &req) {
		return
	}
	if create && req.Name != name {
		validationErr(w, map[string]string{"name": "must match the name in the path"})
		return
	}
	s.saveMiddleware(w, r, m, &req, create)
}

func (s *Server) saveMiddleware(w http.ResponseWriter, r *http.Request, m *store.Middleware, req *mwReq, create bool) {
	if errs := req.apply(m); len(errs) > 0 {
		validationErr(w, errs)
		return
	}
	var err error
	if create {
		err = s.st.CreateMiddleware(r.Context(), m)
	} else {
		err = s.st.UpdateMiddleware(r.Context(), m)
	}
	if err != nil {
		s.storeErr(w, err)
		return
	}
	saved, err := s.st.GetMiddleware(r.Context(), m.ID)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if create {
		s.log.Info("middleware created", "name", m.Name, "type", m.Type, "by", actor(r.Context()))
		writeJSON(w, http.StatusCreated, saved)
		return
	}
	s.log.Info("middleware updated", "name", m.Name, "by", actor(r.Context()))
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteMiddleware(w http.ResponseWriter, r *http.Request) {
	m, _, err := s.middlewareByRef(r)
	if err != nil {
		s.storeErr(w, err)
		return
	}
	if err := s.st.DeleteMiddleware(r.Context(), m.ID); err != nil {
		s.storeErr(w, err)
		return
	}
	s.log.Info("middleware deleted", "name", m.Name, "by", actor(r.Context()))
	w.WriteHeader(http.StatusNoContent)
}
