package sqlite

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/nobbs/domestique/internal/activity"
	"github.com/nobbs/domestique/internal/rider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func execute(t *testing.T, store *Store, statement string) {
	t.Helper()
	_, err := store.database.ExecContext(t.Context(), statement)
	require.NoError(t, err, statement)
}

func suggest(t *testing.T, store *Store) rider.Suggestions {
	t.Helper()
	suggestions, err := store.RiderSuggestions(
		t.Context(), []string{"rider-a"}, nil, activityNow().Add(-rider.SuggestionWindow))
	require.NoError(t, err, "RiderSuggestions()")

	return suggestions
}

// The account page waits on this read, and a year of samples takes seconds.
func TestRiderSuggestionsDoNotReadTheSamplesOfAStoredRide(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	rideAt(t, store, 1, activityNow().Add(-200*24*time.Hour), 190, 240)
	rideAt(t, store, 2, activityNow(), 150, 0)
	want := suggest(t, store)
	require.True(t, want.FunctionalThresholdPowerWatts.Set, "the fallback window is read too")
	execute(t, store, `DELETE FROM activity_records`)

	assert.Equal(t, want, suggest(t, store))
}

func TestRiderSuggestionsWorkOutARideStoredWithoutCurrentBestEfforts(t *testing.T) {
	t.Parallel()
	for name, statement := range map[string]string{
		"stored before the table existed": `DELETE FROM activity_best_efforts`,
		"stored by another method":        `UPDATE activity_best_efforts SET efforts_version = 0, max_heart_rate_bpm = 1`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := openTestStore(t, testKey(1))
			require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
			rideAt(t, store, 1, activityNow(), 150, 240)
			want := suggest(t, store)
			execute(t, store, statement)

			assert.Equal(t, want, suggest(t, store))
			execute(t, store, `DELETE FROM activity_records`)
			assert.Equal(t, want, suggest(t, store), "and kept for the next read")
		})
	}
}

func TestStoreActivityRecordsReplacesTheBestEfforts(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	rideAt(t, store, 1, activityNow(), 170, 240)
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, steady(1500, 150, 0), activity.RecordsVersion),
		"StoreActivityRecords()")

	suggestions := suggest(t, store)
	assert.InDelta(t, 150.0, suggestions.MaxHeartRateBPM.Number, 0.5, "the new samples' minute")
	assert.False(t, suggestions.FunctionalThresholdPowerWatts.Set, "the new samples carry no meter")
}

func TestBestEffortFailuresAreReported(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct{ statement, want string }{
		"listing": {`DROP TABLE activity_best_efforts`, "listing the rides awaiting best efforts"},
		"samples": {
			`DELETE FROM activity_best_efforts; UPDATE activity_records SET heart_rate_bpm = 'fast'`,
			"reading a ride's recorded samples",
		},
		"storing": {
			`DELETE FROM activity_best_efforts;
			 CREATE TRIGGER reject_efforts BEFORE INSERT ON activity_best_efforts BEGIN SELECT RAISE(ABORT, 'no'); END`,
			"storing a ride's best efforts",
		},
		"reading": {`UPDATE activity_best_efforts SET max_heart_rate_bpm = 'fast'`, "reading the stored best efforts"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := openTestStore(t, testKey(1))
			require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
			rideAt(t, store, 1, activityNow(), 150, 240)
			execute(t, store, test.statement)

			_, err := store.RiderSuggestions(
				t.Context(), []string{"rider-a"}, nil, activityNow().Add(-rider.SuggestionWindow))
			require.ErrorContains(t, err, test.want)
		})
	}
}

func TestRiderSuggestionsReportAnUnreadableFallbackWindow(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	rideAt(t, store, 1, activityNow().Add(-200*24*time.Hour), 150, 240)
	execute(t, store, `UPDATE activity_best_efforts SET max_heart_rate_bpm = 'fast'`)

	_, err := store.RiderSuggestions(
		t.Context(), []string{"rider-a"}, nil, activityNow().Add(-rider.SuggestionWindow))
	require.ErrorContains(t, err, "reading the stored best efforts")
}

func TestStoreActivityRecordsKeepsNothingWhenTheBestEffortsFail(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	execute(t, store, `DROP TABLE activity_best_efforts`)

	require.ErrorContains(t,
		store.StoreActivityRecords(t.Context(), "rider-a", 1, steady(60, 150, 200), activity.RecordsVersion),
		"storing a ride's best efforts")
	state, _, _, err := store.ActivityRecordsState(t.Context(), "rider-a", 1)
	require.NoError(t, err, "ActivityRecordsState()")
	assert.Equal(t, activity.RecordsPending, state, "the ride is still owed its samples")
}

func TestMigration073RollsBackAndReplays(t *testing.T) {
	t.Parallel()
	migration, closeFn, err := openMigrator(filepath.Join(t.TempDir(), "efforts.db"), migrationFiles, "migrations")
	require.NoError(t, err)
	defer closeFn()

	require.NoError(t, migration.Migrate(73))
	require.NoError(t, migration.Migrate(72))
	require.NoError(t, migration.Migrate(73), "must be able to re-migrate up after rolling back")
}
