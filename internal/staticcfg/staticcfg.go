// Package staticcfg reads the static configuration of the LB Traefik to discover
// certificate resolvers and entry points (they cannot be set through dynamic config).
package staticcfg

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// EntryPoint is an entry point declared in the static configuration.
type EntryPoint struct {
	Name     string `json:"name"`
	Address  string `json:"address"`
	Redirect string `json:"redirect,omitempty"` // target entry point of an entry-point level redirect
}

// Resolver describes an ACME certificate resolver of the static configuration.
type Resolver struct {
	Name string `json:"name"`
	// Challenge is "http", "tls" or "dns" ("" when none is configured).
	Challenge string `json:"challenge,omitempty"`
	// EntryPoint serves the HTTP-01 challenge.
	EntryPoint string `json:"entryPoint,omitempty"`
	// DNSProvider is the lego provider of the DNS-01 challenge (e.g. cloudflare).
	DNSProvider string `json:"dnsProvider,omitempty"`
	Email       string `json:"email,omitempty"`
	// CAServer is the ACME directory when not Let's Encrypt production (e.g. staging).
	CAServer string `json:"caServer,omitempty"`
	Storage  string `json:"storage,omitempty"`
}

// Info is what TCM extracts from the static configuration.
type Info struct {
	Path      string   `json:"path"`
	Resolvers []string `json:"resolvers"`
	// ResolverInfo details each resolver of Resolvers, in the same order.
	ResolverInfo []Resolver   `json:"resolverInfo"`
	EntryPoints  []EntryPoint `json:"entryPoints"`
	HTTPProvider bool         `json:"httpProvider"`
	Error        string       `json:"error,omitempty"`
}

// Read parses a YAML or TOML static configuration file.
func Read(path string) Info {
	info := Info{Path: path, Resolvers: []string{}, ResolverInfo: []Resolver{}, EntryPoints: []EntryPoint{}}
	data, err := os.ReadFile(path)
	if err != nil {
		info.Error = err.Error()
		return info
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".toml":
		parseTOML(string(data), &info)
	default:
		if err := parseYAML(data, &info); err != nil {
			info.Error = err.Error()
		}
	}
	slices.Sort(info.Resolvers)
	slices.SortFunc(info.ResolverInfo, func(a, b Resolver) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(info.EntryPoints, func(a, b EntryPoint) int { return strings.Compare(a.Name, b.Name) })
	return info
}

type yamlStatic struct {
	EntryPoints map[string]struct {
		Address string `yaml:"address"`
		HTTP    struct {
			Redirections struct {
				EntryPoint struct {
					To string `yaml:"to"`
				} `yaml:"entryPoint"`
			} `yaml:"redirections"`
		} `yaml:"http"`
	} `yaml:"entryPoints"`
	CertificatesResolvers map[string]struct {
		ACME struct {
			Email         string `yaml:"email"`
			CAServer      string `yaml:"caServer"`
			Storage       string `yaml:"storage"`
			HTTPChallenge *struct {
				EntryPoint string `yaml:"entryPoint"`
			} `yaml:"httpChallenge"`
			TLSChallenge *struct{} `yaml:"tlsChallenge"`
			DNSChallenge *struct {
				Provider string `yaml:"provider"`
			} `yaml:"dnsChallenge"`
		} `yaml:"acme"`
	} `yaml:"certificatesResolvers"`
	Providers map[string]any `yaml:"providers"`
}

func parseYAML(data []byte, info *Info) error {
	var s yamlStatic
	if err := yaml.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("parse YAML: %w", err)
	}
	for name, cr := range s.CertificatesResolvers {
		info.Resolvers = append(info.Resolvers, name)
		a := cr.ACME
		r := Resolver{Name: name, Email: a.Email, CAServer: a.CAServer, Storage: a.Storage}
		switch {
		case a.DNSChallenge != nil:
			r.Challenge, r.DNSProvider = "dns", a.DNSChallenge.Provider
		case a.HTTPChallenge != nil:
			r.Challenge, r.EntryPoint = "http", a.HTTPChallenge.EntryPoint
		case a.TLSChallenge != nil:
			r.Challenge = "tls"
		}
		info.ResolverInfo = append(info.ResolverInfo, r)
	}
	for name, ep := range s.EntryPoints {
		info.EntryPoints = append(info.EntryPoints, EntryPoint{Name: name, Address: ep.Address, Redirect: ep.HTTP.Redirections.EntryPoint.To})
	}
	_, info.HTTPProvider = s.Providers["http"]
	return nil
}

var (
	tomlSection = regexp.MustCompile(`(?m)^\s*\[\s*([A-Za-z0-9_.\-"]+)\s*\]`)
	tomlAddress = regexp.MustCompile(`(?m)^\s*address\s*=\s*"([^"]*)"`)
	tomlString  = func(key string) *regexp.Regexp {
		return regexp.MustCompile(`(?m)^\s*` + key + `\s*=\s*"([^"]*)"`)
	}
	tomlEmail      = tomlString("email")
	tomlCAServer   = tomlString("caServer")
	tomlStorage    = tomlString("storage")
	tomlEntryPoint = tomlString("entryPoint")
	tomlProvider   = tomlString("provider")
)

func tomlValue(re *regexp.Regexp, body string) string {
	if m := re.FindStringSubmatch(body); m != nil {
		return m[1]
	}
	return ""
}

// parseTOML is a deliberately small section scanner: only names and addresses are needed.
func parseTOML(data string, info *Info) {
	idx := tomlSection.FindAllStringSubmatchIndex(data, -1)
	seenEP := map[string]int{}
	seenRes := map[string]int{}
	for i, m := range idx {
		section := strings.ReplaceAll(data[m[2]:m[3]], `"`, "")
		parts := strings.Split(section, ".")
		end := len(data)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		body := data[m[1]:end]
		switch {
		case len(parts) >= 2 && parts[0] == "certificatesResolvers":
			pos, ok := seenRes[parts[1]]
			if !ok {
				info.Resolvers = append(info.Resolvers, parts[1])
				info.ResolverInfo = append(info.ResolverInfo, Resolver{Name: parts[1]})
				pos = len(info.ResolverInfo) - 1
				seenRes[parts[1]] = pos
			}
			r := &info.ResolverInfo[pos]
			switch strings.Join(parts[2:], ".") {
			case "acme":
				r.Email = cmp.Or(tomlValue(tomlEmail, body), r.Email)
				r.CAServer = cmp.Or(tomlValue(tomlCAServer, body), r.CAServer)
				r.Storage = cmp.Or(tomlValue(tomlStorage, body), r.Storage)
			case "acme.httpChallenge":
				r.Challenge, r.EntryPoint = "http", tomlValue(tomlEntryPoint, body)
			case "acme.tlsChallenge":
				r.Challenge = "tls"
			case "acme.dnsChallenge":
				r.Challenge, r.DNSProvider = "dns", tomlValue(tomlProvider, body)
			}
		case len(parts) >= 2 && parts[0] == "entryPoints":
			pos, ok := seenEP[parts[1]]
			if !ok {
				info.EntryPoints = append(info.EntryPoints, EntryPoint{Name: parts[1]})
				pos = len(info.EntryPoints) - 1
				seenEP[parts[1]] = pos
			}
			if len(parts) == 2 {
				if a := tomlAddress.FindStringSubmatch(body); a != nil {
					info.EntryPoints[pos].Address = a[1]
				}
			}
		case len(parts) >= 2 && parts[0] == "providers" && parts[1] == "http":
			info.HTTPProvider = true
		}
	}
}
