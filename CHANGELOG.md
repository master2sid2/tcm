# Changelog

All notable changes to this project are documented here. Versions follow
[semantic versioning](https://semver.org).

## [v0.3.0] - 2026-12-18

### Added

- **Vanished routes setting.** What happens to a discovered route whose router disappears from the app
  Traefik: *keep* it flagged as missing (as before), *disable* it so it returns unpublished, or *delete*
  it with its overrides. Global in the settings, with a per-server override (`missingAction`).
- **Private CA deletion.** The CA can be deleted (with its certificates) once no route uses it and it is
  not the default certificate mode; the UI and `GET /ca` list what still relies on it.
- Issued certificates show the routes serving them. Unused ones can be deleted individually or with
  *Delete unused* (`POST /certs/purge-unused`).
- Route list pagination: 10, 25, 50 (default) or 100 per page, remembered in the browser.
- Hosts of HTTP routes in the route list are links that open the site in a new tab; the rest of the row
  still opens the route settings.
- *Settings → Certificates* explains where resolvers come from, lists the detected ones with their ACME
  challenge, e-mail and number of routes, warns about used but undeclared resolvers and shows an example
  static configuration. The route search also matches the resolver name.

### Fixed

- HTTP catch-all routers of app servers (e.g. `http-catchall@docker` with ``HostRegexp(`{host:.+}`)``,
  usually an app-wide HTTPS redirect) are no longer imported. Already imported ones become missing on the
  next sync.
- In the topology, an app server opens the route list filtered to that server, like *manual routes*
  does, instead of the server list.
- The polling line of a server card no longer breaks inside words.

## [v0.2.1] - 2026-12-08

### Added

- Password fields warn when Caps Lock is on or the keyboard layout is not Latin, and have a
  show/hide button.

### Fixed

- The connection test of a server no longer reports UDP routers, or TCP `HostSNI(*)` routers on
  different entry points, as duplicates of each other. It shows the protocol and TLS passthrough
  of each router.

## [v0.2.0] - 2026-12-07

### Added

- **API for automation.** Personal API tokens (`Authorization: Bearer tcm_…`) with a role cap and
  optional expiry, managed on the new *API* page. Tokens need no CSRF header and cannot manage
  passwords or tokens. The token owner and token name appear in the access log.
- Versioned API under `/api/v1` with an OpenAPI 3.1 description at `/api/v1/openapi.json`, plus
  quick-start snippets (curl, Ansible, Terraform) and an endpoint reference in the UI.
- Servers, manual routes, LB middlewares and users can be addressed by name as well as ID.
  `PUT` on a name creates or updates the object, so automation is idempotent. `PATCH` is accepted
  as an alias.
- `GET /api/v1/routes` filters: `server`, `source`, `name`.
- Manual routes can reference their server by name (`server`).
- **TCP and UDP routes.** TCP and UDP routers of app servers are discovered and published next to HTTP ones.
  TLS of TCP routers is passed through by SNI by default (or terminated on the LB, or plain `HostSNI(*)`).
  LB entry points are matched to app entry points by name, then by port, or set per route (`lbEntryPoints`).
  Manual TCP and UDP routes take `host:port` upstreams.
- **TLS passthrough for HTTP routes** (`tlsMode: passthrough`): the LB routes the TLS stream by SNI to the
  app Traefik, which terminates TLS with its own certificate.
- TCP middlewares of app routers are copied to the LB (`inherit` mode).
- `GET /api/v1/routes` filter `protocol`, and a protocol filter on the Routes page.

### Changed

- `PUT` requests merge the body onto the current object: absent fields keep their value (or the
  default on create) instead of being reset. Present lists and maps replace the stored value.
- `GET /api/v1/routes/{ref}` returns the route object with `plan` and `warnings` fields instead of
  a `{route, plan, warnings}` wrapper.
- Names of servers, manual routes, middlewares and users cannot be plain numbers (they would be
  ambiguous with IDs).
- The unversioned `/api/...` paths of 0.1 remain as aliases of `/api/v1/...`.
- The Docker image is cross-compiled on the build platform, so multi-arch builds no longer run Go under emulation.

### Fixed

- Grids no longer overflow the viewport on narrow screens when they contain wide content.

## [v0.1.0] - 2026-11-25

First release.

- Discovery of HTTP routers, middlewares and entry points from the Traefik API of every app server,
  with provider allow-lists, router exclusions, auto-publishing and a "missing" state for routers
  that vanish.
- Dynamic configuration for the LB Traefik through its HTTP provider (`/provider/config`, token
  protected): routes, TLS that follows the app labels, HTTP → HTTPS redirects, upstream selection,
  copied and LB-side middlewares.
- Manual routes for services outside Docker.
- Resolvers declared by hand or read from the LB static configuration; a private CA that issues
  and renews leaf certificates on demand.
- Detection of duplicate servers and conflicting routes.
- Users with admin, editor and viewer roles, rate-limited logins, CSRF protection, one-time setup
  token.
- Separate application and access logs (stdout, file, both or none; text or JSON; reopened on
  SIGHUP).
- Single static binary with the embedded UI; Docker image and example compose files.
