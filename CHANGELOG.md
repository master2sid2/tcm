# Changelog

All notable changes to this project are documented here. Versions follow
[semantic versioning](https://semver.org).

## [Unreleased]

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

### Changed

- `PUT` requests merge the body onto the current object: absent fields keep their value (or the
  default on create) instead of being reset. Present lists and maps replace the stored value.
- `GET /api/v1/routes/{ref}` returns the route object with `plan` and `warnings` fields instead of
  a `{route, plan, warnings}` wrapper.
- Names of servers, manual routes, middlewares and users cannot be plain numbers (they would be
  ambiguous with IDs).
- The unversioned `/api/...` paths of 0.1 remain as aliases of `/api/v1/...`.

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
