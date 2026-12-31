package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nobbs/domestique/internal/sqlite/internal/sqlcgen"
)

// APITokenVisitor receives one live API token. lastUsedAt is zero for a token
// nothing has presented yet.
type APITokenVisitor = func(
	id int64, subject, display, name string, writable bool, createdAt, expiresAt, lastUsedAt time.Time,
)

// CreateAPIToken saves a hashed, expiring API token and returns its id. The raw
// token is never persisted. Expired tokens are cleared first.
func (s *Store) CreateAPIToken(
	ctx context.Context, tokenDigest []byte, subject, display, name string, writable bool, now, expiresAt time.Time,
) (int64, error) {
	if len(tokenDigest) != 32 || strings.TrimSpace(subject) == "" || strings.TrimSpace(display) == "" ||
		strings.TrimSpace(name) == "" || !expiresAt.After(now) {
		return 0, errors.New("token digest, subject, display, name, and future expiry are required")
	}

	var id int64
	err := s.withTx(ctx, "api token", func(queries *sqlcgen.Queries) error {
		if err := queries.DeleteExpiredAPITokens(ctx, now.Unix()); err != nil {
			return fmt.Errorf("clearing expired api tokens: %w", err)
		}
		var err error
		id, err = queries.InsertAPIToken(ctx, sqlcgen.InsertAPITokenParams{
			TokenDigest: tokenDigest, Subject: subject, Display: display, Name: name,
			Writable: boolInteger(writable), CreatedAtUnix: now.Unix(), ExpiresAtUnix: expiresAt.Unix(),
		})
		if err != nil {
			return fmt.Errorf("storing api token: %w", err)
		}

		return nil
	})

	return id, err
}

// APIToken visits the live token stored under a digest, reporting false for one
// that is unknown, revoked or expired.
func (s *Store) APIToken(ctx context.Context, tokenDigest []byte, now time.Time, visit APITokenVisitor) (bool, error) {
	if len(tokenDigest) != 32 {
		return false, errors.New("token digest is required")
	}
	row, err := s.queries.GetAPIToken(ctx, sqlcgen.GetAPITokenParams{TokenDigest: tokenDigest, NowUnix: now.Unix()})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading api token: %w", err)
	}
	visitAPIToken(&row, visit)

	return true, nil
}

// ForEachAPIToken visits every live token, newest first.
func (s *Store) ForEachAPIToken(ctx context.Context, now time.Time, visit APITokenVisitor) error {
	rows, err := s.queries.ListAPITokens(ctx, now.Unix())
	if err != nil {
		return fmt.Errorf("listing api tokens: %w", err)
	}
	for index := range rows {
		visitAPIToken(&rows[index], visit)
	}

	return nil
}

// TouchAPIToken records when a token was last presented.
func (s *Store) TouchAPIToken(ctx context.Context, id int64, at time.Time) error {
	if err := s.queries.TouchAPIToken(ctx, sqlcgen.TouchAPITokenParams{
		LastUsedAtUnix: sql.NullInt64{Int64: at.Unix(), Valid: true}, ID: id,
	}); err != nil {
		return fmt.Errorf("recording api token use: %w", err)
	}

	return nil
}

// DeleteAPIToken revokes a token, reporting whether there was one.
func (s *Store) DeleteAPIToken(ctx context.Context, id int64) (bool, error) {
	deleted, err := s.queries.DeleteAPIToken(ctx, id)
	if err != nil {
		return false, fmt.Errorf("deleting api token: %w", err)
	}

	return deleted > 0, nil
}

func visitAPIToken(row *sqlcgen.ApiToken, visit APITokenVisitor) {
	var lastUsedAt time.Time
	if row.LastUsedAtUnix.Valid {
		lastUsedAt = time.Unix(row.LastUsedAtUnix.Int64, 0)
	}
	visit(row.ID, row.Subject, row.Display, row.Name, row.Writable != 0,
		time.Unix(row.CreatedAtUnix, 0), time.Unix(row.ExpiresAtUnix, 0), lastUsedAt)
}
