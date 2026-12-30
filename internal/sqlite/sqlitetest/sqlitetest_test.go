package sqlitetest_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/sqlite"
	"github.com/nobbs/domestique/internal/sqlite/sqlitetest"
)

// The template is copied, never shared: what one test stores is not there for
// the next.
func TestOpenHandsEachTestAStateOfItsOwn(t *testing.T) {
	t.Parallel()

	written := sqlitetest.Open(t, t.TempDir())
	require.NoError(t, written.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	untouched := sqlitetest.Open(t, t.TempDir())

	assert.Equal(t, 1, countTargets(t, written))
	assert.Zero(t, countTargets(t, untouched))
}

func countTargets(t *testing.T, store *sqlite.Store) int {
	t.Helper()

	count := 0
	require.NoError(t, store.ForEachTarget(t.Context(), func(_, _, _ string) error {
		count++

		return nil
	}), "ForEachTarget()")

	return count
}
