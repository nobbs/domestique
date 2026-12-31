package sqlite

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlaceNamesSurviveARestart(t *testing.T) {
	t.Parallel()
	databasePath := migratedStateFile(t)
	store, err := Open(t.Context(), databasePath, testKey(1))
	require.NoError(t, err)
	require.NoError(t, store.StorePlaceName(t.Context(), "49.0000,8.0000", "Somewhere"))
	require.NoError(t, store.StorePlaceName(t.Context(), "49.0000,8.0000", "Turmberg"))
	require.NoError(t, store.StorePlaceName(t.Context(), "30.0000,-40.0000", ""))
	require.NoError(t, store.Close())

	store, err = Open(t.Context(), databasePath, testKey(1))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, store.Close()) })

	name, found, err := store.PlaceName(t.Context(), "49.0000,8.0000")
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, "Turmberg", name, "the later answer")

	name, found, err = store.PlaceName(t.Context(), "30.0000,-40.0000")
	require.NoError(t, err)
	assert.True(t, found, "no name there is an answer worth keeping")
	assert.Empty(t, name)

	_, found, err = store.PlaceName(t.Context(), "1.0000,1.0000")
	require.NoError(t, err)
	assert.False(t, found)
}

func TestStorePlaceNameDropsTheOldestPastItsBound(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	_, err := store.database.ExecContext(t.Context(), `
		WITH RECURSIVE held(id) AS (SELECT 1 UNION ALL SELECT id + 1 FROM held WHERE id < ?)
		INSERT INTO place_names (id, coordinate, name) SELECT id, 'held-' || id, 'Held' FROM held`, placeNamesKept)
	require.NoError(t, err)

	require.NoError(t, store.StorePlaceName(t.Context(), "new", "New"))

	for coordinate, kept := range map[string]bool{"held-1": false, "held-2": true, "new": true} {
		_, found, err := store.PlaceName(t.Context(), coordinate)
		require.NoError(t, err)
		assert.Equal(t, kept, found, coordinate)
	}
}

func TestPlaceNamesReportAStoreThatCannotAnswer(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	_, err := store.database.ExecContext(t.Context(), `
		CREATE TRIGGER keep_names BEFORE DELETE ON place_names BEGIN SELECT RAISE(ABORT, 'kept'); END;
		INSERT INTO place_names (id, coordinate, name) VALUES (1, 'old', ''), (9000, 'recent', '')`)
	require.NoError(t, err)
	require.ErrorContains(t, store.StorePlaceName(t.Context(), "new", "New"), "pruning place names")

	_, err = store.database.ExecContext(t.Context(), `DROP TABLE place_names`)
	require.NoError(t, err)
	_, _, err = store.PlaceName(t.Context(), "new")
	require.ErrorContains(t, err, "reading a place name")
	require.ErrorContains(t, store.StorePlaceName(t.Context(), "new", "New"), "storing a place name")
}

func TestMigration070DownRemovesThePlaceNames(t *testing.T) {
	t.Parallel()
	dbPath := filepath.Join(t.TempDir(), "place-names-rollback.db")
	migration, closeFn, err := openMigrator(dbPath, migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()
	require.NoError(t, migration.Migrate(70))
	require.NoError(t, migration.Migrate(69))
	require.NoError(t, migration.Migrate(70), "must be able to re-migrate up after rolling back")
}
