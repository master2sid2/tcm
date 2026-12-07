// Package traefik is a minimal client for the Traefik API (v2 and v3).
package traefik

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Auth describes how to authenticate against the Traefik API.
type Auth struct {
	Type     string // none, basic, bearer
	Username string
	Password string
	Token    string
}

// Client talks to one Traefik API.
type Client struct {
	base *url.URL
	auth Auth
	http *http.Client
}

// NewClient creates a client for the API at baseURL (e.g. http://10.0.0.5:8080).
func NewClient(baseURL string, auth Auth, skipVerify bool, timeout time.Duration) (*Client, error) {
	u, err := url.Parse(strings.TrimRight(baseURL, "/"))
	if err != nil {
		return nil, fmt.Errorf("invalid API URL: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("invalid API URL scheme %q", u.Scheme)
	}
	if u.Host == "" {
		return nil, fmt.Errorf("invalid API URL: missing host")
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: skipVerify} //nolint:gosec // opt-in per server
	return &Client{base: u, auth: auth, http: &http.Client{Transport: tr, Timeout: timeout}}, nil
}

// Router is a router as reported by /api/{http,tcp,udp}/routers. UDP routers have no rule,
// middlewares or TLS.
type Router struct {
	// Protocol is "http", "tcp" or "udp" (set by Fetch, not part of the API response).
	Protocol    string     `json:"-"`
	Name        string     `json:"name"`
	Provider    string     `json:"provider"`
	EntryPoints []string   `json:"entryPoints"`
	Using       []string   `json:"using"`
	Middlewares []string   `json:"middlewares"`
	Service     string     `json:"service"`
	Rule        string     `json:"rule"`
	RuleSyntax  string     `json:"ruleSyntax"`
	Priority    int        `json:"priority"`
	TLS         *RouterTLS `json:"tls"`
	Status      string     `json:"status"`
}

// RouterTLS is the TLS section of a router.
type RouterTLS struct {
	Passthrough  bool     `json:"passthrough"` // TCP only
	Options      string   `json:"options"`
	CertResolver string   `json:"certResolver"`
	Domains      []Domain `json:"domains"`
}

// Domain is a tls.domains entry.
type Domain struct {
	Main string   `json:"main"`
	SANs []string `json:"sans"`
}

// Middleware is a middleware as reported by /api/http/middlewares or /api/tcp/middlewares.
type Middleware struct {
	Protocol string // "http" or "tcp"
	Name     string
	Provider string
	Status   string
	Type     string         // config key, e.g. "basicAuth"
	Config   map[string]any // config body for that key
}

// EntryPoint as reported by /api/entrypoints.
type EntryPoint struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// Version as reported by /api/version.
type Version struct {
	Version   string `json:"Version"`
	Codename  string `json:"Codename"`
	StartDate string `json:"startDate"`
}

// InstanceID identifies a running Traefik process: version plus its start time with
// nanosecond precision. The same instance reached through different addresses (IP, DNS,
// VPN) yields the same value. Empty when the API does not report a start date.
func (v Version) InstanceID() string {
	if v.StartDate == "" {
		return ""
	}
	return v.Version + "@" + v.StartDate
}

// Snapshot is everything TCM needs from one Traefik.
type Snapshot struct {
	Version     Version
	EntryPoints []EntryPoint
	Routers     []Router
	Middlewares []Middleware
}

// Fetch reads the version, entry points, routers (HTTP, TCP, UDP) and middlewares (HTTP, TCP).
// TCP and UDP endpoints that are missing (404) count as empty.
func (c *Client) Fetch(ctx context.Context) (*Snapshot, error) {
	var s Snapshot
	if err := c.getJSON(ctx, "/api/version", &s.Version); err != nil {
		return nil, err
	}
	if err := c.getJSON(ctx, "/api/entrypoints", &s.EntryPoints); err != nil {
		return nil, err
	}
	for _, proto := range []string{"http", "tcp", "udp"} {
		err := c.getPaged(ctx, "/api/"+proto+"/routers", func(raw json.RawMessage) error {
			var items []Router
			if err := json.Unmarshal(raw, &items); err != nil {
				return err
			}
			for i := range items {
				items[i].Protocol = proto
			}
			s.Routers = append(s.Routers, items...)
			return nil
		})
		if err != nil && (proto == "http" || !isNotFound(err)) {
			return nil, err
		}
	}
	for _, proto := range []string{"http", "tcp"} {
		err := c.getPaged(ctx, "/api/"+proto+"/middlewares", func(raw json.RawMessage) error {
			var items []map[string]json.RawMessage
			if err := json.Unmarshal(raw, &items); err != nil {
				return err
			}
			for _, it := range items {
				m := parseMiddleware(it)
				m.Protocol = proto
				s.Middlewares = append(s.Middlewares, m)
			}
			return nil
		})
		if err != nil && (proto == "http" || !isNotFound(err)) {
			return nil, err
		}
	}
	return &s, nil
}

// statusError is a non-200 response of the API.
type statusError struct {
	path   string
	status int
	body   string
}

func (e *statusError) Error() string {
	return fmt.Sprintf("GET %s: HTTP %d %s", e.path, e.status, e.body)
}

func isNotFound(err error) bool {
	se, ok := errors.AsType[*statusError](err)
	return ok && se.status == http.StatusNotFound
}

// metaKeys are fields of the runtime middleware info that are not configuration.
var metaKeys = map[string]bool{"name": true, "provider": true, "status": true, "usedBy": true, "type": true, "error": true}

func parseMiddleware(raw map[string]json.RawMessage) Middleware {
	var m Middleware
	_ = json.Unmarshal(raw["name"], &m.Name)
	_ = json.Unmarshal(raw["provider"], &m.Provider)
	_ = json.Unmarshal(raw["status"], &m.Status)
	for k, v := range raw {
		if metaKeys[k] {
			continue
		}
		var cfg map[string]any
		if json.Unmarshal(v, &cfg) == nil {
			m.Type, m.Config = k, cfg
			break
		}
	}
	if m.Config == nil {
		m.Config = map[string]any{}
	}
	return m
}

const maxPages = 50

func (c *Client) getPaged(ctx context.Context, path string, each func(json.RawMessage) error) error {
	page := 1
	for range maxPages {
		body, next, err := c.get(ctx, fmt.Sprintf("%s?per_page=500&page=%d", path, page))
		if err != nil {
			return err
		}
		if err := each(body); err != nil {
			return fmt.Errorf("decode %s: %w", path, err)
		}
		if next == "" {
			return nil
		}
		n, err := strconv.Atoi(next)
		if err != nil || n <= page {
			return nil
		}
		page = n
	}
	return nil
}

func (c *Client) getJSON(ctx context.Context, path string, dst any) error {
	body, _, err := c.get(ctx, path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(body, dst); err != nil {
		return fmt.Errorf("decode %s: %w", path, err)
	}
	return nil
}

func (c *Client) get(ctx context.Context, pathAndQuery string) ([]byte, string, error) {
	ref, err := url.Parse(pathAndQuery)
	if err != nil {
		return nil, "", err
	}
	u := *c.base
	u.Path = strings.TrimRight(c.base.Path, "/") + ref.Path
	u.RawQuery = ref.RawQuery

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "github.com/master2sid2/tcm/1")
	switch c.auth.Type {
	case "basic":
		req.SetBasicAuth(c.auth.Username, c.auth.Password)
	case "bearer":
		req.Header.Set("Authorization", "Bearer "+c.auth.Token)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode != http.StatusOK {
		snippet := strings.TrimSpace(string(body))
		if len(snippet) > 200 {
			snippet = snippet[:200]
		}
		return nil, "", &statusError{path: ref.Path, status: resp.StatusCode, body: snippet}
	}
	return body, resp.Header.Get("X-Next-Page"), nil
}

// Host returns the host part of the API URL (used as the default upstream host).
func (c *Client) Host() string { return c.base.Hostname() }

// PortFromAddress extracts the port of an entry point address like ":443", "0.0.0.0:80/tcp" or "[::]:8443".
func PortFromAddress(addr string) int {
	addr, _, _ = strings.Cut(addr, "/")
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}
