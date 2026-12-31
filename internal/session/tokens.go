package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// tokenPrefix marks an API token as this service's, so a leaked one is
	// recognisable to a reader and to a secret scanner.
	tokenPrefix = "domestique_"
	// MaximumTokenLifetime bounds a token that expires at all.
	MaximumTokenLifetime = 90 * 24 * time.Hour
	// NoExpiry is the lifetime of a token that lasts until it is revoked. It is
	// not zero, so that a lifetime somebody forgot to set is refused.
	NoExpiry time.Duration = -1
	// maximumTokenName is counted in characters, as the contract counts it.
	maximumTokenName = 60
	// touchInterval is how stale a last-used instant may be, so a burst of reads
	// costs one write.
	touchInterval = time.Minute
	// touchTimeout keeps a busy writer from holding up the request being admitted.
	touchTimeout = time.Second
)

// ErrTokenInvalid reports an API token that names nothing live: malformed,
// unknown, revoked or expired. Any other error means the check was not made.
var ErrTokenInvalid = errors.New("api token is invalid")

// Token is one live API token as its owner sees it. The wire value is not here:
// it is handed out once, by Create.
type Token struct {
	CreatedAt time.Time
	// ExpiresAt is zero for a token that never expires.
	ExpiresAt time.Time
	// LastUsedAt is zero until the token is first presented.
	LastUsedAt time.Time
	// Name is the owner's label, and Owner the display name they had when they
	// created it.
	Name, Owner string
	ID          int64
	// Writable admits requests that change something. A token without it reads.
	Writable bool
}

// TokenStore persists API tokens by digest; the wire value is never persisted.
// A zero expiresAt is a token that never expires.
type TokenStore interface {
	CreateAPIToken(
		ctx context.Context, tokenDigest []byte, subject, display, name string, writable bool, now, expiresAt time.Time,
	) (int64, error)
	// APIToken reports false for a token that is unknown or expired.
	APIToken(ctx context.Context, tokenDigest []byte, now time.Time, visit func(
		id int64, subject, display, name string, writable bool, createdAt, expiresAt, lastUsedAt time.Time,
	)) (bool, error)
	ForEachAPIToken(ctx context.Context, now time.Time, visit func(
		id int64, subject, display, name string, writable bool, createdAt, expiresAt, lastUsedAt time.Time,
	)) error
	TouchAPIToken(ctx context.Context, id int64, at time.Time) error
	DeleteAPIToken(ctx context.Context, id int64) (bool, error)
}

// Tokens issues, admits and revokes API tokens.
type Tokens struct {
	store TokenStore
	now   func() time.Time
}

// NewTokens creates an API token service. A nil now is the wall clock.
func NewTokens(store TokenStore, now func() time.Time) (*Tokens, error) {
	if store == nil {
		return nil, errors.New("api token store is required")
	}
	if now == nil {
		now = time.Now
	}

	return &Tokens{store: store, now: now}, nil
}

// Create mints a token acting as owner, returning its wire value, which cannot
// be read again. Only an admin's own browser session may own one: a token
// carries the admin claim, and must not be able to outlive its own revocation.
func (t *Tokens) Create(
	ctx context.Context, owner Identity, name string, writable bool, lifetime time.Duration,
) (string, Token, error) {
	name = strings.TrimSpace(name)
	switch {
	case !owner.Admin || owner.Token != nil:
		return "", Token{}, errors.New("an api token needs an admin's browser session")
	case name == "" || utf8.RuneCountInString(name) > maximumTokenName:
		return "", Token{}, errors.New("an api token needs a short name")
	case lifetime != NoExpiry && (lifetime <= 0 || lifetime > MaximumTokenLifetime):
		return "", Token{}, errors.New("an api token needs a lifetime within bounds, or none")
	}
	wire, digest, err := randomToken()
	if err != nil {
		return "", Token{}, fmt.Errorf("minting api token: %w", err)
	}
	// Whole seconds, as they are stored: the answer to a create must agree with
	// the listing that follows it.
	now := t.now().Truncate(time.Second)
	token := Token{
		Name: name, Owner: owner.Display, Writable: writable, CreatedAt: now,
	}
	if lifetime != NoExpiry {
		token.ExpiresAt = now.Add(lifetime)
	}
	token.ID, err = t.store.CreateAPIToken(
		ctx, digest, owner.Subject, owner.Display, name, writable, now, token.ExpiresAt,
	)
	if err != nil {
		return "", Token{}, fmt.Errorf("storing api token: %w", err)
	}

	return tokenPrefix + wire, token, nil
}

// Verify admits a caller by its API token, as the admin that created it. The
// identity's Token is always set, which is what tells it from a browser session.
func (t *Tokens) Verify(ctx context.Context, wire string) (Identity, error) {
	encoded, prefixed := strings.CutPrefix(wire, tokenPrefix)
	digest, err := tokenDigest(encoded)
	if !prefixed || err != nil {
		return Identity{}, ErrTokenInvalid
	}
	now := t.now()
	var identity Identity
	found, err := t.store.APIToken(ctx, digest, now, func(
		id int64, subject, display, name string, writable bool, createdAt, expiresAt, lastUsedAt time.Time,
	) {
		identity = Identity{Subject: subject, Display: display, Admin: true, Token: &Token{
			ID: id, Name: name, Owner: display, Writable: writable,
			CreatedAt: createdAt, ExpiresAt: expiresAt, LastUsedAt: lastUsedAt,
		}}
	})
	if err != nil {
		return Identity{}, fmt.Errorf("reading api token: %w", err)
	}
	if !found {
		return Identity{}, ErrTokenInvalid
	}
	if now.Sub(identity.Token.LastUsedAt) >= touchInterval {
		touchCtx, cancel := context.WithTimeout(ctx, touchTimeout)
		defer cancel()
		if touchErr := t.store.TouchAPIToken(touchCtx, identity.Token.ID, now); touchErr != nil {
			slog.Warn("api token use not recorded", "token_id", identity.Token.ID)
		}
	}

	return identity, nil
}

// List returns every live token, newest first, whichever admin created it.
func (t *Tokens) List(ctx context.Context) ([]Token, error) {
	tokens := []Token{}
	err := t.store.ForEachAPIToken(ctx, t.now(), func(
		id int64, _, display, name string, writable bool, createdAt, expiresAt, lastUsedAt time.Time,
	) {
		tokens = append(tokens, Token{
			ID: id, Name: name, Owner: display, Writable: writable,
			CreatedAt: createdAt, ExpiresAt: expiresAt, LastUsedAt: lastUsedAt,
		})
	})
	if err != nil {
		return nil, fmt.Errorf("listing api tokens: %w", err)
	}

	return tokens, nil
}

// Revoke ends a token at once, reporting whether there was one to end.
func (t *Tokens) Revoke(ctx context.Context, id int64) (bool, error) {
	revoked, err := t.store.DeleteAPIToken(ctx, id)
	if err != nil {
		return false, fmt.Errorf("revoking api token: %w", err)
	}

	return revoked, nil
}
