package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// APIToken is a personal access token for the API. Only the SHA-256 of the secret is stored.
// A token acts as its owner, with at most Role: the effective role is the lower of the
// token role and the owner's current role.
type APIToken struct {
	ID         int64      `json:"id"`
	UserID     int64      `json:"userId"`
	Username   string     `json:"username"`
	Name       string     `json:"name"`
	TokenHash  string     `json:"-"`
	Prefix     string     `json:"prefix"` // first characters of the secret, to recognize it
	Role       string     `json:"role"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  *time.Time `json:"expiresAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	LastUsedIP string     `json:"lastUsedIp"`
}

// Expired reports whether the token is past its expiry time.
func (t *APIToken) Expired() bool { return t.ExpiresAt != nil && !t.ExpiresAt.After(time.Now()) }

const tokenCols = `t.id, t.user_id, u.username, t.name, t.token_hash, t.prefix, t.role, t.created_at, t.expires_at,
	t.last_used_at, t.last_used_ip`

func scanToken(row interface{ Scan(...any) error }) (*APIToken, error) {
	var t APIToken
	var exp, last sql.NullTime
	err := row.Scan(&t.ID, &t.UserID, &t.Username, &t.Name, &t.TokenHash, &t.Prefix, &t.Role, &t.CreatedAt, &exp, &last, &t.LastUsedIP)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	t.ExpiresAt, t.LastUsedAt = nullTime(exp), nullTime(last)
	return &t, nil
}

// CreateToken stores a new token.
func (s *Store) CreateToken(ctx context.Context, t *APIToken) error {
	t.CreatedAt = now()
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO api_tokens (user_id, name, token_hash, prefix, role, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.UserID, t.Name, t.TokenHash, t.Prefix, t.Role, t.CreatedAt, t.ExpiresAt)
	if err != nil {
		return wrapWriteErr(err)
	}
	t.ID, _ = res.LastInsertId()
	return nil
}

// ListTokens returns the tokens of a user, or of everybody when userID is 0.
func (s *Store) ListTokens(ctx context.Context, userID int64) ([]*APIToken, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+tokenCols+` FROM api_tokens t JOIN users u ON u.id = t.user_id
		WHERE ? = 0 OR t.user_id = ? ORDER BY u.username, t.name`, userID, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*APIToken
	for rows.Next() {
		t, err := scanToken(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// GetToken returns a token by ID.
func (s *Store) GetToken(ctx context.Context, id int64) (*APIToken, error) {
	return scanToken(s.db.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM api_tokens t JOIN users u ON u.id = t.user_id WHERE t.id = ?`, id))
}

// TokenByHash resolves a token secret hash to the token and its owner. Expiry is not checked.
func (s *Store) TokenByHash(ctx context.Context, hash string) (*APIToken, *User, error) {
	t, err := scanToken(s.db.QueryRowContext(ctx, `SELECT `+tokenCols+` FROM api_tokens t JOIN users u ON u.id = t.user_id WHERE t.token_hash = ?`, hash))
	if err != nil {
		return nil, nil, err
	}
	u, err := s.GetUser(ctx, t.UserID)
	if err != nil {
		return nil, nil, err
	}
	return t, u, nil
}

// TouchToken records the last use of a token.
func (s *Store) TouchToken(ctx context.Context, id int64, ip string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ?, last_used_ip = ? WHERE id = ?`, now(), ip, id)
	return err
}

// DeleteToken removes a token.
func (s *Store) DeleteToken(ctx context.Context, id int64) error {
	return affected(s.db.ExecContext(ctx, `DELETE FROM api_tokens WHERE id = ?`, id))
}
