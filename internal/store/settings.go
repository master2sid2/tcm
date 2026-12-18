package store

import "context"

// Settings are the global options that drive config generation.
type Settings struct {
	// Entry point names of the LB Traefik.
	HTTPEntryPoint  string `json:"httpEntryPoint"`
	HTTPSEntryPoint string `json:"httpsEntryPoint"`

	// Resolvers lists certificate resolver names declared in the LB static config.
	// Names detected from the static config file are merged with these at runtime.
	Resolvers []string `json:"resolvers"`
	// DefaultResolver is used when the app router's resolver is unknown on the LB,
	// and for "auto" routes when DefaultCertMode is "resolver".
	DefaultResolver string `json:"defaultResolver"`
	// ResolverMap maps an app-side resolver name to an LB resolver name.
	ResolverMap map[string]string `json:"resolverMap"`
	// DefaultCertMode applies to "auto" TLS routes whose app router has no resolver:
	// "resolver" (DefaultResolver), "ca" (built-in CA) or "none" (default certificate).
	DefaultCertMode string `json:"defaultCertMode"`

	// RedirectDefault enables the HTTP -> HTTPS redirect for routes in "auto" redirect mode.
	RedirectDefault bool `json:"redirectDefault"`
	// RedirectPermanent emits 308/301 instead of 307/302.
	RedirectPermanent bool `json:"redirectPermanent"`
	// PlainRoutesTLS publishes app routers that have no TLS as HTTPS on the LB
	// (for "auto" TLS mode). When false the LB mirrors the app router.
	PlainRoutesTLS bool `json:"plainRoutesTls"`
	// CopyMiddlewares copies app middlewares to the LB for routes in "inherit" mode.
	CopyMiddlewares bool `json:"copyMiddlewares"`
	// GlobalMiddlewares are prepended to every published router.
	GlobalMiddlewares []string `json:"globalMiddlewares"`
	// PollInterval is the default polling interval of app servers in seconds
	// (0 = the value of the -poll-interval flag). Servers may override it.
	PollInterval int `json:"pollInterval"`
	// RouterPrefix is prepended to every generated router/service/middleware name.
	RouterPrefix string `json:"routerPrefix"`
	// MissingAction is applied to discovered routes that vanish from their app Traefik:
	// MissingKeep, MissingDisable or MissingDelete. Servers may override it.
	MissingAction string `json:"missingAction"`
}

// EffectiveMissingAction returns the server's missing-route action, else the global one.
func (st Settings) EffectiveMissingAction(sv *Server) string {
	if sv != nil && ValidMissingAction(sv.MissingAction) {
		return sv.MissingAction
	}
	if ValidMissingAction(st.MissingAction) {
		return st.MissingAction
	}
	return MissingKeep
}

// DefaultSettings returns the initial settings.
func DefaultSettings() Settings {
	return Settings{
		HTTPEntryPoint:    "web",
		HTTPSEntryPoint:   "websecure",
		Resolvers:         []string{},
		ResolverMap:       map[string]string{},
		DefaultCertMode:   CertNone,
		RedirectDefault:   true,
		RedirectPermanent: true,
		PlainRoutesTLS:    false,
		CopyMiddlewares:   true,
		GlobalMiddlewares: []string{},
		MissingAction:     MissingKeep,
	}
}

const keySettings = "settings"

// GetSettings loads settings, filling defaults for absent fields.
func (s *Store) GetSettings(ctx context.Context) (Settings, error) {
	st := DefaultSettings()
	if _, err := s.GetKV(ctx, keySettings, &st); err != nil {
		return st, err
	}
	if st.ResolverMap == nil {
		st.ResolverMap = map[string]string{}
	}
	st.Resolvers = nonNil(st.Resolvers)
	st.GlobalMiddlewares = nonNil(st.GlobalMiddlewares)
	return st, nil
}

// SaveSettings stores settings.
func (s *Store) SaveSettings(ctx context.Context, st Settings) error {
	return s.SetKV(ctx, keySettings, st)
}
