package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"time"
)

const routeCols = `id, server_id, source, source_name, name, enabled, missing, app_status, rule, rule_syntax, rule_override,
	priority, app_entrypoints, app_tls, app_middlewares, app_service, tls_mode, cert_mode, cert_resolver, redirect, mw_mode,
	mw_disabled, mw_extra, upstreams, pass_host_header, notes, created_at, updated_at, last_seen_at, protocol, lb_entrypoints`

func scanRoute(row interface{ Scan(...any) error }) (*Route, error) {
	var r Route
	var serverID sql.NullInt64
	var eps, appTLS, appMws, mwDis, mwExtra, ups, lbEps string
	var lastSeen sql.NullTime
	err := row.Scan(&r.ID, &serverID, &r.Source, &r.SourceName, &r.Name, &r.Enabled, &r.Missing, &r.AppStatus, &r.Rule,
		&r.RuleSyntax, &r.RuleOverride, &r.Priority, &eps, &appTLS, &appMws, &r.AppService, &r.TLSMode, &r.CertMode,
		&r.CertResolver, &r.Redirect, &r.MwMode, &mwDis, &mwExtra, &ups, &r.PassHostHeader, &r.Notes, &r.CreatedAt,
		&r.UpdatedAt, &lastSeen, &r.Protocol, &lbEps)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if serverID.Valid {
		id := serverID.Int64
		r.ServerID = &id
	}
	r.AppEntryPoints = nonNil(fromJSON[[]string](eps))
	r.AppTLS = fromJSON[*AppTLS](appTLS)
	r.AppMiddlewares = nonNil(fromJSON[[]string](appMws))
	r.MwDisabled = nonNil(fromJSON[[]string](mwDis))
	r.MwExtra = nonNil(fromJSON[[]string](mwExtra))
	r.Upstreams = nonNil(fromJSON[[]string](ups))
	r.LBEntryPoints = nonNil(fromJSON[[]string](lbEps))
	r.LastSeenAt = nullTime(lastSeen)
	return &r, nil
}

// ListRoutes returns all routes.
func (s *Store) ListRoutes(ctx context.Context) ([]*Route, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+routeCols+` FROM routes ORDER BY server_id IS NULL, server_id, protocol, source_name, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Route
	for rows.Next() {
		r, err := scanRoute(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRoute returns a route by ID.
func (s *Store) GetRoute(ctx context.Context, id int64) (*Route, error) {
	return scanRoute(s.db.QueryRowContext(ctx, `SELECT `+routeCols+` FROM routes WHERE id = ?`, id))
}

// GetManualRouteByName returns a manual route by name.
func (s *Store) GetManualRouteByName(ctx context.Context, name string) (*Route, error) {
	return scanRoute(s.db.QueryRowContext(ctx, `SELECT `+routeCols+` FROM routes WHERE source = ? AND name = ?`, SourceManual, name))
}

// CreateManualRoute inserts a manual route.
func (s *Store) CreateManualRoute(ctx context.Context, r *Route) error {
	t := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO routes (server_id, source, protocol, name, enabled, rule, priority, tls_mode, cert_mode,
		cert_resolver, redirect, mw_mode, mw_extra, upstreams, lb_entrypoints, pass_host_header, notes, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ServerID, SourceManual, cmp.Or(r.Protocol, ProtoHTTP), r.Name, b2i(r.Enabled), r.Rule, r.Priority, r.TLSMode, r.CertMode, r.CertResolver,
		r.Redirect, MwReplace, toJSON(nonNil(r.MwExtra)), toJSON(nonNil(r.Upstreams)), toJSON(nonNil(r.LBEntryPoints)),
		b2i(r.PassHostHeader), r.Notes, t, t)
	if err != nil {
		return wrapWriteErr(err)
	}
	r.ID, _ = res.LastInsertId()
	return nil
}

// UpdateRoute stores user-editable route fields. Discovered fields (app_*) are untouched.
func (s *Store) UpdateRoute(ctx context.Context, r *Route) error {
	return affected(s.db.ExecContext(ctx, `UPDATE routes SET server_id = ?, name = ?, enabled = ?, rule = CASE WHEN source = ? THEN ? ELSE rule END,
		rule_override = ?, priority = CASE WHEN source = ? THEN ? ELSE priority END, tls_mode = ?, cert_mode = ?, cert_resolver = ?,
		redirect = ?, mw_mode = ?, mw_disabled = ?, mw_extra = ?, upstreams = ?, lb_entrypoints = ?, pass_host_header = ?, notes = ?,
		updated_at = ? WHERE id = ?`,
		r.ServerID, r.Name, b2i(r.Enabled), SourceManual, r.Rule, r.RuleOverride, SourceManual, r.Priority, r.TLSMode, r.CertMode,
		r.CertResolver, r.Redirect, r.MwMode, toJSON(nonNil(r.MwDisabled)), toJSON(nonNil(r.MwExtra)), toJSON(nonNil(r.Upstreams)),
		toJSON(nonNil(r.LBEntryPoints)), b2i(r.PassHostHeader), r.Notes, now(), r.ID))
}

// SetRoutesEnabled toggles publication of several routes at once.
func (s *Store) SetRoutesEnabled(ctx context.Context, ids []int64, enabled bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	t := now()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `UPDATE routes SET enabled = ?, updated_at = ? WHERE id = ?`, b2i(enabled), t, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DeleteRoute removes a route.
func (s *Store) DeleteRoute(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM routes WHERE id = ?`, id))
}

// DeleteMissingRoutes removes all routes flagged as missing.
func (s *Store) DeleteMissingRoutes(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM routes WHERE missing = 1`)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// --- LB middlewares ---------------------------------------------------------------

const mwCols = `id, name, type, config, description, created_at, updated_at`

func scanMiddleware(row interface{ Scan(...any) error }) (*Middleware, error) {
	var m Middleware
	var cfg string
	if err := row.Scan(&m.ID, &m.Name, &m.Type, &cfg, &m.Description, &m.CreatedAt, &m.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	m.Config = fromJSON[map[string]any](cfg)
	if m.Config == nil {
		m.Config = map[string]any{}
	}
	return &m, nil
}

// ListMiddlewares returns all LB-side middlewares.
func (s *Store) ListMiddlewares(ctx context.Context) ([]*Middleware, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+mwCols+` FROM middlewares ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Middleware
	for rows.Next() {
		m, err := scanMiddleware(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetMiddleware returns a middleware by ID.
func (s *Store) GetMiddleware(ctx context.Context, id int64) (*Middleware, error) {
	return scanMiddleware(s.db.QueryRowContext(ctx, `SELECT `+mwCols+` FROM middlewares WHERE id = ?`, id))
}

// GetMiddlewareByName returns a middleware by name.
func (s *Store) GetMiddlewareByName(ctx context.Context, name string) (*Middleware, error) {
	return scanMiddleware(s.db.QueryRowContext(ctx, `SELECT `+mwCols+` FROM middlewares WHERE name = ?`, name))
}

// CreateMiddleware inserts a middleware.
func (s *Store) CreateMiddleware(ctx context.Context, m *Middleware) error {
	t := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO middlewares (name, type, config, description, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		m.Name, m.Type, toJSON(m.Config), m.Description, t, t)
	if err != nil {
		return wrapWriteErr(err)
	}
	m.ID, _ = res.LastInsertId()
	return nil
}

// UpdateMiddleware stores a middleware.
func (s *Store) UpdateMiddleware(ctx context.Context, m *Middleware) error {
	return affected(s.db.ExecContext(ctx, `UPDATE middlewares SET name = ?, type = ?, config = ?, description = ?, updated_at = ? WHERE id = ?`,
		m.Name, m.Type, toJSON(m.Config), m.Description, now(), m.ID))
}

// DeleteMiddleware removes a middleware.
func (s *Store) DeleteMiddleware(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM middlewares WHERE id = ?`, id))
}

// --- certificates --------------------------------------------------------------------

const certCols = `id, domains, cert_pem, key_pem, not_before, not_after, created_at`

func scanCert(row interface{ Scan(...any) error }) (*Certificate, error) {
	var c Certificate
	if err := row.Scan(&c.ID, &c.Domains, &c.CertPEM, &c.KeyPEM, &c.NotBefore, &c.NotAfter, &c.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &c, nil
}

// ListCertificates returns all issued certificates.
func (s *Store) ListCertificates(ctx context.Context) ([]*Certificate, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+certCols+` FROM certificates ORDER BY domains`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Certificate
	for rows.Next() {
		c, err := scanCert(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpsertCertificate stores a certificate keyed by its domain set.
func (s *Store) UpsertCertificate(ctx context.Context, c *Certificate) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO certificates (domains, cert_pem, key_pem, not_before, not_after, created_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(domains) DO UPDATE SET cert_pem = excluded.cert_pem, key_pem = excluded.key_pem,
		not_before = excluded.not_before, not_after = excluded.not_after, created_at = excluded.created_at`,
		c.Domains, c.CertPEM, c.KeyPEM, c.NotBefore.UTC().Truncate(time.Second), c.NotAfter.UTC().Truncate(time.Second), now())
	return err
}

// DeleteCertificate removes a certificate.
func (s *Store) DeleteCertificate(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM certificates WHERE id = ?`, id))
}

// DeleteAllCertificates removes every issued certificate (used when the CA changes).
func (s *Store) DeleteAllCertificates(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM certificates`)
	return err
}
