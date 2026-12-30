// Package sqlitetest hands tests of other packages a migrated state store
// without replaying every migration for each one.
package sqlitetest

import (
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/sqlite"
)

// template is one freshly migrated, empty state file per test binary.
//
//nolint:gochecknoglobals // Written once, under migrated, and read-only after.
var (
	migrated sync.Once
	template []byte
)

// Open returns a store over a new state file in directory, closed when the
// test ends. The file is the one sqlite.Open would have migrated from nothing.
func Open(t testing.TB, directory string) *sqlite.Store {
	t.Helper()

	migrated.Do(func() { template = migratedState(t) })
	require.NotEmpty(t, template, "an earlier test could not migrate the template state")
	databasePath := filepath.Join(directory, "state.db")
	require.NoFileExists(t, databasePath, "Open() starts a new state file and never replaces one")
	require.NoError(t, os.WriteFile(databasePath, template, 0o600), "writing the template state")
	store, err := sqlite.Open(t.Context(), databasePath, testKey())
	require.NoError(t, err, "sqlite.Open()")
	t.Cleanup(func() { assert.NoError(t, store.Close(), "Close()") })

	return store
}

func migratedState(t testing.TB) []byte {
	t.Helper()

	databasePath := filepath.Join(t.TempDir(), "state.db")
	store, err := sqlite.Open(t.Context(), databasePath, testKey())
	require.NoError(t, err, "migrating the template state")
	// Closed before it is read: closing is what folds the write-ahead log in.
	require.NoError(t, store.Close(), "closing the template state")
	state, err := os.ReadFile(databasePath) //nolint:gosec // A path this test just created.
	require.NoError(t, err, "reading the template state")

	return state
}

func testKey() [32]byte {
	var key [32]byte
	for index := range key {
		key[index] = byte(index)
	}

	return key
}
