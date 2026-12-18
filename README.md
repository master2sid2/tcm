# TCM — Traefik Config Manager

[![CI](https://github.com/master2sid2/tcm/actions/workflows/ci.yml/badge.svg)](https://github.com/master2sid2/tcm/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/master2sid2/tcm)](https://github.com/master2sid2/tcm/releases)
[![Go](https://img.shields.io/github/go-mod/go-version/master2sid2/tcm)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

TCM is a single Go binary with an embedded web UI. It sits next to a **central Traefik (LB)**
and feeds it the routes discovered by the **Traefik instances on your app servers**.

```
            ┌──────────── LB host ─────────────┐        ┌──────── app server N ────────┐
Internet ──▶│ Traefik (edge, TLS, ACME, CA)    │──HTTP/S──▶ Traefik (docker provider)  │──▶ containers
            │   ▲ providers.http               │        │   ▲ /api (routers, mws, eps) │
            │   │                              │        └───┼──────────────────────────┘
            │ TCM ──── polls every app Traefik API ──────────┘
            └──────────────────────────────────┘
```

1. TCM polls `/api/http/routers`, `/api/http/middlewares` and `/api/entrypoints` of every app Traefik.
2. Each router (minus Traefik internals and your exclusions) becomes a **route** with overridable settings.
3. TCM serves a dynamic configuration at `/provider/config`; the LB Traefik pulls it with the HTTP provider.
   The LB routes by the same rule and forwards to the app Traefik, which routes to the container as usual.

![TCM: sign in, overview, routes, a route, app servers, middlewares, the generated config, settings](docs/screenshots/demo.gif)

*Recorded with made-up data: a demo stack of two app Traefik instances with `whoami` containers on `*.demo.test`.*

<table>
  <tr>
    <td><a href="docs/screenshots/overview.png"><img src="docs/screenshots/overview.png" alt="Overview"></a></td>
    <td><a href="docs/screenshots/routes.png"><img src="docs/screenshots/routes.png" alt="Routes"></a></td>
  </tr>
  <tr>
    <td><a href="docs/screenshots/route.png"><img src="docs/screenshots/route.png" alt="Route"></a></td>
    <td><a href="docs/screenshots/servers.png"><img src="docs/screenshots/servers.png" alt="App servers"></a></td>
  </tr>
  <tr>
    <td><a href="docs/screenshots/config.png"><img src="docs/screenshots/config.png" alt="Generated config"></a></td>
    <td><a href="docs/screenshots/settings.png"><img src="docs/screenshots/settings.png" alt="Settings"></a></td>
  </tr>
</table>

## Features

- **Discovery** of HTTP, TCP and UDP routers per server, with a provider allow-list and router-name exclusion globs. New routers are
  published automatically (per-server switch). Routers that vanish are flagged *missing* and unpublished, but their
  overrides are kept; a setting (global, with a per-server override) can instead disable them or delete them right away.
  If an app server is unreachable, its last known state stays published.
  - HTTP catch-all routers (a ``HostRegexp(`{host:.+}`)`` without a literal `Host()`, or a bare ``PathPrefix(`/`)``,
    typically an app-wide HTTP → HTTPS redirect) are not imported: on the LB they would capture every other route.
- **Manual routes** for services outside Docker: rule builder (hosts + path prefix) or raw rule, one or more upstream URLs.
  TCP and UDP manual routes take `host:port` addresses and LB entry points.
- **TCP/UDP routes and TLS passthrough:**
  - TCP routers whose app router has TLS are passed through by SNI (`tls.passthrough`), so the app keeps
    terminating TLS with its own certificate. They can also be terminated on the LB, or published as plain
    ``HostSNI(`*`)`` on a dedicated entry point.
  - UDP routers become one LB router per entry point.
  - The LB entry point is the one named like the app entry point, else the one on the same port
    (from the LB static configuration), or set per route.
  - Any HTTP route can switch to *passthrough*: the LB forwards TLS by SNI to the app Traefik, which applies
    the full rule and its middlewares.
- **TLS on the LB**, following the app labels automatically. When the app router has `tls` and a
  `tls.certresolver`, the LB router gets TLS with the same resolver, mapped resolver or default resolver. Per route
  you can set `auto | on | off` and a certificate source (`auto | resolver | private CA | default certificate`).
- **HTTP → HTTPS redirect** per route (`auto | on | off`) with a global default. With redirect off, the route is served
  on both HTTP and HTTPS.
- **Upstream selection:**
  - *auto*: TLS routers go to `https://<host>:<port of the app entry point>` (TLS verification off by default).
    Plain routers go to `http://<host>:<port>`.
  - *fixed*: a scheme and port you set per server.
  - per-route URL override.
- **Middlewares:**
  - App middlewares are copied to the LB under namespaced names (`<server>-mw-<name>-<provider>`).
    Each one can be toggled per route, or the route can switch to *replace* mode.
  - Extra LB middlewares can be added per route or globally. They are either defined in TCM or referenced
    as `name@provider` from elsewhere on the LB.
  - Safety rules when copying:
    - Path-rewriting middlewares (`stripPrefix`, `addPrefix`, `replacePath*`) are never copied, because
      the app router still has to match the original path.
    - `errors` is skipped.
    - `chain` members are rewritten recursively.
    - `basicAuth`/`digestAuth` get `removeHeader: false`, so the app Traefik can authenticate too.
- **Resolvers:**
  - Declared manually, or detected from the LB static config (`TCM_TRAEFIK_STATIC_CONFIG`, YAML or TOML), with their
    ACME challenge, e-mail and the number of routes using each. See [Certificate resolvers](#certificate-resolvers).
  - Supports a default resolver and an app→LB resolver name mapping.
- **Private CA:**
  - Generate one or import your own.
  - Leaf certificates are issued on demand for the hosts in the route rule and renewed 30 days before expiry.
  - They are delivered inline through `tls.certificates`; no static config or files are needed.
  - Each certificate shows the routes serving it. Unused ones (route deleted, host or certificate mode changed) can be
    deleted one by one or together. The CA can be deleted once no route and not the default certificate mode use it.
- **Multi-user:** `admin`, `editor` and `viewer` roles, bcrypt passwords and server-side sessions. Logins are rate-limited
  and state-changing requests are CSRF-protected. The first admin is created with a one-time setup token.
- **Logging:**
  - Separate application and access logs, each written to `stdout`, `file`, `combined` or `none`.
  - Format is `text` or `json`.
  - `SIGHUP` reopens log files for logrotate.
- **API for automation:** everything the UI does is available under `/api/v1` with personal API tokens,
  name-addressed idempotent `PUT`s and an OpenAPI description, for scripts, Ansible, Terraform and agents.
- **UI**: plain ES modules (Preact + htm, vendored), embedded with `go:embed`, no build step. i18n via JSON dictionaries.

## Download

Binaries for Linux and macOS (amd64, arm64) are on the
[releases page](https://github.com/master2sid2/tcm/releases), with `SHA256SUMS`.
Or install with Go 1.26+:

```sh
go install github.com/master2sid2/tcm/cmd/tcm@latest
```

## Quick start

```sh
make build
./bin/tcm -data-dir ./data            # UI on http://localhost:8080
```

On first start the log prints a **setup token** (also stored in `./data/setup-token`). Open the UI and create
the admin with it. Then:

1. **App servers → Add server.** Set the app Traefik API URL, e.g. `http://10.0.0.5:8080`, then *Test connection*.
2. **Settings** shows the snippet to add to the LB Traefik static configuration:

   ```yaml
   providers:
     http:
       endpoint: "http://tcm:8080/provider/config"
       pollInterval: "5s"
       headers:
         X-TCM-Token: "<provider token>"
   ```
3. Check **Generated config** and **Routes**.

The [deploy/](deploy) folder has compose examples for the LB host and for an app server.

### Lost password

```sh
tcm reset-password <username>                                     # same flags/TCM_* env as the server
docker compose exec tcm /usr/local/bin/tcm reset-password admin   # inside the container
```

The command prints a new random password, re-enables the account and signs out its sessions.
It works while the server is running.

### Docker

```sh
docker build -t tcm:latest .
docker run -d -p 8080:8080 -v tcm-data:/data -e TCM_PROVIDER_TOKEN=... tcm:latest
```

## Polling and state

- **Polling:** a scheduler wakes up every second and syncs each enabled server whose interval has elapsed since its last
  attempt. One server is never polled twice at the same time.
  - The interval is chosen in this order: the server's own interval (server form), the global default
    (Settings → Discovery & polling), then `TCM_POLL_INTERVAL` (30s).
  - *Sync* on a server card and *Sync all servers* on the overview poll immediately.
  - Server cards show the interval, the next poll and how long the last one took.
- **State:** everything lives in one SQLite file, `<data-dir>/tcm.db`. To back it up, copy the data directory or volume.
  The database holds:
  - users and sessions;
  - settings, the provider token and the CA key pair;
  - app servers with their last sync result (version, entry points, error, duration);
  - routes and your overrides;
  - middlewares discovered on app servers (replaced on every successful sync) and your LB middlewares;
  - issued certificates.

  The Traefik configuration itself is not stored: it is generated from this state on every pull by the LB.
  Settings → *System & state* shows the paths and the values that come from the environment.

## API

Everything the UI does goes through a JSON API under `/api/v1`, described by
`/api/v1/openapi.json` (OpenAPI 3.1). The *API* page in the UI has the endpoint list and
copy-paste examples for curl, Ansible and Terraform.

- **Tokens.** Create one per tool on the *API* page and send it as `Authorization: Bearer tcm_…`.
  A token acts as its owner, capped at the role chosen for it, and can expire. Only its SHA-256 is
  stored. Tokens need no CSRF header, cannot create tokens or change passwords, and stop working
  when the owner is disabled or deleted.
- **Names instead of IDs.** Servers, manual routes, LB middlewares and users can be addressed by name:
  `/servers/app-01`. Discovered routes are found with `GET /routes?server=app-01&name=whoami`.
- **Idempotent writes.** `PUT /servers/app-01` creates the server if it does not exist (`201`) and
  updates it otherwise (`200`). Absent fields keep their value, so partial bodies are fine.
  `PATCH` is an alias of `PUT`.

```sh
export TCM=https://tcm.example.com/api/v1 TCM_TOKEN=tcm_...
curl -X PUT -H "Authorization: Bearer $TCM_TOKEN" -d '{"apiUrl": "http://10.0.0.5:8080"}' $TCM/servers/app-01
curl -X PUT -H "Authorization: Bearer $TCM_TOKEN" \
  -d '{"rule": "Host(`nas.lan`)", "upstreams": ["http://10.0.0.9:5000"]}' $TCM/routes/nas
```

```yaml
# Ansible: register every app server
- ansible.builtin.uri:
    url: "{{ tcm_url }}/api/v1/servers/{{ inventory_hostname }}"
    method: PUT
    headers: { Authorization: "Bearer {{ tcm_token }}" }
    body_format: json
    body: { apiUrl: "http://{{ ansible_host }}:8080" }
    status_code: [200, 201]
  delegate_to: localhost
```

The unversioned `/api/...` paths of 0.1 still work as aliases.

## Configuration

Every flag can be set as an environment variable: `TCM_` + upper-cased name with `-` → `_`.

| Flag | Default | Description |
|---|---|---|
| `-listen` | `:8080` | HTTP listen address |
| `-data-dir` | `./data` | Database and log directory |
| `-db` | `<data-dir>/tcm.db` | SQLite database |
| `-base-url` | | Public UI URL (used in snippets) |
| `-secure-cookies` | `false` | Mark session cookies `Secure` (enable behind HTTPS) |
| `-session-ttl` | `168h` | Session lifetime |
| `-setup-token` | random | Fixed setup token for the first admin |
| `-provider-token` | random (in DB) | Fixed token for `/provider/config`; disables rotation in the UI |
| `-poll-interval` | `30s` | App server polling interval |
| `-poll-timeout` | `10s` | Timeout per Traefik API request |
| `-traefik-static-config` | | LB static config (YAML/TOML) to detect resolvers and entry points |
| `-trust-proxy-headers` | `true` | Use `X-Forwarded-For` / `X-Real-Ip` for client IPs |
| `-log-app-output` | `stdout` | `stdout`, `file`, `combined`, `none` |
| `-log-app-file` | `<data-dir>/logs/app.log` | |
| `-log-app-format` | `text` | `text`, `json` |
| `-log-app-level` | `info` | `debug`, `info`, `warn`, `error` |
| `-log-access-output` | `stdout` | `stdout`, `file`, `combined`, `none` |
| `-log-access-file` | `<data-dir>/logs/access.log` | |
| `-log-access-format` | `text` | `text`, `json` |

The provider endpoint accepts the token as `X-TCM-Token`, `Authorization: Bearer …` or `?token=…`.

## Generation rules

| Situation | LB result |
|---|---|
| Router, TLS on | `<server>-<router>-<provider>` on the HTTPS entry point (+ `-redirect` router on HTTP, or `-http` router when redirect is off) |
| Router, TLS off | One router on the HTTP entry point |
| Certificate *auto* | App resolver → mapping → same name if known → default resolver → default certificate |
| No app resolver | Global *default for routes without an app resolver*: default cert, resolver or private CA |
| Service | `loadBalancer` to the upstream with `passHostHeader: true` and `tcm-skipverify` transport for HTTPS upstreams |
| HTTP router, TLS *passthrough* | TCP router ``HostSNI(`host`)`` with `tls.passthrough` on the HTTPS entry point to the app TLS port (+ HTTP redirect router) |
| TCP router, app TLS | TCP router with `tls.passthrough` on the matching LB entry point, to `<host>:<port of the app entry point>` |
| TCP router, no TLS | ``HostSNI(`*`)`` on the matching LB entry point (never on the HTTP/HTTPS entry points) |
| UDP router | UDP router on the matching LB entry point; one route per entry point |

Disabled routes, missing routers, disabled servers and routes with errors are left out. The reason is shown in the UI.

## Certificate resolvers

A resolver is an ACME client (Let's Encrypt or another ACME CA) of the **LB Traefik**. It lives in the LB static
configuration, so TCM cannot create or change it; it only refers to resolvers by name:

1. Declare the resolver in the LB `traefik.yml` and restart the LB:

   ```yaml
   certificatesResolvers:
     letsencrypt:
       acme:
         email: admin@example.com
         storage: /letsencrypt/acme.json   # keep it on a volume
         httpChallenge:
           entryPoint: web                 # port 80 must reach the LB from the Internet
     letsencrypt-dns:                      # DNS-01: wildcards, hosts not reachable from outside
       acme:
         email: admin@example.com
         storage: /letsencrypt/acme-dns.json
         dnsChallenge:
           provider: cloudflare            # credentials in the LB environment, e.g. CF_DNS_API_TOKEN
   ```

2. Make TCM aware of it: mount the same file read-only and set `TCM_TRAEFIK_STATIC_CONFIG` (resolvers and entry points
   are then detected), or type the names under *Settings → Certificates*.
3. Choose who uses it: routes in certificate mode *auto* follow the app label `tls.certresolver` (through the mapping or
   the default resolver), the global *default for routes without an app resolver* can be *resolver*, and any route can
   pick a resolver explicitly.

For those routes TCM writes `tls.certResolver` (and the app `tls.domains`) into the generated router. The LB Traefik
then obtains the certificate for the route hosts, stores it in `acme.json` and renews it by itself. A resolver name
that is used but not declared on the LB is flagged in the UI: Traefik would serve its default certificate instead.

## Notes

- **ACME on the app servers:** when the LB terminates TLS, HTTP-01 challenges of the app Traefik for the same domains
  never reach it. Let the LB own the certificates. On the app side use `tls=true` without a resolver, or a DNS challenge.
  TCM still reads `tls.certresolver` from the labels to choose the LB resolver.
- **App API exposure:** the app Traefik API exposes your routing. Restrict it to the LB host, or put it behind basic
  auth/bearer (both are supported per server).
- **TCP/UDP entry points:** dynamic configuration cannot open ports. Declare the entry points (e.g. `postgres: ":5432"`,
  `dns: ":53/udp"`) in the LB static configuration; with `-traefik-static-config` TCM matches them by name and port.
  On an entry point shared with HTTP routers, Traefik evaluates TCP routers first, so passthrough by SNI works on
  `websecure`.
- **Adding a UI language:**
  1. Copy `web/static/i18n/en.json` to `<code>.json` and translate it.
  2. Register the language in `LANGUAGES` in `web/static/js/i18n.js`.

## Development

```sh
make test    # unit tests (generator, discovery, CA, static config)
make vet
```

Layout:

- `cmd/tcm`: entry point.
- `internal/store`: SQLite through a pure-Go driver.
- `internal/traefik`: API client.
- `internal/discovery`: poller.
- `internal/generator`: dynamic-config builder.
- `internal/certs`: CA.
- `internal/api`: HTTP/JSON API, auth and provider endpoint.
- `web/static`: UI.

## License

[MIT](LICENSE). The embedded UI bundles [Preact](https://preactjs.com) (MIT,
[license](web/static/vendor/LICENSE-preact.txt)) and [htm](https://github.com/developit/htm) (Apache-2.0,
[license](web/static/vendor/LICENSE-htm.txt)), and the fonts Chakra Petch, IBM Plex Sans and JetBrains Mono
(SIL Open Font License 1.1).
