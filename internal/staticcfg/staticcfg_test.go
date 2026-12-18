package staticcfg

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestReadYAMLAndTOML(t *testing.T) {
	dir := t.TempDir()
	y := filepath.Join(dir, "traefik.yml")
	_ = os.WriteFile(y, []byte(`
entryPoints:
  web:
    address: ":80"
    http:
      redirections:
        entryPoint:
          to: websecure
  websecure:
    address: ":443"
certificatesResolvers:
  le:
    acme:
      email: a@b.c
      httpChallenge: {entryPoint: web}
  le-dns:
    acme:
      email: a@b.c
      caServer: https://acme-staging-v02.api.letsencrypt.org/directory
      dnsChallenge: {provider: cloudflare}
providers:
  http:
    endpoint: http://tcm:8080/provider/config
`), 0o600)
	info := Read(y)
	if info.Error != "" || !slices.Equal(info.Resolvers, []string{"le", "le-dns"}) || !info.HTTPProvider {
		t.Fatalf("yaml: %+v", info)
	}
	if r := info.ResolverInfo; len(r) != 2 || r[0].Challenge != "http" || r[0].EntryPoint != "web" ||
		r[1].Challenge != "dns" || r[1].DNSProvider != "cloudflare" || r[1].CAServer == "" {
		t.Fatalf("resolver info: %+v", info.ResolverInfo)
	}
	if info.EntryPoints[0].Name != "web" || info.EntryPoints[0].Redirect != "websecure" {
		t.Fatalf("entry points: %+v", info.EntryPoints)
	}

	tm := filepath.Join(dir, "traefik.toml")
	_ = os.WriteFile(tm, []byte(`
[entryPoints]
  [entryPoints.web]
    address = ":80"
  [entryPoints.websecure]
    address = ":443"
[certificatesResolvers.myresolver.acme]
  email = "x@y.z"
  [certificatesResolvers.myresolver.acme.tlsChallenge]
[providers.http]
  endpoint = "http://tcm/provider/config"
`), 0o600)
	info = Read(tm)
	if r := info.ResolverInfo; len(r) != 1 || r[0].Email != "x@y.z" || r[0].Challenge != "tls" {
		t.Fatalf("toml resolver info: %+v", r)
	}
	if !slices.Equal(info.Resolvers, []string{"myresolver"}) || len(info.EntryPoints) != 2 || info.EntryPoints[1].Address != ":443" || !info.HTTPProvider {
		t.Fatalf("toml: %+v", info)
	}
}
