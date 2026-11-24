# Changelog

All notable changes to this project are documented here. Versions follow
[semantic versioning](https://semver.org).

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
