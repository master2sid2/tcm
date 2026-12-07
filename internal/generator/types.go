// Package generator turns the stored state into a Traefik dynamic configuration for the LB.
package generator

// Config is the subset of the Traefik dynamic configuration produced by TCM.
type Config struct {
	HTTP *HTTP `json:"http,omitempty" yaml:"http,omitempty"`
	TCP  *TCP  `json:"tcp,omitempty" yaml:"tcp,omitempty"`
	UDP  *UDP  `json:"udp,omitempty" yaml:"udp,omitempty"`
	TLS  *TLS  `json:"tls,omitempty" yaml:"tls,omitempty"`
}

// HTTP is the http section of the dynamic configuration.
type HTTP struct {
	Routers           map[string]*Router           `json:"routers,omitempty" yaml:"routers,omitempty"`
	Services          map[string]*Service          `json:"services,omitempty" yaml:"services,omitempty"`
	Middlewares       map[string]map[string]any    `json:"middlewares,omitempty" yaml:"middlewares,omitempty"`
	ServersTransports map[string]*ServersTransport `json:"serversTransports,omitempty" yaml:"serversTransports,omitempty"`
}

// Router is an HTTP router.
type Router struct {
	EntryPoints []string   `json:"entryPoints,omitempty" yaml:"entryPoints,omitempty"`
	Rule        string     `json:"rule" yaml:"rule"`
	RuleSyntax  string     `json:"ruleSyntax,omitempty" yaml:"ruleSyntax,omitempty"`
	Priority    int        `json:"priority,omitzero" yaml:"priority,omitempty"`
	Service     string     `json:"service" yaml:"service"`
	Middlewares []string   `json:"middlewares,omitempty" yaml:"middlewares,omitempty"`
	TLS         *RouterTLS `json:"tls,omitempty" yaml:"tls,omitempty"`
}

// RouterTLS is the router TLS section. An empty value still enables TLS.
type RouterTLS struct {
	CertResolver string   `json:"certResolver,omitempty" yaml:"certResolver,omitempty"`
	Domains      []Domain `json:"domains,omitempty" yaml:"domains,omitempty"`
}

// Domain is a tls.domains entry.
type Domain struct {
	Main string   `json:"main,omitempty" yaml:"main,omitempty"`
	SANs []string `json:"sans,omitempty" yaml:"sans,omitempty"`
}

// Service is an HTTP service.
type Service struct {
	LoadBalancer *LoadBalancer `json:"loadBalancer" yaml:"loadBalancer"`
}

// LoadBalancer is a load-balancer service.
type LoadBalancer struct {
	Servers          []LBServer `json:"servers" yaml:"servers"`
	PassHostHeader   *bool      `json:"passHostHeader,omitempty" yaml:"passHostHeader,omitempty"`
	ServersTransport string     `json:"serversTransport,omitempty" yaml:"serversTransport,omitempty"`
}

// LBServer is a load-balancer target.
type LBServer struct {
	URL string `json:"url" yaml:"url"`
}

// ServersTransport configures the connection from the LB to upstreams.
type ServersTransport struct {
	InsecureSkipVerify bool `json:"insecureSkipVerify,omitzero" yaml:"insecureSkipVerify,omitempty"`
}

// TCP is the tcp section of the dynamic configuration.
type TCP struct {
	Routers     map[string]*TCPRouter     `json:"routers,omitempty" yaml:"routers,omitempty"`
	Services    map[string]*TCPService    `json:"services,omitempty" yaml:"services,omitempty"`
	Middlewares map[string]map[string]any `json:"middlewares,omitempty" yaml:"middlewares,omitempty"`
}

// TCPRouter is a TCP router.
type TCPRouter struct {
	EntryPoints []string      `json:"entryPoints,omitempty" yaml:"entryPoints,omitempty"`
	Rule        string        `json:"rule" yaml:"rule"`
	RuleSyntax  string        `json:"ruleSyntax,omitempty" yaml:"ruleSyntax,omitempty"`
	Priority    int           `json:"priority,omitzero" yaml:"priority,omitempty"`
	Service     string        `json:"service" yaml:"service"`
	Middlewares []string      `json:"middlewares,omitempty" yaml:"middlewares,omitempty"`
	TLS         *TCPRouterTLS `json:"tls,omitempty" yaml:"tls,omitempty"`
}

// TCPRouterTLS is the TLS section of a TCP router: either passthrough or terminated on the LB.
type TCPRouterTLS struct {
	Passthrough  bool     `json:"passthrough,omitzero" yaml:"passthrough,omitempty"`
	CertResolver string   `json:"certResolver,omitempty" yaml:"certResolver,omitempty"`
	Domains      []Domain `json:"domains,omitempty" yaml:"domains,omitempty"`
}

// TCPService is a TCP service.
type TCPService struct {
	LoadBalancer *TCPLoadBalancer `json:"loadBalancer" yaml:"loadBalancer"`
}

// TCPLoadBalancer balances over TCP addresses.
type TCPLoadBalancer struct {
	Servers []AddressServer `json:"servers" yaml:"servers"`
}

// AddressServer is a TCP or UDP target.
type AddressServer struct {
	Address string `json:"address" yaml:"address"`
}

// UDP is the udp section of the dynamic configuration.
type UDP struct {
	Routers  map[string]*UDPRouter  `json:"routers,omitempty" yaml:"routers,omitempty"`
	Services map[string]*UDPService `json:"services,omitempty" yaml:"services,omitempty"`
}

// UDPRouter is a UDP router (UDP has no rules: one router per entry point).
type UDPRouter struct {
	EntryPoints []string `json:"entryPoints,omitempty" yaml:"entryPoints,omitempty"`
	Service     string   `json:"service" yaml:"service"`
}

// UDPService is a UDP service.
type UDPService struct {
	LoadBalancer *UDPLoadBalancer `json:"loadBalancer" yaml:"loadBalancer"`
}

// UDPLoadBalancer balances over UDP addresses.
type UDPLoadBalancer struct {
	Servers []AddressServer `json:"servers" yaml:"servers"`
}

// TLS is the tls section of the dynamic configuration.
type TLS struct {
	Certificates []Certificate `json:"certificates,omitempty" yaml:"certificates,omitempty"`
}

// Certificate is an inline certificate (Traefik accepts PEM content in certFile/keyFile).
type Certificate struct {
	CertFile string `json:"certFile" yaml:"certFile"`
	KeyFile  string `json:"keyFile" yaml:"keyFile"`
}

// Severity of a generation warning.
const (
	SevInfo = "info"
	SevWarn = "warn"
)

// Warning is a non-fatal problem found while generating the configuration.
type Warning struct {
	RouteID  int64  `json:"routeId,omitzero"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// MiddlewarePlan explains what happened to one middleware of a route.
type MiddlewarePlan struct {
	Name   string `json:"name"`             // as referenced by the app router / user
	LBName string `json:"lbName,omitempty"` // as emitted for the LB
	Origin string `json:"origin"`           // global, inherited, extra
	Status string `json:"status"`           // applied, disabled, skipped, missing
	Note   string `json:"note,omitempty"`
}

// RoutePlan is the effective result for a single route, shown in the UI.
type RoutePlan struct {
	Published bool   `json:"published"`
	Reason    string `json:"reason,omitempty"`
	Protocol  string `json:"protocol"`
	// DuplicateOf is the route that already publishes the same rule from another source.
	DuplicateOf int64    `json:"duplicateOf,omitzero"`
	Routers     []string `json:"routers"`
	Rule        string   `json:"rule"`
	Hosts       []string `json:"hosts"`
	// EntryPoints are the LB entry points of a TCP or UDP route.
	EntryPoints []string `json:"entryPoints,omitempty"`
	TLS         bool     `json:"tls"`
	// Passthrough means the LB forwards TLS untouched (routed by SNI); the app terminates it.
	Passthrough  bool             `json:"passthrough"`
	CertSource   string           `json:"certSource,omitempty"` // resolver, ca, default, app
	CertResolver string           `json:"certResolver,omitempty"`
	Redirect     bool             `json:"redirect"`
	Upstreams    []string         `json:"upstreams"`
	Middlewares  []MiddlewarePlan `json:"middlewares"`
}

// Result is the generated configuration together with diagnostics.
type Result struct {
	Config   *Config             `json:"config"`
	Warnings []Warning           `json:"warnings"`
	Plans    map[int64]RoutePlan `json:"plans"`
}
