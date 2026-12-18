package store

import "time"

// Roles.
const (
	RoleAdmin  = "admin"  // everything, including users and settings
	RoleEditor = "editor" // servers, routes, middlewares, certificates
	RoleViewer = "viewer" // read only
)

// ValidRole reports whether r is a known role.
func ValidRole(r string) bool { return r == RoleAdmin || r == RoleEditor || r == RoleViewer }

// User is an account allowed to use the UI/API.
type User struct {
	ID           int64      `json:"id"`
	Username     string     `json:"username"`
	PasswordHash string     `json:"-"`
	Role         string     `json:"role"`
	Disabled     bool       `json:"disabled"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
	LastLoginAt  *time.Time `json:"lastLoginAt"`
}

// Session is a login session; only the SHA-256 of the token is stored.
type Session struct {
	TokenHash string
	UserID    int64
	CreatedAt time.Time
	ExpiresAt time.Time
	IP        string
	UserAgent string
}

// Server auth types.
const (
	AuthNone   = "none"
	AuthBasic  = "basic"
	AuthBearer = "bearer"
)

// Upstream modes describe how the LB reaches an app Traefik.
const (
	UpstreamAuto  = "auto"  // scheme and port derived from the app router's entry point
	UpstreamFixed = "fixed" // always UpstreamScheme://UpstreamHost:UpstreamPort
)

// EntryPoint is an entry point reported by an app Traefik.
type EntryPoint struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Port    int    `json:"port,omitzero"`
}

// Server is an application host running its own Traefik.
type Server struct {
	ID             int64    `json:"id"`
	Name           string   `json:"name"`
	Slug           string   `json:"slug"`
	APIURL         string   `json:"apiUrl"`
	AuthType       string   `json:"authType"`
	AuthUsername   string   `json:"authUsername"`
	AuthPassword   string   `json:"authPassword,omitempty"`
	AuthToken      string   `json:"authToken,omitempty"`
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
	// PollInterval in seconds; 0 uses the global interval.
	PollInterval int `json:"pollInterval"`
	// MissingAction overrides the global action for routes that vanish from this server ("" = global).
	MissingAction  string     `json:"missingAction"`
	Notes          string     `json:"notes"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	LastSyncAt     *time.Time `json:"lastSyncAt"`
	LastOKAt       *time.Time `json:"lastOkAt"`
	LastError      string     `json:"lastError"`
	LastDurationMs int        `json:"lastDurationMs"`
	TraefikVersion string     `json:"traefikVersion"`
	// InstanceID fingerprints the Traefik process (version + start time) to detect duplicates.
	InstanceID  string       `json:"instanceId"`
	EntryPoints []EntryPoint `json:"entryPoints"`
}

// Route protocols, matching the http, tcp and udp sections of the Traefik configuration.
const (
	ProtoHTTP = "http"
	ProtoTCP  = "tcp"
	ProtoUDP  = "udp"
)

// ValidProtocol reports whether p is a known protocol.
func ValidProtocol(p string) bool { return p == ProtoHTTP || p == ProtoTCP || p == ProtoUDP }

// Actions applied to a discovered route that vanished from its app Traefik.
const (
	MissingKeep    = "keep"    // flag as missing (unpublished until it returns)
	MissingDisable = "disable" // flag as missing and disable, so it returns unpublished
	MissingDelete  = "delete"  // delete the route with its overrides
)

// ValidMissingAction reports whether a is a known missing-route action.
func ValidMissingAction(a string) bool {
	return a == MissingKeep || a == MissingDisable || a == MissingDelete
}

// Route sources.
const (
	SourceDiscovered = "discovered"
	SourceManual     = "manual"
)

// Tri-state modes used by routes.
const (
	ModeAuto = "auto"
	ModeOn   = "on"
	ModeOff  = "off"
	// ModePassthrough (TLS mode only) forwards the TLS stream untouched, routed by SNI:
	// the app Traefik terminates TLS with its own certificate.
	ModePassthrough = "passthrough"
)

// Certificate modes for TLS-enabled routes.
const (
	CertAuto     = "auto"     // follow the app router (mapped resolver) or the global default
	CertResolver = "resolver" // use CertResolver
	CertCA       = "ca"       // issue a certificate from the built-in CA
	CertNone     = "none"     // tls: {} without resolver (default certificate / stored certs)
)

// Middleware modes for routes.
const (
	MwInherit = "inherit" // inherited app middlewares (minus disabled) + extra
	MwReplace = "replace" // only extra middlewares
)

// AppTLS is the TLS section of an app router.
type AppTLS struct {
	// Passthrough is set for TCP routers that forward TLS without terminating it.
	Passthrough  bool        `json:"passthrough,omitzero"`
	CertResolver string      `json:"certResolver,omitempty"`
	Options      string      `json:"options,omitempty"`
	Domains      []TLSDomain `json:"domains,omitempty"`
}

// TLSDomain mirrors Traefik's tls.domains entry.
type TLSDomain struct {
	Main string   `json:"main,omitempty"`
	SANs []string `json:"sans,omitempty"`
}

// Route is a single published entry on the LB. Discovered routes mirror an app router;
// manual routes point at arbitrary upstream URLs (e.g. services outside Docker).
type Route struct {
	ID       int64  `json:"id"`
	ServerID *int64 `json:"serverId"`
	// Protocol is http, tcp or udp.
	Protocol       string   `json:"protocol"`
	Source         string   `json:"source"`
	SourceName     string   `json:"sourceName"`
	Name           string   `json:"name"`
	Enabled        bool     `json:"enabled"`
	Missing        bool     `json:"missing"`
	AppStatus      string   `json:"appStatus"`
	Rule           string   `json:"rule"`
	RuleSyntax     string   `json:"ruleSyntax"`
	RuleOverride   string   `json:"ruleOverride"`
	Priority       int      `json:"priority"`
	AppEntryPoints []string `json:"appEntryPoints"`
	AppTLS         *AppTLS  `json:"appTls"`
	AppMiddlewares []string `json:"appMiddlewares"`
	AppService     string   `json:"appService"`
	TLSMode        string   `json:"tlsMode"`
	CertMode       string   `json:"certMode"`
	CertResolver   string   `json:"certResolver"`
	Redirect       string   `json:"redirect"`
	MwMode         string   `json:"mwMode"`
	MwDisabled     []string `json:"mwDisabled"`
	MwExtra        []string `json:"mwExtra"`
	// Upstreams are URLs for HTTP routes and host:port addresses for TCP and UDP routes.
	Upstreams []string `json:"upstreams"`
	// LBEntryPoints are the LB entry points of a TCP or UDP route; empty for discovered routes
	// means "the LB entry point matching the app entry point".
	LBEntryPoints  []string   `json:"lbEntryPoints"`
	PassHostHeader bool       `json:"passHostHeader"`
	Notes          string     `json:"notes"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	LastSeenAt     *time.Time `json:"lastSeenAt"`
}

// EffectiveRule returns the override rule when set, otherwise the discovered one.
func (r *Route) EffectiveRule() string {
	if r.RuleOverride != "" {
		return r.RuleOverride
	}
	return r.Rule
}

// DiscoveredMiddleware is a middleware definition read from an app Traefik.
type DiscoveredMiddleware struct {
	ServerID int64          `json:"serverId"`
	Protocol string         `json:"protocol"` // http or tcp
	Name     string         `json:"name"`     // qualified, e.g. "auth@docker"
	Type     string         `json:"type"`     // config key, e.g. "basicAuth"
	Config   map[string]any `json:"config"`
}

// Middleware is a middleware defined on the LB side by the user.
type Middleware struct {
	ID          int64          `json:"id"`
	Name        string         `json:"name"`
	Type        string         `json:"type"`
	Config      map[string]any `json:"config"`
	Description string         `json:"description"`
	CreatedAt   time.Time      `json:"createdAt"`
	UpdatedAt   time.Time      `json:"updatedAt"`
}

// Certificate is a leaf certificate issued by the built-in CA.
type Certificate struct {
	ID        int64     `json:"id"`
	Domains   string    `json:"domains"` // sorted, comma separated
	CertPEM   string    `json:"-"`
	KeyPEM    string    `json:"-"`
	NotBefore time.Time `json:"notBefore"`
	NotAfter  time.Time `json:"notAfter"`
	CreatedAt time.Time `json:"createdAt"`
}
