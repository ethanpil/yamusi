package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Login is a signed-in browser.
type Login struct {
	CreatedAt time.Time
	ExpiresAt time.Time
}

// CreateLogin starts a login that lasts for ttl. The token is returned only here: the database
// keeps a hash, so a leaked backup lets nobody in.
func (s *Store) CreateLogin(ctx context.Context, ttl time.Duration) (token string, login Login, err error) {
	token = rand.Text()
	now := s.now()
	login = Login{CreatedAt: fromMillis(now.UnixMilli()), ExpiresAt: fromMillis(now.Add(ttl).UnixMilli())}
	err = s.write(ctx, func(tx *sql.Tx) error {
		// Cleaning up here keeps the table small without a background job.
		if _, err := tx.ExecContext(ctx, "DELETE FROM login_sessions WHERE expires_at <= ?", now.UnixMilli()); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx,
			"INSERT INTO login_sessions (token_hash, created_at, expires_at) VALUES (?, ?, ?)",
			hashToken(token), login.CreatedAt.UnixMilli(), login.ExpiresAt.UnixMilli())
		return err
	})
	if err != nil {
		return "", Login{}, fmt.Errorf("save login: %w", err)
	}
	return token, login, nil
}

// CheckLogin returns the login a token belongs to, or ErrNotFound if it is unknown or expired.
func (s *Store) CheckLogin(ctx context.Context, token string) (Login, error) {
	var created, expires int64
	err := s.read.QueryRowContext(ctx,
		"SELECT created_at, expires_at FROM login_sessions WHERE token_hash = ? AND expires_at > ?",
		hashToken(token), s.now().UnixMilli()).Scan(&created, &expires)
	if err != nil {
		return Login{}, fmt.Errorf("check login: %w", notFound(err))
	}
	return Login{CreatedAt: fromMillis(created), ExpiresAt: fromMillis(expires)}, nil
}

// RenewLogin makes a login last for ttl from now, or returns ErrNotFound if it already expired.
func (s *Store) RenewLogin(ctx context.Context, token string, ttl time.Duration) error {
	now := s.now()
	err := s.write(ctx, func(tx *sql.Tx) error {
		return execOne(ctx, tx,
			"UPDATE login_sessions SET expires_at = ? WHERE token_hash = ? AND expires_at > ?",
			now.Add(ttl).UnixMilli(), hashToken(token), now.UnixMilli())
	})
	if err != nil {
		return fmt.Errorf("renew login: %w", err)
	}
	return nil
}

// DeleteLogin signs a browser out. An unknown token is fine, because the result is the same.
func (s *Store) DeleteLogin(ctx context.Context, token string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "DELETE FROM login_sessions WHERE token_hash = ?", hashToken(token))
		return err
	})
	if err != nil {
		return fmt.Errorf("sign out: %w", err)
	}
	return nil
}

// apiTokenPrefix lets people and secret scanners recognize a leaked token.
const apiTokenPrefix = "yamusi_"

// lastUsedStep limits how often using a token writes to disk.
const lastUsedStep = time.Minute

// lastUsedPatience is how long a request waits to note that its token was used.
const lastUsedPatience = time.Second

// APIToken lets another app use the API.
type APIToken struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	// LastUsedAt is accurate to about a minute. It is nil if the token was never used.
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

// CreateAPIToken makes a token. The secret is returned only here, because the database keeps just
// a hash of it.
func (s *Store) CreateAPIToken(ctx context.Context, name string) (secret string, token APIToken, err error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", APIToken{}, fmt.Errorf("%w: enter a token name", ErrInvalid)
	}
	secret = apiTokenPrefix + rand.Text()
	token = APIToken{ID: newID(), Name: name, CreatedAt: fromMillis(s.now().UnixMilli())}
	err = s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			"INSERT INTO api_tokens (id, name, token_hash, created_at) VALUES (?, ?, ?, ?)",
			token.ID, token.Name, hashToken(secret), token.CreatedAt.UnixMilli())
		return err
	})
	if err != nil {
		return "", APIToken{}, fmt.Errorf("save API token: %w", err)
	}
	return secret, token, nil
}

// APITokens lists the tokens, oldest first.
func (s *Store) APITokens(ctx context.Context) ([]APIToken, error) {
	tokens, err := queryAll(ctx, s.read, scanAPIToken,
		"SELECT id, name, created_at, last_used_at FROM api_tokens ORDER BY created_at, id")
	if err != nil {
		return nil, fmt.Errorf("list API tokens: %w", err)
	}
	return tokens, nil
}

// CheckAPIToken returns the token a secret belongs to and notes that it was used. It returns
// ErrNotFound if the secret is unknown. A note that can't be saved, for example because the disk is
// full, doesn't lock the token out.
func (s *Store) CheckAPIToken(ctx context.Context, secret string) (APIToken, error) {
	token, err := scanAPIToken(s.read.QueryRowContext(ctx,
		"SELECT id, name, created_at, last_used_at FROM api_tokens WHERE token_hash = ?", hashToken(secret)))
	if err != nil {
		return APIToken{}, fmt.Errorf("check API token: %w", notFound(err))
	}
	now := fromMillis(s.now().UnixMilli())
	if token.LastUsedAt != nil && now.Sub(*token.LastUsedAt) < lastUsedStep {
		return token, nil
	}
	noteCtx, cancel := context.WithTimeout(ctx, lastUsedPatience)
	defer cancel()
	err = s.write(noteCtx, func(tx *sql.Tx) error {
		return execOne(noteCtx, tx, "UPDATE api_tokens SET last_used_at = ? WHERE id = ?", now.UnixMilli(), token.ID)
	})
	switch {
	case errors.Is(err, ErrNotFound):
		// The token was revoked since it was read.
		return APIToken{}, fmt.Errorf("check API token: %w", err)
	case ctx.Err() != nil:
		return APIToken{}, fmt.Errorf("check API token: %w", ctx.Err())
	case err != nil:
		s.log.Warn("can't note when an API token was last used", "token", token.ID, "error", err)
		return token, nil
	}
	token.LastUsedAt = &now
	return token, nil
}

// DeleteAPIToken revokes a token, or returns ErrNotFound.
func (s *Store) DeleteAPIToken(ctx context.Context, id string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		return execOne(ctx, tx, "DELETE FROM api_tokens WHERE id = ?", id)
	})
	if err != nil {
		return fmt.Errorf("delete API token: %w", err)
	}
	return nil
}

func scanAPIToken(row scanner) (APIToken, error) {
	var t APIToken
	var created int64
	var used sql.NullInt64
	if err := row.Scan(&t.ID, &t.Name, &created, &used); err != nil {
		return APIToken{}, err
	}
	t.CreatedAt = fromMillis(created)
	if used.Valid {
		at := fromMillis(used.Int64)
		t.LastUsedAt = &at
	}
	return t, nil
}
