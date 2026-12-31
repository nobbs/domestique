package sqlite

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func listedTokens(t *testing.T, store *Store, now time.Time) (names []string, ids []int64) {
	t.Helper()
	require.NoError(t, store.ForEachAPIToken(t.Context(), now, func(
		id int64, _, _, name string, _ bool, _, _, _ time.Time,
	) {
		names, ids = append(names, name), append(ids, id)
	}))

	return names, ids
}

func TestStoreKeepsAnAPITokenUntilItExpiresOrIsDeleted(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	now := time.Unix(1_800_000_000, 0)
	digest := loginDigest(1)
	id, err := store.CreateAPIToken(t.Context(), digest, "rider", "Rider", "Claude", true, now, now.Add(time.Hour))
	require.NoError(t, err)
	require.NoError(t, store.TouchAPIToken(t.Context(), id, now.Add(time.Minute)))

	found, err := store.APIToken(t.Context(), digest, now, func(
		gotID int64, subject, display, name string, writable bool, createdAt, expiresAt, lastUsedAt time.Time,
	) {
		assert.Equal(t, id, gotID)
		assert.Equal(t, []string{"rider", "Rider", "Claude"}, []string{subject, display, name})
		assert.True(t, writable)
		assert.Equal(t, now, createdAt)
		assert.Equal(t, now.Add(time.Hour), expiresAt)
		assert.Equal(t, now.Add(time.Minute), lastUsedAt)
	})
	require.NoError(t, err)
	assert.True(t, found)

	unvisited := func(int64, string, string, string, bool, time.Time, time.Time, time.Time) {
		t.Error("visited a token that is not live")
	}
	found, err = store.APIToken(t.Context(), digest, now.Add(time.Hour), unvisited)
	require.NoError(t, err)
	assert.False(t, found, "at expiry")
	found, err = store.APIToken(t.Context(), loginDigest(2), now, unvisited)
	require.NoError(t, err)
	assert.False(t, found, "an unknown digest")

	deleted, err := store.DeleteAPIToken(t.Context(), id)
	require.NoError(t, err)
	assert.True(t, deleted)
	found, err = store.APIToken(t.Context(), digest, now, unvisited)
	require.NoError(t, err)
	assert.False(t, found, "after deletion")
	deleted, err = store.DeleteAPIToken(t.Context(), id)
	require.NoError(t, err)
	assert.False(t, deleted)

	// The logs name a token by its id, so a deleted one's must not come back.
	next, err := store.CreateAPIToken(t.Context(), digest, "rider", "Rider", "Next", false, now, now.Add(time.Hour))
	require.NoError(t, err)
	assert.Greater(t, next, id)
}

func TestStoreListsLiveAPITokensAndPrunesTheRest(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	now := time.Unix(1_800_000_000, 0)
	for index, name := range []string{"short", "long"} {
		_, err := store.CreateAPIToken(t.Context(), loginDigest(byte(index)), "rider", "Rider", name, false,
			now, now.Add(time.Duration(index+1)*time.Hour))
		require.NoError(t, err)
	}
	names, _ := listedTokens(t, store, now)
	assert.Equal(t, []string{"long", "short"}, names)
	names, _ = listedTokens(t, store, now.Add(time.Hour))
	assert.Equal(t, []string{"long"}, names)

	_, err := store.CreateAPIToken(t.Context(), loginDigest(9), "rider", "Rider", "third", false,
		now.Add(time.Hour), now.Add(2*time.Hour))
	require.NoError(t, err)
	names, _ = listedTokens(t, store, now)
	assert.Equal(t, []string{"third", "long"}, names, "the expired row is gone")
}

func TestStoreKeepsAnAPITokenWithoutAnExpiry(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	now := time.Unix(1_800_000_000, 0)
	id, err := store.CreateAPIToken(t.Context(), loginDigest(1), "rider", "Rider", "forever", true, now, time.Time{})
	require.NoError(t, err)

	later := now.AddDate(50, 0, 0)
	// A create prunes whatever has expired, and this token must survive it.
	_, err = store.CreateAPIToken(t.Context(), loginDigest(2), "rider", "Rider", "other", false, later, later.Add(time.Hour))
	require.NoError(t, err)
	found, err := store.APIToken(t.Context(), loginDigest(1), later, func(
		_ int64, _, _, _ string, _ bool, _, expiresAt, _ time.Time,
	) {
		assert.True(t, expiresAt.IsZero())
	})
	require.NoError(t, err)
	assert.True(t, found)
	names, _ := listedTokens(t, store, later)
	assert.Equal(t, []string{"other", "forever"}, names)

	deleted, err := store.DeleteAPIToken(t.Context(), id)
	require.NoError(t, err)
	assert.True(t, deleted)
	found, err = store.APIToken(t.Context(), loginDigest(1), later, nil)
	require.NoError(t, err)
	assert.False(t, found)
}

func TestStoreRefusesAnIncompleteAPIToken(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	now := time.Unix(1_800_000_000, 0)

	_, err := store.CreateAPIToken(t.Context(), []byte("short"), "rider", "Rider", "Claude", false, now, now.Add(time.Hour))
	require.Error(t, err)
	_, err = store.CreateAPIToken(t.Context(), loginDigest(1), "rider", "Rider", "Claude", false, now, now)
	require.Error(t, err)
	_, err = store.APIToken(t.Context(), []byte("short"), now, nil)
	require.Error(t, err)
}

func TestStoreReportsFailedAPITokenStatements(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	now := time.Unix(1_800_000_000, 0)
	_, err := store.CreateAPIToken(t.Context(), loginDigest(1), "rider", "Rider", "Claude", false, now, now.Add(time.Hour))
	require.NoError(t, err)
	_, err = store.CreateAPIToken(t.Context(), loginDigest(1), "rider", "Rider", "Twice", false, now, now.Add(time.Hour))
	require.Error(t, err, "a digest is unique")

	_, err = store.database.ExecContext(t.Context(), "DROP TABLE api_tokens")
	require.NoError(t, err)
	_, err = store.CreateAPIToken(t.Context(), loginDigest(2), "rider", "Rider", "Claude", false, now, now.Add(time.Hour))
	require.Error(t, err)
	_, err = store.APIToken(t.Context(), loginDigest(1), now, nil)
	require.Error(t, err)
	require.Error(t, store.ForEachAPIToken(t.Context(), now, nil))
	require.Error(t, store.TouchAPIToken(t.Context(), 1, now))
	_, err = store.DeleteAPIToken(t.Context(), 1)
	require.Error(t, err)
}

func TestMigration069DownRemovesTheTokens(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "tokens-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()
	require.NoError(t, migration.Migrate(69))
	require.NoError(t, migration.Migrate(68))
	require.NoError(t, migration.Migrate(69), "must be able to re-migrate up after rolling back")
}
