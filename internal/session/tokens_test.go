package session

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeToken struct {
	createdAt, expiresAt, lastUsedAt time.Time
	digest, subject, display, name   string
	id                               int64
	writable                         bool
}

type fakeTokenStore struct {
	err, touchErr error
	tokens        []*fakeToken
	reads         int
	touches       int
}

func (f *fakeTokenStore) CreateAPIToken(
	_ context.Context, digest []byte, subject, display, name string, writable bool, now, expiresAt time.Time,
) (int64, error) {
	id := int64(len(f.tokens) + 1)
	f.tokens = append(f.tokens, &fakeToken{
		id: id, digest: string(digest), subject: subject, display: display, name: name,
		writable: writable, createdAt: now, expiresAt: expiresAt,
	})

	return id, f.err
}

func (f *fakeTokenStore) APIToken(_ context.Context, digest []byte, now time.Time, visit func(
	int64, string, string, string, bool, time.Time, time.Time, time.Time,
)) (bool, error) {
	f.reads++
	for _, token := range f.tokens {
		if token.digest == string(digest) && (token.expiresAt.IsZero() || token.expiresAt.After(now)) {
			visit(token.id, token.subject, token.display, token.name, token.writable,
				token.createdAt, token.expiresAt, token.lastUsedAt)

			return true, f.err
		}
	}

	return false, f.err
}

func (f *fakeTokenStore) ForEachAPIToken(_ context.Context, _ time.Time, visit func(
	int64, string, string, string, bool, time.Time, time.Time, time.Time,
)) error {
	for _, token := range f.tokens {
		visit(token.id, token.subject, token.display, token.name, token.writable,
			token.createdAt, token.expiresAt, token.lastUsedAt)
	}

	return f.err
}

func (f *fakeTokenStore) TouchAPIToken(_ context.Context, id int64, at time.Time) error {
	f.touches++
	if f.touchErr != nil {
		return f.touchErr
	}
	f.tokens[id-1].lastUsedAt = at

	return nil
}

func (f *fakeTokenStore) DeleteAPIToken(_ context.Context, id int64) (bool, error) {
	if f.err != nil || int(id) > len(f.tokens) {
		return false, f.err
	}
	f.tokens[id-1].digest = ""

	return true, nil
}

func newTestTokens(t *testing.T) (*Tokens, *fakeTokenStore, *fakeClock) {
	t.Helper()
	store, clock := &fakeTokenStore{}, newFakeClock()
	tokens, err := NewTokens(store, clock.now)
	require.NoError(t, err)

	return tokens, store, clock
}

func adminIdentity() Identity { return Identity{Subject: "rider", Display: "Rider", Admin: true} }

func TestATokenActsAsItsOwnerUntilItExpires(t *testing.T) {
	tokens, store, clock := newTestTokens(t)

	wire, token, err := tokens.Create(t.Context(), adminIdentity(), " Claude ", true, 24*time.Hour)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(wire, "domestique_"))
	assert.NotContains(t, store.tokens[0].digest, wire, "only the digest is stored")
	assert.Equal(t, "Claude", token.Name)

	identity, err := tokens.Verify(t.Context(), wire)
	require.NoError(t, err)
	assert.Equal(t, "rider", identity.Subject)
	assert.True(t, identity.Admin)
	require.NotNil(t, identity.Token)
	assert.True(t, identity.Token.Writable)

	clock.advance(24 * time.Hour)
	_, err = tokens.Verify(t.Context(), wire)
	require.ErrorIs(t, err, ErrTokenInvalid)
}

func TestATokenWithoutAnExpiryLastsUntilItIsRevoked(t *testing.T) {
	tokens, _, clock := newTestTokens(t)
	wire, token, err := tokens.Create(t.Context(), adminIdentity(), "Claude", true, NoExpiry)
	require.NoError(t, err)
	assert.True(t, token.ExpiresAt.IsZero())

	clock.advance(10 * 365 * 24 * time.Hour)
	identity, err := tokens.Verify(t.Context(), wire)
	require.NoError(t, err)
	assert.True(t, identity.Token.ExpiresAt.IsZero())

	_, err = tokens.Revoke(t.Context(), token.ID)
	require.NoError(t, err)
	_, err = tokens.Verify(t.Context(), wire)
	require.ErrorIs(t, err, ErrTokenInvalid)
}

func TestARevokedTokenIsRefusedAtOnce(t *testing.T) {
	tokens, _, _ := newTestTokens(t)
	wire, token, err := tokens.Create(t.Context(), adminIdentity(), "Claude", false, time.Hour)
	require.NoError(t, err)

	revoked, err := tokens.Revoke(t.Context(), token.ID)
	require.NoError(t, err)
	assert.True(t, revoked)
	_, err = tokens.Verify(t.Context(), wire)
	require.ErrorIs(t, err, ErrTokenInvalid)
}

func TestCreateRefuses(t *testing.T) {
	tokens, store, _ := newTestTokens(t)
	rider, byToken := adminIdentity(), adminIdentity()
	rider.Admin = false
	byToken.Token = &Token{ID: 1, Writable: true}

	for name, test := range map[string]struct {
		label    string
		owner    Identity
		lifetime time.Duration
	}{
		"a rider":             {owner: rider, label: "a", lifetime: time.Hour},
		"another token":       {owner: byToken, label: "a", lifetime: time.Hour},
		"no name":             {owner: adminIdentity(), label: " ", lifetime: time.Hour},
		"a long name":         {owner: adminIdentity(), label: strings.Repeat("ä", 61), lifetime: time.Hour},
		"no lifetime":         {owner: adminIdentity(), label: "a"},
		"a negative lifetime": {owner: adminIdentity(), label: "a", lifetime: -time.Hour},
		"a long lifetime":     {owner: adminIdentity(), label: "a", lifetime: MaximumTokenLifetime + time.Second},
	} {
		_, _, err := tokens.Create(t.Context(), test.owner, test.label, false, test.lifetime)
		require.Error(t, err, name)
	}
	assert.Empty(t, store.tokens)
}

func TestVerifyRefusesAMalformedTokenWithoutAskingTheStore(t *testing.T) {
	tokens, store, _ := newTestTokens(t)
	wire, _, err := tokens.Create(t.Context(), adminIdentity(), "Claude", false, time.Hour)
	require.NoError(t, err)

	for _, malformed := range []string{"", "domestique_", strings.TrimPrefix(wire, "domestique_"), wire + "A"} {
		_, err := tokens.Verify(t.Context(), malformed)
		require.ErrorIs(t, err, ErrTokenInvalid, malformed)
	}
	assert.Zero(t, store.reads)
}

func TestVerifyRecordsUseAtMostOnceAMinute(t *testing.T) {
	tokens, store, clock := newTestTokens(t)
	wire, _, err := tokens.Create(t.Context(), adminIdentity(), "Claude", false, time.Hour)
	require.NoError(t, err)

	for range 3 {
		_, err = tokens.Verify(t.Context(), wire)
		require.NoError(t, err)
	}
	assert.Equal(t, 1, store.touches)

	clock.advance(time.Minute)
	store.touchErr = assert.AnError
	_, err = tokens.Verify(t.Context(), wire)
	require.NoError(t, err, "a use that cannot be recorded is still admitted")
	assert.Equal(t, 2, store.touches)

	listed, err := tokens.List(t.Context())
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, clock.now().Add(-time.Minute), listed[0].LastUsedAt)
	assert.Equal(t, "Rider", listed[0].Owner)
}

func TestTokensTellAFailedStoreFromAnInvalidToken(t *testing.T) {
	tokens, store, _ := newTestTokens(t)
	wire, _, err := tokens.Create(t.Context(), adminIdentity(), "Claude", false, time.Hour)
	require.NoError(t, err)
	store.err = assert.AnError

	_, err = tokens.Verify(t.Context(), wire)
	require.ErrorIs(t, err, assert.AnError)
	require.NotErrorIs(t, err, ErrTokenInvalid)
	_, err = tokens.List(t.Context())
	require.ErrorIs(t, err, assert.AnError)
	_, err = tokens.Revoke(t.Context(), 1)
	require.ErrorIs(t, err, assert.AnError)
	_, _, err = tokens.Create(t.Context(), adminIdentity(), "Claude", false, time.Hour)
	require.ErrorIs(t, err, assert.AnError)
}

func TestNewTokensRequiresAStore(t *testing.T) {
	_, err := NewTokens(nil, nil)
	require.Error(t, err)
	_, err = NewTokens(&fakeTokenStore{}, nil)
	require.NoError(t, err)
}
