// Package staticcfg reads the static configuration of the LB Traefik to discover
// certificate resolvers and entry points (they cannot be set through dynamic config).
package staticcfg

import (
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

// Info is what TCM extracts from the static configuration.
type Info struct {
	Path         string       `json:"path"`
	Resolvers    []string     `json:"resolvers"`
	EntryPoints  []EntryPoint `json:"entryPoints"`
	HTTPProvider bool         `json:"httpProvider"`
	Error        string       `json:"error,omitempty"`
}

// Read parses a YAML or TOML static configuration file.
func Read(path string) Info {
	info := Info{Path: path, Resolvers: []string{}, EntryPoints: []EntryPoint{}}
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
	CertificatesResolvers map[string]any `yaml:"certificatesResolvers"`
	Providers             map[string]any `yaml:"providers"`
}

func parseYAML(data []byte, info *Info) error {
	var s yamlStatic
	if err := yaml.Unmarshal(data, &s); err != nil {
		return fmt.Errorf("parse YAML: %w", err)
	}
	for name := range s.CertificatesResolvers {
		info.Resolvers = append(info.Resolvers, name)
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
)

// parseTOML is a deliberately small section scanner: only names and addresses are needed.
func parseTOML(data string, info *Info) {
	idx := tomlSection.FindAllStringSubmatchIndex(data, -1)
	seenEP := map[string]int{}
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
			if !slices.Contains(info.Resolvers, parts[1]) {
				info.Resolvers = append(info.Resolvers, parts[1])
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
