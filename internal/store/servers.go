package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

func jsonUnmarshal(s string, dst any) error { return json.Unmarshal([]byte(s), dst) }

const serverCols = `id, name, slug, api_url, auth_type, auth_username, auth_password, auth_token, api_skip_verify,
	upstream_host, upstream_mode, upstream_scheme, upstream_port, upstream_verify, auto_publish, providers, exclude,
	enabled, notes, created_at, updated_at, last_sync_at, last_ok_at, last_error, traefik_version, entrypoints,
	poll_interval, last_duration_ms, instance_id, missing_action`

func scanServer(row interface{ Scan(...any) error }) (*Server, error) {
	var sv Server
	var providers, exclude, eps string
	var lastSync, lastOK sql.NullTime
	err := row.Scan(&sv.ID, &sv.Name, &sv.Slug, &sv.APIURL, &sv.AuthType, &sv.AuthUsername, &sv.AuthPassword, &sv.AuthToken,
		&sv.APISkipVerify, &sv.UpstreamHost, &sv.UpstreamMode, &sv.UpstreamScheme, &sv.UpstreamPort, &sv.UpstreamVerify,
		&sv.AutoPublish, &providers, &exclude, &sv.Enabled, &sv.Notes, &sv.CreatedAt, &sv.UpdatedAt, &lastSync, &lastOK,
		&sv.LastError, &sv.TraefikVersion, &eps, &sv.PollInterval, &sv.LastDurationMs, &sv.InstanceID, &sv.MissingAction)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	sv.Providers = fromJSON[[]string](providers)
	sv.Exclude = fromJSON[[]string](exclude)
	sv.EntryPoints = fromJSON[[]EntryPoint](eps)
	sv.LastSyncAt = nullTime(lastSync)
	sv.LastOKAt = nullTime(lastOK)
	return &sv, nil
}

// ListServers returns all servers ordered by name.
func (s *Store) ListServers(ctx context.Context) ([]*Server, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+serverCols+` FROM servers ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Server
	for rows.Next() {
		sv, err := scanServer(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sv)
	}
	return out, rows.Err()
}

// GetServer returns a server by ID.
func (s *Store) GetServer(ctx context.Context, id int64) (*Server, error) {
	return scanServer(s.db.QueryRowContext(ctx, `SELECT `+serverCols+` FROM servers WHERE id = ?`, id))
}

// GetServerByName returns a server by name (case-insensitive).
func (s *Store) GetServerByName(ctx context.Context, name string) (*Server, error) {
	return scanServer(s.db.QueryRowContext(ctx, `SELECT `+serverCols+` FROM servers WHERE name = ?`, name))
}

// CreateServer inserts a server.
func (s *Store) CreateServer(ctx context.Context, sv *Server) error {
	t := now()
	res, err := s.db.ExecContext(ctx, `INSERT INTO servers (name, slug, api_url, auth_type, auth_username, auth_password,
		auth_token, api_skip_verify, upstream_host, upstream_mode, upstream_scheme, upstream_port, upstream_verify,
		auto_publish, providers, exclude, enabled, notes, created_at, updated_at, poll_interval, missing_action)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sv.Name, sv.Slug, sv.APIURL, sv.AuthType, sv.AuthUsername, sv.AuthPassword, sv.AuthToken, b2i(sv.APISkipVerify),
		sv.UpstreamHost, sv.UpstreamMode, sv.UpstreamScheme, sv.UpstreamPort, b2i(sv.UpstreamVerify), b2i(sv.AutoPublish),
		toJSON(nonNil(sv.Providers)), toJSON(nonNil(sv.Exclude)), b2i(sv.Enabled), sv.Notes, t, t, sv.PollInterval, sv.MissingAction)
	if err != nil {
		return wrapWriteErr(err)
	}
	sv.ID, _ = res.LastInsertId()
	sv.CreatedAt, sv.UpdatedAt = t, t
	return nil
}

// UpdateServer stores the user-editable fields of a server.
func (s *Store) UpdateServer(ctx context.Context, sv *Server) error {
	return affected(s.db.ExecContext(ctx, `UPDATE servers SET name = ?, slug = ?, api_url = ?, auth_type = ?,
		auth_username = ?, auth_password = ?, auth_token = ?, api_skip_verify = ?, upstream_host = ?, upstream_mode = ?,
		upstream_scheme = ?, upstream_port = ?, upstream_verify = ?, auto_publish = ?, providers = ?, exclude = ?,
		enabled = ?, notes = ?, poll_interval = ?, missing_action = ?, updated_at = ? WHERE id = ?`,
		sv.Name, sv.Slug, sv.APIURL, sv.AuthType, sv.AuthUsername, sv.AuthPassword, sv.AuthToken, b2i(sv.APISkipVerify),
		sv.UpstreamHost, sv.UpstreamMode, sv.UpstreamScheme, sv.UpstreamPort, b2i(sv.UpstreamVerify), b2i(sv.AutoPublish),
		toJSON(nonNil(sv.Providers)), toJSON(nonNil(sv.Exclude)), b2i(sv.Enabled), sv.Notes, sv.PollInterval, sv.MissingAction, now(), sv.ID))
}

// DeleteServer removes a server with its discovered routes and middlewares.
func (s *Store) DeleteServer(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM servers WHERE id = ?`, id))
}

// SetServerError records a failed sync.
func (s *Store) SetServerError(ctx context.Context, id int64, msg string, durMs int) error {
	_, err := s.db.ExecContext(ctx, `UPDATE servers SET last_sync_at = ?, last_error = ?, last_duration_ms = ? WHERE id = ?`, now(), msg, durMs, id)
	return err
}

// SyncResult is the outcome of a successful poll of an app Traefik.
type SyncResult struct {
	DurationMs  int
	InstanceID  string
	Version     string
	EntryPoints []EntryPoint
	Routes      []*Route // discovered routes (only app_* and rule fields are meaningful)
	Middlewares []*DiscoveredMiddleware
	// MissingAction is applied to routes absent from Routes (MissingKeep when empty).
	MissingAction string
}

// SyncStats summarizes what ApplySync changed.
type SyncStats struct {
	Added   int `json:"added"`
	Updated int `json:"updated"`
	Missing int `json:"missing"`
	// Deleted counts vanished routes removed because of the "delete" missing action.
	Deleted int `json:"deleted"`
}

// ApplySync stores a successful poll atomically: upserts discovered routes, flags vanished
// ones as missing (keeping user overrides), and replaces the discovered middlewares.
func (s *Store) ApplySync(ctx context.Context, sv *Server, res *SyncResult) (SyncStats, error) {
	var st SyncStats
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return st, err
	}
	defer func() { _ = tx.Rollback() }()
	t := now()

	// Routers are identified by protocol and name: HTTP, TCP and UDP names are separate namespaces.
	key := func(protocol, name string) string { return cmp.Or(protocol, ProtoHTTP) + "/" + name }
	existing := map[string]int64{}
	rows, err := tx.QueryContext(ctx, `SELECT id, protocol, source_name FROM routes WHERE server_id = ? AND source = ?`, sv.ID, SourceDiscovered)
	if err != nil {
		return st, err
	}
	for rows.Next() {
		var id int64
		var protocol, name string
		if err := rows.Scan(&id, &protocol, &name); err != nil {
			rows.Close()
			return st, err
		}
		existing[key(protocol, name)] = id
	}
	rows.Close()

	seen := map[string]bool{}
	for _, r := range res.Routes {
		k := key(r.Protocol, r.SourceName)
		seen[k] = true
		appTLS := toJSON(r.AppTLS)
		if id, ok := existing[k]; ok {
			var changed int
			err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM routes WHERE id = ? AND (rule <> ? OR rule_syntax <> ? OR priority <> ?
				OR app_entrypoints <> ? OR app_tls <> ? OR app_middlewares <> ? OR app_service <> ? OR app_status <> ? OR missing <> 0)`,
				id, r.Rule, r.RuleSyntax, r.Priority, toJSON(nonNil(r.AppEntryPoints)), appTLS, toJSON(nonNil(r.AppMiddlewares)),
				r.AppService, r.AppStatus).Scan(&changed)
			if err != nil {
				return st, err
			}
			if changed > 0 {
				st.Updated++
			}
			_, err = tx.ExecContext(ctx, `UPDATE routes SET rule = ?, rule_syntax = ?, priority = ?, app_entrypoints = ?, app_tls = ?,
				app_middlewares = ?, app_service = ?, app_status = ?, missing = 0, last_seen_at = ?,
				updated_at = CASE WHEN ? > 0 THEN ? ELSE updated_at END WHERE id = ?`,
				r.Rule, r.RuleSyntax, r.Priority, toJSON(nonNil(r.AppEntryPoints)), appTLS, toJSON(nonNil(r.AppMiddlewares)),
				r.AppService, r.AppStatus, t, changed, t, id)
			if err != nil {
				return st, err
			}
			continue
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO routes (server_id, source, protocol, source_name, enabled, app_status, rule, rule_syntax,
			priority, app_entrypoints, app_tls, app_middlewares, app_service, created_at, updated_at, last_seen_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			sv.ID, SourceDiscovered, cmp.Or(r.Protocol, ProtoHTTP), r.SourceName, b2i(sv.AutoPublish), r.AppStatus, r.Rule, r.RuleSyntax, r.Priority,
			toJSON(nonNil(r.AppEntryPoints)), appTLS, toJSON(nonNil(r.AppMiddlewares)), r.AppService, t, t, t)
		if err != nil {
			return st, err
		}
		st.Added++
	}
	for k, id := range existing {
		if seen[k] {
			continue
		}
		q := `UPDATE routes SET missing = 1, updated_at = ? WHERE id = ? AND missing = 0`
		args := []any{t, id}
		switch res.MissingAction {
		case MissingDelete:
			q, args = `DELETE FROM routes WHERE id = ?`, []any{id}
		case MissingDisable:
			// Disabled only when it vanishes: a missing route enabled again by hand stays enabled.
			q = `UPDATE routes SET missing = 1, enabled = 0, updated_at = ? WHERE id = ? AND missing = 0`
		}
		r, err := tx.ExecContext(ctx, q, args...)
		if err != nil {
			return st, err
		}
		if n, _ := r.RowsAffected(); n > 0 {
			if res.MissingAction == MissingDelete {
				st.Deleted++
			} else {
				st.Missing++
			}
		}
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM discovered_middlewares WHERE server_id = ?`, sv.ID); err != nil {
		return st, err
	}
	for _, m := range res.Middlewares {
		if _, err := tx.ExecContext(ctx, `INSERT INTO discovered_middlewares (server_id, protocol, name, type, config) VALUES (?, ?, ?, ?, ?)`,
			sv.ID, cmp.Or(m.Protocol, ProtoHTTP), m.Name, m.Type, toJSON(m.Config)); err != nil {
			return st, err
		}
	}

	if _, err := tx.ExecContext(ctx, `UPDATE servers SET last_sync_at = ?, last_ok_at = ?, last_error = '', traefik_version = ?,
		entrypoints = ?, last_duration_ms = ?, instance_id = ? WHERE id = ?`, t, t, res.Version, toJSON(nonNil(res.EntryPoints)),
		res.DurationMs, res.InstanceID, sv.ID); err != nil {
		return st, err
	}
	return st, tx.Commit()
}

// ServerByInstance returns another server already known to run the given Traefik instance.
func (s *Store) ServerByInstance(ctx context.Context, instanceID string, excludeID int64) (*Server, error) {
	if instanceID == "" {
		return nil, ErrNotFound
	}
	return scanServer(s.db.QueryRowContext(ctx, `SELECT `+serverCols+` FROM servers WHERE instance_id = ? AND id <> ? ORDER BY id LIMIT 1`,
		instanceID, excludeID))
}

// ListDiscoveredMiddlewares returns discovered middlewares (all servers when serverID is 0).
func (s *Store) ListDiscoveredMiddlewares(ctx context.Context, serverID int64) ([]*DiscoveredMiddleware, error) {
	q := `SELECT server_id, protocol, name, type, config FROM discovered_middlewares`
	var args []any
	if serverID > 0 {
		q += ` WHERE server_id = ?`
		args = append(args, serverID)
	}
	rows, err := s.db.QueryContext(ctx, q+` ORDER BY server_id, protocol, name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*DiscoveredMiddleware
	for rows.Next() {
		var m DiscoveredMiddleware
		var cfg string
		if err := rows.Scan(&m.ServerID, &m.Protocol, &m.Name, &m.Type, &cfg); err != nil {
			return nil, err
		}
		m.Config = fromJSON[map[string]any](cfg)
		out = append(out, &m)
	}
	return out, rows.Err()
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
