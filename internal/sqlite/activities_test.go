package sqlite

import (
	"database/sql"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/nobbs/domestique/internal/activity"
	"github.com/nobbs/domestique/internal/wahoo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func activityNow() time.Time {
	return time.Date(2026, 4, 1, 12, 0, 0, 0, time.UTC)
}

func TestKnownActivityIDsIsEmptyForATargetWithNoActivities(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")

	ids, err := store.KnownActivityIDs(t.Context(), "rider-a", activity.ProviderWahoo)
	require.NoError(t, err, "KnownActivityIDs()")
	assert.Empty(t, ids)
}

// One target's activities are its own: a poll never sees another rider's rides
// as already stored.
func TestStoreActivityKeepsEachTargetsActivitiesApart(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-b"), "EnsureTargetOwner()")

	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, storeTestActivity(t, store, "rider-b", 2, 200), "StoreActivity()")

	ids, err := store.KnownActivityIDs(t.Context(), "rider-a", activity.ProviderWahoo)
	require.NoError(t, err, "KnownActivityIDs()")
	assert.Equal(t, []int64{1}, ids)
}

// A poll that reads the same workout twice overwrites its row rather than
// failing on the primary key or leaving stale totals behind.
func TestStoreActivityOverwritesAPriorSummary(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")

	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 250), "StoreActivity() again")

	ids, err := store.KnownActivityIDs(t.Context(), "rider-a", activity.ProviderWahoo)
	require.NoError(t, err, "KnownActivityIDs()")
	assert.Equal(t, []int64{1}, ids, "the second read added a row instead of replacing one")

	var distance float64
	var raw []byte
	require.NoError(t, store.database.QueryRowContext(t.Context(),
		"SELECT distance_metres, raw_summary_json FROM activities WHERE target_slot = ? AND workout_id = ?",
		"rider-a", 1).Scan(&distance, &raw), "reading the stored activity")
	assert.InDelta(t, 250.0, distance, 1e-9)
	assert.JSONEq(t, `{"distance_accum":"250"}`, string(raw))
}

func TestStoreActivityRefusesAnActivityItCannotAddress(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))

	require.ErrorContains(t, storeTestActivity(t, store, "", 1, 1), "are required")
	require.ErrorContains(t, storeTestActivity(t, store, "rider-a", 0, 1), "are required")
}

// A store that is gone is reported rather than read as a target with no rides.
func TestKnownActivityIDsReportsAnUnreadableStore(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.Close(), "Close()")

	_, err := store.KnownActivityIDs(t.Context(), "rider-a", activity.ProviderWahoo)
	require.ErrorContains(t, err, "reading stored activity ids")
}

// An activity belongs to a target that exists; the foreign key says so.
func TestStoreActivityRefusesAnUnknownTarget(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))

	require.Error(t, storeTestActivity(t, store, "rider-a", 1, 1))
}

// A skip counts its attempts and keeps only the latest observation; a second
// poll sees one row, not two.
func TestRecordActivitySkipCountsAttempts(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")

	require.NoError(t, store.RecordActivitySkip(t.Context(), "rider-a", 7, "HTTP 404", activityNow()), "RecordActivitySkip()")
	later := activityNow().Add(25 * time.Hour)
	require.NoError(t, store.RecordActivitySkip(t.Context(), "rider-a", 7, "HTTP 401", later), "RecordActivitySkip() again")

	skips, err := store.ActivitySkips(t.Context(), "rider-a")
	require.NoError(t, err, "ActivitySkips()")
	assert.Equal(t, []activity.Skip{{ID: 7, Attempts: 2, LastAttempt: later}}, skips)

	var observed string
	require.NoError(t, store.database.QueryRowContext(t.Context(),
		"SELECT observed FROM activity_skips WHERE target_slot = ? AND workout_id = ?", "rider-a", 7).Scan(&observed))
	assert.Equal(t, "HTTP 401", observed)
}

// A skipped activity is not a stored one: it must not reach the read model.
func TestASkippedActivityIsNotAStoredOne(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.RecordActivitySkip(t.Context(), "rider-a", 7, "HTTP 404", activityNow()), "RecordActivitySkip()")

	ids, err := store.KnownActivityIDs(t.Context(), "rider-a", activity.ProviderWahoo)
	require.NoError(t, err, "KnownActivityIDs()")
	assert.Empty(t, ids, "a skip was reported as a known activity")
	stored, err := store.ActivitiesBetween(t.Context(), "rider-a", activityNow().Add(-time.Hour), activityNow().Add(time.Hour), 10)
	require.NoError(t, err, "ActivitiesBetween()")
	assert.Empty(t, stored, "a skip was served as an activity")
}

// A read that succeeds after a skip leaves no trace that would hold it back.
func TestStoreActivityForgetsASkip(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.RecordActivitySkip(t.Context(), "rider-a", 7, "HTTP 404", activityNow()), "RecordActivitySkip()")

	require.NoError(t, storeTestActivity(t, store, "rider-a", 7, 100), "StoreActivity()")

	skips, err := store.ActivitySkips(t.Context(), "rider-a")
	require.NoError(t, err, "ActivitySkips()")
	assert.Empty(t, skips)
}

// A replacement is the whole reading: a listing the account no longer holds is
// gone from it, and one it still holds keeps its listing fields.
func TestReplaceActivityListingsMakesThemWhatTheAccountHolds(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")

	require.NoError(t, store.ReplaceActivityListings(t.Context(), "rider-a", []activity.Listing{
		{ID: 2, Starts: activityNow().Add(time.Hour), TypeID: 15, LocationID: 1},
		{ID: 1, Starts: activityNow(), TypeID: 40, LocationID: 0},
	}, activityNow()), "ReplaceActivityListings()")

	listings, readAt, err := store.ActivityListings(t.Context(), "rider-a")
	require.NoError(t, err, "ActivityListings()")
	assert.Equal(t, activityNow(), readAt, "the reading's time was not kept with it")
	require.Len(t, listings, 2)
	assert.Equal(t, activity.Listing{ID: 1, Starts: activityNow(), TypeID: 40, LocationID: 0}, listings[0],
		"the listings are not oldest first, or lost a listing field")

	require.NoError(t, store.ReplaceActivityListings(t.Context(), "rider-a", []activity.Listing{
		{ID: 2, Starts: activityNow().Add(time.Hour), TypeID: 15, LocationID: 1},
	}, activityNow()), "ReplaceActivityListings()")

	listings, _, err = store.ActivityListings(t.Context(), "rider-a")
	require.NoError(t, err, "ActivityListings()")
	require.Len(t, listings, 1)
	assert.Equal(t, int64(2), listings[0].ID)
}

// The kept listings mirror the account rather than what is left to read, so
// storing an activity leaves its listing in place; only a fresh reading of the
// account takes one away.
func TestStoreActivityLeavesTheListingInPlace(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-b"), "EnsureTargetOwner()")
	pending := []activity.Listing{{ID: 1, Starts: activityNow()}, {ID: 2, Starts: activityNow()}}
	require.NoError(t, store.ReplaceActivityListings(t.Context(), "rider-a", pending, activityNow()), "ReplaceActivityListings()")
	require.NoError(t, store.ReplaceActivityListings(t.Context(), "rider-b", pending, activityNow()), "ReplaceActivityListings()")

	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	listings, readAt, err := store.ActivityListings(t.Context(), "rider-a")
	require.NoError(t, err, "ActivityListings()")
	assert.Equal(t, activityNow(), readAt, "the reading's time was not kept with it")
	assert.Len(t, listings, 2, "a stored activity was dropped from the account's listings")

	others, _, err := store.ActivityListings(t.Context(), "rider-b")
	require.NoError(t, err, "ActivityListings()")
	assert.Len(t, others, 2, "another target's listings were changed")
}

func TestReplaceActivityListingsRefusesWhatItCannotAddress(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")

	require.ErrorContains(t, store.ReplaceActivityListings(t.Context(), "", nil, activityNow()), "is required")
	require.ErrorContains(t,
		store.ReplaceActivityListings(t.Context(), "rider-a", []activity.Listing{{ID: 0}}, activityNow()), "is required")
	require.Error(t,
		store.ReplaceActivityListings(t.Context(), "rider-b", []activity.Listing{{ID: 1}}, activityNow()),
		"an unknown target was accepted")
}

func TestActivityListingsReportsAnUnreadableStore(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.Close(), "Close()")

	_, _, err := store.ActivityListings(t.Context(), "rider-a")
	require.ErrorContains(t, err, "reading activity listings")
}

func TestRecordActivitySkipRefusesWhatItCannotAddress(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")

	require.ErrorContains(t, store.RecordActivitySkip(t.Context(), "", 7, "", activityNow()), "are required")
	require.ErrorContains(t, store.RecordActivitySkip(t.Context(), "rider-a", 0, "", activityNow()), "are required")
	require.Error(t, store.RecordActivitySkip(t.Context(), "rider-b", 7, "", activityNow()), "an unknown target was accepted")
}

func TestActivitySkipsReportsAnUnreadableStore(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.Close(), "Close()")

	_, err := store.ActivitySkips(t.Context(), "rider-a")
	require.ErrorContains(t, err, "reading activity skips")
}

func storeTestActivity(t *testing.T, store *Store, targetID string, id int64, distance float64) error {
	t.Helper()

	return store.StoreActivity(t.Context(), targetID,
		activity.Listing{ID: id, TypeID: 15, LocationID: 1, Starts: activityNow()},
		activity.Summary{
			DistanceMetres: distance, MovingSeconds: 3600, ElapsedSeconds: 3900, AscentMetres: 120,
			Raw: fmt.Appendf(nil, `{"distance_accum":"%g"}`, distance),
		},
		activityNow(),
	)
}

// The window is half-open: an activity starting exactly at from is served, one
// starting exactly at to is not.
func TestActivitiesBetweenServesAHalfOpenWindowNewestFirst(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-b"), "EnsureTargetOwner()")

	from := activityNow()
	for index, starts := range []time.Time{
		from.Add(-time.Hour), from, from.Add(time.Hour), from.Add(2 * time.Hour),
	} {
		require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
			activity.Listing{ID: int64(index + 1), TypeID: 15, LocationID: 1, Starts: starts},
			activity.Summary{
				DistanceMetres: 1000, MovingSeconds: 60, ElapsedSeconds: 90, AscentMetres: 10,
				Raw: []byte(`{}`),
			},
			activityNow(),
		), "StoreActivity()")
	}
	require.NoError(t, storeTestActivity(t, store, "rider-b", 9, 500), "StoreActivity() for another rider")

	stored, err := store.ActivitiesBetween(t.Context(), "rider-a", from, from.Add(2*time.Hour), 5000)
	require.NoError(t, err, "ActivitiesBetween()")
	require.Len(t, stored, 2)
	assert.Equal(t, []int64{3, 2}, []int64{stored[0].ID, stored[1].ID}, "newest first")
	assert.Equal(t, from.Add(time.Hour), stored[0].StartedAt)
	assert.InDelta(t, 1000.0, stored[0].DistanceMetres, 1e-9)
	assert.Equal(t, 15, stored[0].TypeID)
	assert.Equal(t, 1, stored[0].LocationID)
}

func TestActivitiesBetweenHonoursTheLimit(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	stored, err := store.ActivitiesBetween(
		t.Context(), "rider-a", activityNow().Add(-time.Hour), activityNow().Add(time.Hour), 0)
	require.NoError(t, err, "ActivitiesBetween()")
	assert.Empty(t, stored)
}

// A stored activity owes its records until they are written; the sensors a ride
// did not carry are stored as NULL rather than as a zero reading.
func TestStoreActivityRecordsWritesSamplesAndSettlesTheActivity(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	pending, err := store.ActivitiesAwaitingRecords(t.Context(), "rider-a", "wahoo", activity.RecordsVersion, 10)
	require.NoError(t, err, "ActivitiesAwaitingRecords()")
	require.Len(t, pending, 1)
	assert.Equal(t, int64(1), pending[0].ID)
	assert.JSONEq(t, `{"distance_accum":"100"}`, string(pending[0].Summary.Raw))

	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		ChecksumFailed: true,
		Records: []activity.Record{
			{Time: activityNow(), PowerWatts: 240, HasPower: true},
			{Time: activityNow().Add(time.Second)},
		},
	}, activity.RecordsVersion), "StoreActivityRecords()")

	var index int64
	var power, cadence sql.NullFloat64
	require.NoError(t, store.database.QueryRowContext(t.Context(),
		`SELECT record_index, power_watts, cadence_rpm FROM activity_records
		 WHERE target_slot = 'rider-a' AND workout_id = 1 ORDER BY record_index`).Scan(&index, &power, &cadence))
	assert.Zero(t, index)
	assert.True(t, power.Valid)
	assert.InDelta(t, 240.0, power.Float64, 1e-9)
	assert.False(t, cadence.Valid, "an absent sensor must be stored as NULL")

	var state string
	var checksumFailed int
	require.NoError(t, store.database.QueryRowContext(t.Context(),
		`SELECT records_state, fit_checksum_failed FROM activities WHERE target_slot = 'rider-a' AND workout_id = 1`).
		Scan(&state, &checksumFailed))
	assert.Equal(t, "stored", state)
	assert.Equal(t, 1, checksumFailed)

	pending, err = store.ActivitiesAwaitingRecords(t.Context(), "rider-a", "wahoo", activity.RecordsVersion, 10)
	require.NoError(t, err, "ActivitiesAwaitingRecords() again")
	assert.Empty(t, pending, "a settled activity must no longer be awaiting records")
}

// A re-download replaces that activity's samples rather than adding to them.
func TestStoreActivityRecordsReplacesWhatWasThere(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}, {Time: activityNow().Add(time.Second)}},
	}, activity.RecordsVersion), "StoreActivityRecords()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}},
	}, activity.RecordsVersion), "StoreActivityRecords() again")

	var rows int
	require.NoError(t, store.database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM activity_records WHERE target_slot = 'rider-a' AND workout_id = 1`).Scan(&rows))
	assert.Equal(t, 1, rows)
}

// Records are the activity's: removing it removes them, and no other target's.
func TestActivityRecordsCascadeAndStayWithTheirTarget(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-b"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, storeTestActivity(t, store, "rider-b", 1, 200), "StoreActivity()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}},
	}, activity.RecordsVersion), "StoreActivityRecords()")

	pending, err := store.ActivitiesAwaitingRecords(t.Context(), "rider-b", "wahoo", activity.RecordsVersion, 10)
	require.NoError(t, err, "ActivitiesAwaitingRecords()")
	require.Len(t, pending, 1, "another rider's activity was settled")

	_, err = store.database.ExecContext(t.Context(),
		`DELETE FROM activities WHERE target_slot = 'rider-a' AND workout_id = 1`)
	require.NoError(t, err)

	var rows int
	require.NoError(t, store.database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM activity_records`).Scan(&rows))
	assert.Zero(t, rows, "records outlived the activity they belong to")
}

// One stored ride is found by its id alone; another id is not, and neither
// answer reads the rest of the target's rides.
func TestActivityStoredAnswersForOneRide(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 7, 42_000), "StoreActivity()")

	stored, err := store.ActivityStored(t.Context(), "rider-a", 7, activity.ProviderWahoo)
	require.NoError(t, err, "ActivityStored()")
	assert.True(t, stored)
	other, err := store.ActivityStored(t.Context(), "rider-a", 8, activity.ProviderWahoo)
	require.NoError(t, err, "ActivityStored()")
	require.NoError(t, storeZwiftActivity(t, store, "rider-a", 9, activityNow()), "StoreActivity() zwift")
	asWahoo, err := store.ActivityStored(t.Context(), "rider-a", 9, activity.ProviderWahoo)
	require.NoError(t, err, "ActivityStored() across providers")
	assert.False(t, asWahoo, "a Zwift ride is not a stored Wahoo one")
	assert.False(t, other)
}

// The newest rides come first and only limit of them, so a ride recorded today
// is filled before a history still backfilling behind it.
func TestActivitiesAwaitingRecordsIsNewestFirstAndLimited(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	for index, starts := range []time.Time{
		activityNow(), activityNow().Add(-2 * time.Hour), activityNow().Add(-time.Hour),
	} {
		require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
			activity.Listing{ID: int64(index + 1), TypeID: 15, LocationID: 1, Starts: starts},
			activity.Summary{Raw: []byte(`{}`)}, activityNow()), "StoreActivity()")
	}

	pending, err := store.ActivitiesAwaitingRecords(t.Context(), "rider-a", "wahoo", activity.RecordsVersion, 2)
	require.NoError(t, err, "ActivitiesAwaitingRecords()")
	require.Len(t, pending, 2)
	assert.Equal(t, []int64{1, 3}, []int64{pending[0].ID, pending[1].ID}, "newest first")
}

// The listing puts every pending ride ahead of every stale stored one, newest
// first within each group, and a ride already at the current version is left
// out of the stale group entirely. The limit crosses freely from one group
// into the other.
func TestActivitiesAwaitingRecordsListsPendingThenStaleStoredNewestFirst(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")

	for index, starts := range []time.Time{activityNow(), activityNow().Add(-time.Hour)} {
		require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
			activity.Listing{ID: int64(index + 1), TypeID: 15, LocationID: 1, Starts: starts},
			activity.Summary{Raw: []byte(`{}`)}, activityNow()), "StoreActivity()")
	}
	for index, starts := range []time.Time{activityNow().Add(-2 * time.Hour), activityNow().Add(-3 * time.Hour)} {
		id := int64(index + 3)
		require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
			activity.Listing{ID: id, TypeID: 15, LocationID: 1, Starts: starts},
			activity.Summary{Raw: []byte(`{}`)}, activityNow()), "StoreActivity()")
		require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", id, activity.FIT{
			Records: []activity.Record{{Time: activityNow()}},
		}, 0), "StoreActivityRecords()")
	}
	// A fifth ride, already re-read, must not come back a second time.
	require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
		activity.Listing{ID: 5, TypeID: 15, LocationID: 1, Starts: activityNow().Add(-4 * time.Hour)},
		activity.Summary{Raw: []byte(`{}`)}, activityNow()), "StoreActivity()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 5, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}},
	}, activity.RecordsVersion), "StoreActivityRecords()")

	due, err := store.ActivitiesAwaitingRecords(t.Context(), "rider-a", "wahoo", activity.RecordsVersion, 10)
	require.NoError(t, err, "ActivitiesAwaitingRecords()")
	assert.Equal(t, []int64{1, 2, 3, 4}, idsOf(due), "pending newest first, then stale newest first")

	limited, err := store.ActivitiesAwaitingRecords(t.Context(), "rider-a", "wahoo", activity.RecordsVersion, 3)
	require.NoError(t, err, "ActivitiesAwaitingRecords() limited")
	assert.Equal(t, []int64{1, 2, 3}, idsOf(limited), "the limit crosses from pending into the stale group")
}

func idsOf(pending []activity.PendingActivity) []int64 {
	ids := make([]int64, len(pending))
	for i, p := range pending {
		ids[i] = p.ID
	}

	return ids
}

// An undecodable file is recorded as such so no later poll downloads it again.
func TestMarkActivityUnreadableTakesItOutOfThePendingSet(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	require.NoError(t, store.MarkActivityUnreadable(t.Context(), "rider-a", 1), "MarkActivityUnreadable()")

	pending, err := store.ActivitiesAwaitingRecords(t.Context(), "rider-a", "wahoo", activity.RecordsVersion, 10)
	require.NoError(t, err, "ActivitiesAwaitingRecords()")
	assert.Empty(t, pending)

	var state string
	require.NoError(t, store.database.QueryRowContext(t.Context(),
		`SELECT records_state FROM activities WHERE target_slot = 'rider-a' AND workout_id = 1`).Scan(&state))
	assert.Equal(t, "unreadable", state)
}

func TestActivityRecordWritesReportAnUnreadableStore(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.Close(), "Close()")

	_, err := store.ActivitiesAwaitingRecords(t.Context(), "rider-a", "wahoo", activity.RecordsVersion, 10)
	require.ErrorContains(t, err, "reading activities awaiting records")
	require.Error(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{}, activity.RecordsVersion))
	require.ErrorContains(t, store.MarkActivityUnreadable(t.Context(), "rider-a", 1), "marking an activity unreadable")
}

func TestActivitiesBetweenReportsAnUnreadableStore(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.Close(), "Close()")

	_, err := store.ActivitiesBetween(t.Context(), "rider-a", activityNow(), activityNow().Add(time.Hour), 10)
	require.ErrorContains(t, err, "reading stored activities")
}

func TestActivityRecordWritesRefuseInvalidInputs(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))

	_, err := store.ActivitiesAwaitingRecords(t.Context(), "", "wahoo", activity.RecordsVersion, 10)
	require.ErrorContains(t, err, "target and a positive limit")
	_, err = store.ActivitiesAwaitingRecords(t.Context(), "rider-a", "wahoo", activity.RecordsVersion, 0)
	require.ErrorContains(t, err, "target and a positive limit")
	_, err = store.ActivitiesAwaitingRecords(t.Context(), "rider-a", "wahoo", activity.RecordsVersion, -1)
	require.ErrorContains(t, err, "target and a positive limit")

	require.ErrorContains(t, store.StoreActivityRecords(t.Context(), "", 1, activity.FIT{}, activity.RecordsVersion), "target and an activity id")
	require.ErrorContains(t, store.StoreActivityRecords(t.Context(), "rider-a", 0, activity.FIT{}, activity.RecordsVersion), "target and an activity id")

	require.ErrorContains(t, store.MarkActivityUnreadable(t.Context(), "", 1), "target and an activity id")
	require.ErrorContains(t, store.MarkActivityUnreadable(t.Context(), "rider-a", 0), "target and an activity id")
}

// A calibration pools every target's rides, in the order they were ridden.
func TestActivityRidesReadsEveryTargetsRidesOldestFirst(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-b"), "EnsureTargetOwner()")

	for index, starts := range []time.Time{
		activityNow().Add(time.Hour), activityNow(), activityNow().Add(2 * time.Hour),
	} {
		require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
			activity.Listing{ID: int64(index + 1), TypeID: 15, LocationID: 1, Starts: starts},
			activity.Summary{
				DistanceMetres: 30000, MovingSeconds: 4500, ElapsedSeconds: 4800, AscentMetres: 300,
				Raw: []byte(`{}`),
			},
			activityNow()), "StoreActivity()")
	}
	require.NoError(t, store.StoreActivity(t.Context(), "rider-b",
		activity.Listing{ID: 9, TypeID: 15, LocationID: 1, Starts: activityNow().Add(-time.Hour)},
		activity.Summary{DistanceMetres: 20000, MovingSeconds: 3600, AscentMetres: 100, Raw: []byte(`{}`)},
		activityNow()), "StoreActivity() for another rider")

	rides, err := store.ActivityRides(t.Context(), time.Time{}, cyclingTypes())
	require.NoError(t, err, "ActivityRides()")
	require.Len(t, rides, 4)
	assert.Equal(t, activityNow().Add(-time.Hour), rides[0].StartedAt, "oldest first")
	assert.InDelta(t, 20000.0, rides[0].DistanceMetres, 1e-9, "the other rider's ride is pooled in")
	assert.InDelta(t, 4500.0, rides[3].MovingSeconds, 1e-9)
	assert.InDelta(t, 300.0, rides[3].AscentMetres, 1e-9)
}

// cyclingTypes is the outdoor human-powered set a calibration reads with, named
// here so a corpus test says which rides it expects rather than a bare list.
func cyclingTypes() []int {
	return []int{0, 11, 13, 14, 15, 16}
}

// A calibration reads a trailing window, so the corpus it fits is bounded by
// the store rather than by the whole accumulated history.
func TestActivityRidesReadsOnlyFromTheGivenBound(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")

	for index, starts := range []time.Time{
		activityNow().AddDate(-2, 0, 0), activityNow().AddDate(0, -1, 0), activityNow(),
	} {
		require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
			activity.Listing{ID: int64(index + 1), TypeID: 15, LocationID: 1, Starts: starts},
			activity.Summary{
				DistanceMetres: 30000, MovingSeconds: 4500, ElapsedSeconds: 4800, AscentMetres: 300,
				Raw: []byte(`{}`),
			},
			activityNow()), "StoreActivity()")
	}

	rides, err := store.ActivityRides(t.Context(), activityNow().AddDate(0, -12, 0), cyclingTypes())
	require.NoError(t, err, "ActivityRides()")
	require.Len(t, rides, 2, "the ride behind the bound is not read")
	assert.Equal(t, activityNow().AddDate(0, -1, 0), rides[0].StartedAt, "oldest inside the bound first")

	all, err := store.ActivityRides(t.Context(), time.Time{}, cyclingTypes())
	require.NoError(t, err, "ActivityRides() over all history")
	assert.Len(t, all, 3, "a zero bound reads every ride")
}

// An indoor trainer ride is stored and served like any other, but it prices no
// outdoor pace, so the corpus a calibration reads leaves it out.
func TestActivityRidesReadsOnlyTheGivenWorkoutTypes(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")

	for index, workoutType := range []int{15, 61, 13} {
		require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
			activity.Listing{
				ID: int64(index + 1), TypeID: workoutType, LocationID: 1,
				Starts: activityNow().Add(time.Duration(index) * time.Hour),
			},
			activity.Summary{
				DistanceMetres: 30000, MovingSeconds: 4500, ElapsedSeconds: 4800, AscentMetres: 300,
				Raw: []byte(`{}`),
			},
			activityNow()), "StoreActivity()")
	}

	rides, err := store.ActivityRides(t.Context(), time.Time{}, cyclingTypes())
	require.NoError(t, err, "ActivityRides()")
	assert.Len(t, rides, 2, "the indoor trainer ride must not be in the corpus")

	stored, err := store.ActivitiesBetween(t.Context(), "rider-a",
		activityNow().Add(-time.Hour), activityNow().Add(4*time.Hour), 10)
	require.NoError(t, err, "ActivitiesBetween()")
	assert.Len(t, stored, 3, "every stored ride is still served to a rider's own log")
}

// A corpus of every type is not something a caller can ask for by omission:
// naming no type reads no ride rather than all of them.
func TestActivityRidesReadNothingForAnEmptyTypeSet(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
		activity.Listing{ID: 1, TypeID: 15, LocationID: 1, Starts: activityNow()},
		activity.Summary{DistanceMetres: 30000, MovingSeconds: 4500, AscentMetres: 300, Raw: []byte(`{}`)},
		activityNow()), "StoreActivity()")

	rides, err := store.ActivityRides(t.Context(), time.Time{}, nil)
	require.NoError(t, err, "ActivityRides()")
	assert.Empty(t, rides)
}

func TestActivityRidesReportsAnUnreadableStore(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.Close(), "Close()")

	_, err := store.ActivityRides(t.Context(), time.Time{}, cyclingTypes())
	require.ErrorContains(t, err, "reading activities for calibration")
}

// RecordedRides pools every target's rides once their samples are stored,
// regardless of workout type, and leaves out a ride still awaiting records.
func TestRecordedRidesReadsEveryTargetsStoredRide(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-b"), "EnsureTargetOwner()")

	require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
		activity.Listing{ID: 1, TypeID: 15, LocationID: 1, Starts: activityNow()},
		activity.Summary{AscentMetres: 300, Raw: []byte(`{}`)}, activityNow()), "StoreActivity()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}},
	}, activity.RecordsVersion), "StoreActivityRecords()")

	require.NoError(t, store.StoreActivity(t.Context(), "rider-b",
		activity.Listing{ID: 2, TypeID: 61, LocationID: 1, Starts: activityNow()},
		activity.Summary{AscentMetres: 50, DistanceMetres: 30000, MovingSeconds: 3600, Raw: []byte(`{}`)}, activityNow()),
		"StoreActivity() an indoor ride")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-b", 2, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}},
	}, activity.RecordsVersion), "StoreActivityRecords()")

	// Awaiting records: left out, since it has no samples to walk.
	require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
		activity.Listing{ID: 3, TypeID: 15, LocationID: 1, Starts: activityNow()},
		activity.Summary{AscentMetres: 900, Raw: []byte(`{}`)}, activityNow()), "StoreActivity() pending")

	rides, err := store.RecordedRides(t.Context())
	require.NoError(t, err, "RecordedRides()")
	require.Len(t, rides, 2, "an indoor ride counts and a pending one does not")
	assert.Equal(t, RecordedRide{TargetID: "rider-a", WorkoutID: 1, AscentMetres: 300}, rides[0])
	assert.Equal(t, RecordedRide{
		TargetID: "rider-b", WorkoutID: 2, AscentMetres: 50, DistanceMetres: 30000, MovingSeconds: 3600,
	}, rides[1])
}

func TestRecordedRidesReportsAnUnreadableStore(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.Close(), "Close()")

	_, err := store.RecordedRides(t.Context())
	require.ErrorContains(t, err, "reading recorded activities")
}

// The record series reads back every sample, positioned or not, in record order.
func TestActivityRecordSeriesReadsBackUnpositionedSamples(t *testing.T) {
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{
			{Time: activityNow(), Latitude: 49.0, Longitude: 8.4, AltitudeMetres: 110, HasPosition: true, HasAltitude: true},
			{Time: activityNow().Add(time.Second), HeartRateBPM: 140, HasHeartRate: true},
		},
	}, activity.RecordsVersion), "StoreActivityRecords()")

	series, err := store.ActivityRecordSeries(t.Context(), "rider-a", 1)
	require.NoError(t, err, "ActivityRecordSeries()")
	require.Len(t, series, 2, "the sample without a position is still a record")
	assert.InDelta(t, 110.0, series[0].AltitudeMetres.Value, 1e-9)
	assert.True(t, series[0].AltitudeMetres.Known)
	assert.InDelta(t, 49.0, series[0].Latitude.Value, 1e-9)
	assert.InDelta(t, 8.4, series[0].Longitude.Value, 1e-9)
	assert.False(t, series[1].Latitude.Known, "a sample without a position has no coordinate")
	assert.InDelta(t, 140.0, series[1].HeartRateBPM.Value, 1e-9)
	assert.False(t, series[1].EstimatedPowerWatts.Known, "no estimate has been stored")
}

// The track reads back the samples that carried a position, in record order,
// and belongs to the target whose account recorded it.
func TestActivityTrackReadsBackPositionedSamples(t *testing.T) {
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-b"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{
			{Time: activityNow(), Latitude: 49.0, Longitude: 8.4, AltitudeMetres: 110, HasPosition: true, HasAltitude: true},
			{Time: activityNow().Add(time.Second)},
			{Time: activityNow().Add(2 * time.Second), Latitude: 49.1, Longitude: 8.5, HasPosition: true},
		},
	}, activity.RecordsVersion), "StoreActivityRecords()")

	track, err := store.ActivityTrack(t.Context(), "rider-a", 1)
	require.NoError(t, err, "ActivityTrack()")
	require.Len(t, track, 2, "the sample without a position belongs to no track")
	assert.Equal(t, activityNow(), track[0].Time)
	assert.InDelta(t, 49.0, track[0].Latitude, 1e-9)
	assert.InDelta(t, 8.4, track[0].Longitude, 1e-9)
	assert.InDelta(t, 110.0, track[0].AltitudeMetres, 1e-9)
	assert.True(t, track[0].HasAltitude)
	assert.False(t, track[1].HasAltitude, "a sample without an altitude must not read as ground level")

	other, err := store.ActivityTrack(t.Context(), "rider-b", 1)
	require.NoError(t, err, "ActivityTrack() for another target")
	assert.Empty(t, other, "another target's activity id must read as no track")
}

// The series read back is indexed with the track: the same positioned samples,
// in the same order, carrying what each of them recorded and nothing where it
// recorded nothing.
func TestActivitySeriesIsIndexedWithTheTrack(t *testing.T) {
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{
			{
				Time: activityNow(), Latitude: 49.0, Longitude: 8.4, HasPosition: true,
				HeartRateBPM: 128, HasHeartRate: true, DistanceMetres: 0, HasDistance: true,
			},
			{Time: activityNow().Add(time.Second), HeartRateBPM: 130, HasHeartRate: true},
			{
				Time: activityNow().Add(2 * time.Second), Latitude: 49.1, Longitude: 8.5, HasPosition: true,
				CadenceRPM: 84, HasCadence: true, DistanceMetres: 20, HasDistance: true,
			},
		},
	}, activity.RecordsVersion), "StoreActivityRecords()")

	track, err := store.ActivityTrack(t.Context(), "rider-a", 1)
	require.NoError(t, err, "ActivityTrack()")
	rows, err := store.ActivitySeries(t.Context(), "rider-a", 1)
	require.NoError(t, err, "ActivitySeries()")
	require.Len(t, rows, len(track), "one row per coordinate of the track")
	assert.Equal(t, activityNow(), rows[0].Time)
	assert.InDelta(t, 128.0, rows[0].HeartRateBPM.Value, 1e-9)
	assert.False(t, rows[1].HeartRateBPM.Known, "the second positioned sample carried no heart rate")
	assert.InDelta(t, 84.0, rows[1].CadenceRPM.Value, 1e-9)
	assert.InDelta(t, 20.0, rows[1].DistanceMetres.Value, 1e-9)

	other, err := store.ActivitySeries(t.Context(), "rider-b", 1)
	require.NoError(t, err, "ActivitySeries() for another target")
	assert.Empty(t, other, "another target's activity id must read as no samples")
}

// The device's own speed, grade and cumulative calories, ascent and descent
// round-trip through storage like every other sensor: present where a record
// carried them, null where it did not.
func TestActivitySeriesCarriesSpeedGradeCaloriesAscentAndDescent(t *testing.T) {
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{
			{
				Time: activityNow(), Latitude: 49.0, Longitude: 8.4, HasPosition: true,
				SpeedMS: 8.5, HasSpeed: true, GradePercent: 3.2, HasGrade: true,
				CaloriesKcal: 320, HasCalories: true, AscentMetres: 120, HasAscent: true,
				DescentMetres: 45, HasDescent: true,
				TargetPowerWatts: 200, HasTargetPower: true,
			},
			{Time: activityNow().Add(time.Second), Latitude: 49.1, Longitude: 8.5, HasPosition: true},
		},
	}, activity.RecordsVersion), "StoreActivityRecords()")

	rows, err := store.ActivitySeries(t.Context(), "rider-a", 1)
	require.NoError(t, err, "ActivitySeries()")
	require.Len(t, rows, 2)
	assert.Equal(t, activity.Reading{Value: 8.5, Known: true}, rows[0].SpeedMS)
	assert.Equal(t, activity.Reading{Value: 3.2, Known: true}, rows[0].GradePercent)
	assert.Equal(t, activity.Reading{Value: 320, Known: true}, rows[0].CaloriesKcal)
	assert.Equal(t, activity.Reading{Value: 120, Known: true}, rows[0].AscentMetres)
	assert.Equal(t, activity.Reading{Value: 45, Known: true}, rows[0].DescentMetres)
	assert.Equal(t, activity.Reading{Value: 200, Known: true}, rows[0].TargetPowerWatts)
	assert.False(t, rows[1].SpeedMS.Known, "a record without the field must read back null")
	assert.False(t, rows[1].GradePercent.Known)
	assert.False(t, rows[1].CaloriesKcal.Known)
	assert.False(t, rows[1].AscentMetres.Known)
	assert.False(t, rows[1].DescentMetres.Known)
	assert.False(t, rows[1].TargetPowerWatts.Known)
}

func TestActivitySeriesReportsAnUnreadableStore(t *testing.T) {
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.Close(), "Close()")

	_, err := store.ActivitySeries(t.Context(), "rider-a", 1)
	require.ErrorContains(t, err, "reading an activity series")
}

// The state read is what tells a ride still awaiting its samples from one that
// stored none, and either from a ride this target does not have at all.
func TestActivityRecordsStateTellsPendingFromStored(t *testing.T) {
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-b"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	state, typeID, found, err := store.ActivityRecordsState(t.Context(), "rider-a", 1)
	require.NoError(t, err, "ActivityRecordsState()")
	require.True(t, found)
	assert.Equal(t, activity.RecordsPending, state, "a stored summary owes its samples")
	assert.Equal(t, 15, typeID, "the workout type the summary was stored with")

	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}},
	}, activity.RecordsVersion), "StoreActivityRecords()")
	state, _, found, err = store.ActivityRecordsState(t.Context(), "rider-a", 1)
	require.NoError(t, err, "ActivityRecordsState()")
	require.True(t, found)
	assert.Equal(t, activity.RecordsStored, state)

	require.NoError(t, store.MarkActivityUnreadable(t.Context(), "rider-a", 1), "MarkActivityUnreadable()")
	state, _, _, err = store.ActivityRecordsState(t.Context(), "rider-a", 1)
	require.NoError(t, err, "ActivityRecordsState()")
	assert.Equal(t, activity.RecordsUnreadable, state)

	_, _, found, err = store.ActivityRecordsState(t.Context(), "rider-b", 1)
	require.NoError(t, err, "ActivityRecordsState() for another target")
	assert.False(t, found, "another target's activity id is a ride this one does not have")

	require.NoError(t, store.Close(), "Close()")
	_, _, _, err = store.ActivityRecordsState(t.Context(), "rider-a", 1)
	require.ErrorContains(t, err, "reading an activity records state")
}

func TestActivityMovingSecondsForReadsAStoredTotal(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	movingSeconds, err := store.ActivityMovingSecondsFor(t.Context(), "rider-a", []int64{1, 2})
	require.NoError(t, err, "ActivityMovingSecondsFor()")
	require.Contains(t, movingSeconds, int64(1))
	assert.InDelta(t, 3600, movingSeconds[1], 1e-9)
	assert.NotContains(t, movingSeconds, int64(2), "an activity not stored is simply absent")

	require.NoError(t, store.Close(), "Close()")
	_, err = store.ActivityMovingSecondsFor(t.Context(), "rider-a", []int64{1})
	require.ErrorContains(t, err, "reading activities' moving time")
}

// ActivityCaloriesAccum decodes only the one field it names out of the stored
// raw summary, and reports absent for a ride that never gave one at all.
func TestActivityCaloriesAccumReadsTheOneFieldItNames(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")

	require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
		activity.Listing{ID: 1, TypeID: 15, LocationID: 1, Starts: activityNow()},
		activity.Summary{AscentMetres: 100, Raw: []byte(`{"calories_accum":"1773.0","other_field":"ignored"}`)},
		activityNow()), "StoreActivity()")
	require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
		activity.Listing{ID: 2, TypeID: 15, LocationID: 1, Starts: activityNow()},
		activity.Summary{AscentMetres: 100, Raw: []byte(`{}`)}, activityNow()), "StoreActivity() no calories")

	kcal, ok, err := store.ActivityCaloriesAccum(t.Context(), "rider-a", 1)
	require.NoError(t, err, "ActivityCaloriesAccum()")
	require.True(t, ok)
	assert.InDelta(t, 1773, kcal, 1e-9)

	_, ok, err = store.ActivityCaloriesAccum(t.Context(), "rider-a", 2)
	require.NoError(t, err, "ActivityCaloriesAccum() no calories")
	assert.False(t, ok)

	_, ok, err = store.ActivityCaloriesAccum(t.Context(), "rider-a", 3)
	require.NoError(t, err, "ActivityCaloriesAccum() unknown ride")
	assert.False(t, ok)

	require.NoError(t, store.Close(), "Close()")
	_, _, err = store.ActivityCaloriesAccum(t.Context(), "rider-a", 1)
	require.ErrorContains(t, err, "reading an activity's raw summary")
}

// ActivityProviderSummary hands back which provider recorded the ride and the
// document that provider wrote, and says nothing at all about a ride this
// target does not have.
func TestActivityProviderSummaryNamesTheProviderAndItsDocument(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.StoreActivity(t.Context(), "rider-a",
		activity.Listing{
			ID: 1, TypeID: wahoo.WorkoutTypeBikingIndoorVirtual, Starts: activityNow(),
			Provider: activity.ProviderZwift,
		},
		activity.Summary{Raw: []byte(`{"worldId":9}`)}, activityNow()), "StoreActivity()")

	provider, summary, err := store.ActivityProviderSummary(t.Context(), "rider-a", 1)
	require.NoError(t, err, "ActivityProviderSummary()")
	assert.Equal(t, activity.ProviderZwift, provider)
	assert.JSONEq(t, `{"worldId":9}`, string(summary))

	provider, summary, err = store.ActivityProviderSummary(t.Context(), "rider-a", 2)
	require.NoError(t, err, "ActivityProviderSummary() unknown ride")
	assert.Empty(t, provider)
	assert.Empty(t, summary)

	require.NoError(t, store.Close(), "Close()")
	_, _, err = store.ActivityProviderSummary(t.Context(), "rider-a", 1)
	require.ErrorContains(t, err, "reading an activity's provider summary")
}

// fullTestSession is every session figure a device could report, known and
// distinct, so a round trip that dropped or swapped a column shows up.
func fullTestSession() activity.Session {
	known := func(value float64) activity.Reading { return activity.Reading{Value: value, Known: true} }

	return activity.Session{
		MaxSpeedKmh:               known(58.4),
		AverageSpeedKmh:           known(27.1),
		DistanceMetres:            known(50_000),
		TimerSeconds:              known(3_600),
		ElapsedSeconds:            known(3_900),
		AscentMetres:              known(800),
		DescentMetres:             known(790),
		CaloriesKcal:              known(1_500),
		AverageHeartRateBPM:       known(142),
		MaxHeartRateBPM:           known(178),
		MinHeartRateBPM:           known(88),
		AverageCadenceRPM:         known(84),
		MaxCadenceRPM:             known(120),
		AveragePowerWatts:         known(190),
		MaxPowerWatts:             known(720),
		NormalizedPowerWatts:      known(205),
		ThresholdPowerWatts:       known(250),
		AverageTemperatureCelsius: known(19.5),
		MaxTemperatureCelsius:     known(28),
		AverageGradePercent:       known(1.8),
		MaxPositiveGradePercent:   known(14.2),
		MaxNegativeGradePercent:   known(-12.6),
		MinAltitudeMetres:         known(120),
		MaxAltitudeMetres:         known(980),
		AverageAltitudeMetres:     known(410),
		Sport:                     "cycling",
		SubSport:                  "road",
		HeartRateZoneSeconds:      []float64{60, 300, 1200, 1500, 540},
		HeartRateZoneHighBPM:      []float64{114, 133, 152, 171, 190},
		PowerZoneSeconds:          []float64{120, 900, 1800, 600, 180},
		PowerZoneHighWatts:        []float64{137, 187, 225, 262, 337},
	}
}

// Storing a FIT whose Session carries readings must round-trip every one of
// them, including the zone tables, and must replace the ride's summary
// totals with the device's own.
func TestStoreActivityRecordsStoresSessionAndAppliesTotals(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	session := fullTestSession()
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}},
		Session: session,
	}, activity.RecordsVersion), "StoreActivityRecords()")

	sessions, err := store.ActivitySessions(t.Context(), "rider-a")
	require.NoError(t, err, "ActivitySessions()")
	require.Contains(t, sessions, int64(1))
	assert.Equal(t, session, sessions[1])

	stored, err := store.ActivitiesBetween(
		t.Context(), "rider-a", activityNow().Add(-time.Hour), activityNow().Add(time.Hour), 10)
	require.NoError(t, err, "ActivitiesBetween()")
	require.Len(t, stored, 1)
	assert.InDelta(t, session.DistanceMetres.Value, stored[0].DistanceMetres, 1e-9)
	assert.InDelta(t, session.TimerSeconds.Value, stored[0].MovingSeconds, 1e-9)
	assert.InDelta(t, session.ElapsedSeconds.Value, stored[0].ElapsedSeconds, 1e-9)
	assert.InDelta(t, session.AscentMetres.Value, stored[0].AscentMetres, 1e-9)
}

// A file that only carries some session figures must leave the summary's
// totals alone for whichever of the four it did not carry, and the columns it
// never carried must read back unknown rather than zero.
func TestStoreActivityRecordsPartialSessionKeepsUnknownTotals(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	session := activity.Session{AverageHeartRateBPM: activity.Reading{Value: 150, Known: true}}
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}},
		Session: session,
	}, activity.RecordsVersion), "StoreActivityRecords()")

	sessions, err := store.ActivitySessions(t.Context(), "rider-a")
	require.NoError(t, err, "ActivitySessions()")
	stored, ok := sessions[1]
	require.True(t, ok)
	assert.InDelta(t, 150.0, stored.AverageHeartRateBPM.Value, 1e-9)
	assert.False(t, stored.DistanceMetres.Known, "an uncarried figure must read back unknown")
	assert.Nil(t, stored.HeartRateZoneSeconds, "an uncarried zone table must read back nil")
	assert.Nil(t, stored.PowerZoneHighWatts, "an uncarried zone table must read back nil")

	rides, err := store.ActivitiesBetween(
		t.Context(), "rider-a", activityNow().Add(-time.Hour), activityNow().Add(time.Hour), 10)
	require.NoError(t, err, "ActivitiesBetween()")
	require.Len(t, rides, 1)
	assert.InDelta(t, 100.0, rides[0].DistanceMetres, 1e-9, "the summary's own distance must stand")
	assert.InDelta(t, 3600.0, rides[0].MovingSeconds, 1e-9, "the summary's own moving time must stand")
	assert.InDelta(t, 3900.0, rides[0].ElapsedSeconds, 1e-9, "the summary's own elapsed time must stand")
	assert.InDelta(t, 120.0, rides[0].AscentMetres, 1e-9, "the summary's own ascent must stand")
}

// A re-download whose file no longer carries a session must drop the stored
// row, leaving the totals a prior session applied untouched.
func TestStoreActivityRecordsClearsSessionWhenFileHasNone(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}},
		Session: fullTestSession(),
	}, activity.RecordsVersion), "StoreActivityRecords()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}},
	}, activity.RecordsVersion), "StoreActivityRecords() again with no session")

	sessions, err := store.ActivitySessions(t.Context(), "rider-a")
	require.NoError(t, err, "ActivitySessions()")
	assert.NotContains(t, sessions, int64(1), "a file with no session must leave no row")

	rides, err := store.ActivitiesBetween(
		t.Context(), "rider-a", activityNow().Add(-time.Hour), activityNow().Add(time.Hour), 10)
	require.NoError(t, err, "ActivitiesBetween()")
	require.Len(t, rides, 1)
	assert.InDelta(t, 50_000.0, rides[0].DistanceMetres, 1e-9, "the earlier session's totals must stand")
}

// The session row belongs to its activity: deleting the activity takes it too.
func TestActivitySessionCascadesWithTheActivity(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{{Time: activityNow()}},
		Session: fullTestSession(),
	}, activity.RecordsVersion), "StoreActivityRecords()")

	_, err := store.database.ExecContext(t.Context(),
		`DELETE FROM activities WHERE target_slot = 'rider-a' AND workout_id = 1`)
	require.NoError(t, err)

	var rows int
	require.NoError(t, store.database.QueryRowContext(t.Context(),
		`SELECT COUNT(*) FROM activity_session`).Scan(&rows))
	assert.Zero(t, rows, "the session outlived the activity it belongs to")
}

// A target with no stored sessions has an empty map, not an error.
func TestActivitySessionsIsEmptyForATargetWithNone(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	sessions, err := store.ActivitySessions(t.Context(), "rider-a")
	require.NoError(t, err, "ActivitySessions()")
	assert.Empty(t, sessions)
}

func TestNullJSONDropsATableItCannotEncode(t *testing.T) {
	t.Parallel()
	assert.False(t, nullJSON([]float64{math.NaN()}).Valid)
	assert.Equal(t, "[1,2]", nullJSON([]float64{1, 2}).String)
}

func TestActivitySessionsRejectsACorruptZoneTable(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1,
		activity.FIT{Session: fullTestSession()}, activity.RecordsVersion), "StoreActivityRecords()")
	_, err := store.database.ExecContext(t.Context(),
		"UPDATE activity_session SET heart_rate_zone_seconds_json = 'nope' WHERE workout_id = 1")
	require.NoError(t, err)

	_, err = store.ActivitySessions(t.Context(), "rider-a")
	require.ErrorContains(t, err, "zone table")
}

// A re-read replaces what a derivation was worked out from, so the row goes
// with the samples and the next derivation lists the ride again.
func TestStoreActivityRecordsClearsTheDerivedRow(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	fit := activity.FIT{Records: []activity.Record{{Time: activityNow(), PowerWatts: 240, HasPower: true}}}
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, fit, activity.RecordsVersion),
		"StoreActivityRecords()")
	require.NoError(t, store.StoreActivityMetrics(t.Context(), "rider-a", 1, derivedMetrics(testInputs(), testCoefficients())),
		"StoreActivityMetrics()")

	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, fit, activity.RecordsVersion+1),
		"StoreActivityRecords() again")

	read, err := store.ActivityMetrics(t.Context(), "rider-a")
	require.NoError(t, err, "ActivityMetrics()")
	assert.NotContains(t, read, int64(1))
	awaiting, err := store.ActivitiesAwaitingDerivation(t.Context(), "rider-a", testInputs(), testCoefficients())
	require.NoError(t, err, "ActivitiesAwaitingDerivation()")
	assert.Equal(t, []int64{1}, awaiting)
}

func TestStoreActivityRecordsReportsAMetricsRowItCannotClear(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	_, err := store.database.ExecContext(t.Context(), "DROP TABLE activity_metrics")
	require.NoError(t, err)

	err = store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{}, activity.RecordsVersion)
	require.ErrorContains(t, err, "clearing prior activity metrics")
}

// storeZwiftActivity records one indoor ride as the Zwift poll does: the
// virtual-cycling workout type, under the Zwift provider.
func storeZwiftActivity(t *testing.T, store *Store, targetID string, id int64, starts time.Time) error {
	t.Helper()

	return store.StoreActivity(t.Context(), targetID,
		activity.Listing{
			ID: id, TypeID: wahoo.WorkoutTypeBikingIndoorVirtual, Starts: starts,
			Provider: activity.ProviderZwift,
		},
		activity.Summary{DistanceMetres: 30_000, MovingSeconds: 3600, ElapsedSeconds: 3600, Raw: []byte(`{}`)},
		activityNow(),
	)
}

// Every activity stored before the provider column existed came from Wahoo, and
// a caller that names none still means Wahoo.
func TestStoreActivityDefaultsToTheWahooProvider(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	var provider string
	require.NoError(t, store.database.QueryRowContext(t.Context(),
		`SELECT provider FROM activities WHERE target_slot = 'rider-a' AND workout_id = 1`).Scan(&provider))
	assert.Equal(t, activity.ProviderWahoo, provider)

	stored, err := store.ActivitiesBetween(
		t.Context(), "rider-a", activityNow().Add(-time.Hour), activityNow().Add(time.Hour), 10)
	require.NoError(t, err, "ActivitiesBetween()")
	require.Len(t, stored, 1)
	assert.Equal(t, activity.ProviderWahoo, stored[0].Provider, "the provider is served with the ride")
}

// Two id spaces share the activity key. A collision is refused rather than
// allowed to overwrite the other provider's ride.
func TestStoreActivityRefusesAnotherProvidersRow(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	err := storeZwiftActivity(t, store, "rider-a", 1, activityNow())
	require.ErrorIs(t, err, ErrActivityProviderConflict)

	var provider string
	require.NoError(t, store.database.QueryRowContext(t.Context(),
		`SELECT provider FROM activities WHERE target_slot = 'rider-a' AND workout_id = 1`).Scan(&provider))
	assert.Equal(t, activity.ProviderWahoo, provider, "the stored ride was overwritten")
}

// SQLite counts every row an UPDATE touches, changed or not, so a store repeated
// unchanged within the same second is idempotent rather than a provider conflict.
func TestStoreActivityRepeatedUnchangedIsNotAProviderConflict(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity() again, unchanged")
}

// A Zwift ride replaces the head unit's copy of the same ride, and everything
// derived from that copy goes with it. The kept listings do not: those mirror
// the account, and the poll drops the copy from them on its own.
func TestDeleteTrainerCopyRemovesTheWahooRideAndItsDerivedRows(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeIndoorWahooActivity(t, store, "rider-a", 1), "StoreActivity()")
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 1, activity.FIT{
		Records: []activity.Record{{Time: activityNow(), PowerWatts: 200, HasPower: true}},
	}, activity.RecordsVersion), "StoreActivityRecords()")
	require.NoError(t, store.ReplaceActivityListings(t.Context(), "rider-a",
		[]activity.Listing{{ID: 1, TypeID: 15, Starts: activityNow()}}, activityNow()), "ReplaceActivityListings()")

	removed, err := store.DeleteTrainerCopy(t.Context(), "rider-a", activityNow().Add(30*time.Second), time.Minute, wahoo.IndoorWorkoutTypes())
	require.NoError(t, err, "DeleteTrainerCopy()")
	assert.Equal(t, 1, removed, "the copy went")

	assert.Zero(t, countRows(t, store, `SELECT COUNT(*) FROM activities WHERE target_slot = 'rider-a'`))
	assert.Zero(t, countRows(t, store, `SELECT COUNT(*) FROM activity_records WHERE target_slot = 'rider-a'`),
		"the copy's samples went with it")
	assert.Equal(t, 1, countRows(t, store, `SELECT COUNT(*) FROM activity_listings WHERE target_slot = 'rider-a'`),
		"the kept listings mirror the account and must stay")
}

// storeIndoorWahooActivity stores a Wahoo ride of the trainer type the head
// unit records a Zwift session under.
func storeIndoorWahooActivity(t *testing.T, store *Store, targetID string, id int64) error {
	t.Helper()

	return store.StoreActivity(t.Context(), targetID,
		activity.Listing{ID: id, TypeID: wahoo.WorkoutTypeBikingIndoorVirtual, LocationID: 1, Starts: activityNow()},
		activity.Summary{DistanceMetres: 100, MovingSeconds: 3600, ElapsedSeconds: 3900, Raw: []byte(`{}`)},
		activityNow(),
	)
}

// An outdoor ride that happens to start in the window is another ride, never a
// copy: only an indoor type can be the head unit's recording of a trainer session.
func TestDeleteTrainerCopyLeavesAnOutdoorRideInTheWindow(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity() outdoor type 15")

	removed, err := store.DeleteTrainerCopy(t.Context(), "rider-a", activityNow(), time.Minute, wahoo.IndoorWorkoutTypes())
	require.NoError(t, err, "DeleteTrainerCopy()")
	assert.Zero(t, removed)
}

// Each poll compares its listing against its own provider's ids alone, so an
// id another provider happens to hold reaches the upsert and fails there.
func TestKnownActivityIDsAreScopedToOneProvider(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, storeZwiftActivity(t, store, "rider-a", 7, activityNow()), "StoreActivity() zwift")

	wahooIDs, err := store.KnownActivityIDs(t.Context(), "rider-a", activity.ProviderWahoo)
	require.NoError(t, err)
	assert.Equal(t, []int64{1}, wahooIDs)
	zwiftIDs, err := store.KnownActivityIDs(t.Context(), "rider-a", activity.ProviderZwift)
	require.NoError(t, err)
	assert.Equal(t, []int64{7}, zwiftIDs)
}

// A ride outside the window is another ride, not another recording of this one.
func TestDeleteTrainerCopyLeavesARideOutsideTheWindow(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")

	removed, err := store.DeleteTrainerCopy(t.Context(), "rider-a", activityNow().Add(10*time.Minute), time.Minute, wahoo.IndoorWorkoutTypes())
	require.NoError(t, err, "DeleteTrainerCopy()")
	assert.Zero(t, removed)
}

// storeOneSample gives one of rider-a's stored rides a decoded file.
func storeOneSample(t *testing.T, store *Store, id int64) {
	t.Helper()
	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", id, activity.FIT{
		Records: []activity.Record{{Time: activityNow(), PowerWatts: 200, HasPower: true}},
	}, activity.RecordsVersion), "StoreActivityRecords()")
}

// A MyWhoosh ride is an indoor start like a Zwift one; a Wahoo ride is not.
func TestIndoorRideStartsHoldsMyWhooshRides(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	for index, provider := range []string{activity.ProviderMyWhoosh, activity.ProviderWahoo} {
		require.NoError(t, store.StoreActivity(t.Context(), "rider-a", activity.Listing{
			ID: int64(index + 1), TypeID: wahoo.WorkoutTypeBikingIndoorVirtual, Provider: provider,
			Starts: activityNow().Add(time.Duration(index) * time.Hour),
		}, activity.Summary{Raw: []byte(`{}`)}, activityNow()), "StoreActivity()")
		storeOneSample(t, store, int64(index+1))
	}

	starts, err := store.IndoorRideStarts(t.Context(), "rider-a")
	require.NoError(t, err, "IndoorRideStarts()")
	assert.Equal(t, []time.Time{activityNow()}, starts)
}

// One ride is listed once: the head unit's recording until the platform's own
// samples are stored, and it stays if they never can be.
func TestAnIndoorRideStandsBackWhileOnlyItsCopyHasSamples(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeZwiftActivity(t, store, "rider-a", 7, activityNow().Add(30*time.Second)), "StoreActivity()")
	listed := func() (ids []int64) {
		stored, err := store.ActivitiesBetween(
			t.Context(), "rider-a", activityNow().Add(-time.Hour), activityNow().Add(time.Hour), 10)
		require.NoError(t, err, "ActivitiesBetween()")
		for index := range stored {
			ids = append(ids, stored[index].ID)
		}

		return ids
	}
	assert.Equal(t, []int64{7}, listed(), "without a copy it is listed at once")
	pending, err := store.ActivitiesAwaitingRecords(
		t.Context(), "rider-a", activity.ProviderZwift, activity.RecordsVersion, 1)
	require.NoError(t, err, "ActivitiesAwaitingRecords()")
	require.Len(t, pending, 1)
	assert.Equal(t, activityNow().Add(30*time.Second), pending[0].StartedAt, "where its copy is looked for")
	starts, err := store.IndoorRideStarts(t.Context(), "rider-a")
	require.NoError(t, err, "IndoorRideStarts()")
	assert.Empty(t, starts, "a ride still without samples must not keep out a recording that has them")

	require.NoError(t, storeIndoorWahooActivity(t, store, "rider-a", 1), "StoreActivity()")
	assert.Equal(t, []int64{1}, listed())

	require.NoError(t, store.MarkActivityUnreadable(t.Context(), "rider-a", 7), "MarkActivityUnreadable()")
	assert.Equal(t, []int64{1}, listed())
	starts, err = store.IndoorRideStarts(t.Context(), "rider-a")
	require.NoError(t, err, "IndoorRideStarts()")
	assert.Empty(t, starts, "the Wahoo poll would pass over the only readable recording")

	require.NoError(t, store.StoreActivityRecords(t.Context(), "rider-a", 7, activity.FIT{}, activity.RecordsVersion),
		"StoreActivityRecords()")
	assert.Equal(t, []int64{7, 1}, listed(), "a ride with samples is always listed")
}

// A later re-read a platform refuses keeps the samples the ride already has, so
// its copy must not come back beside it.
func TestIndoorRideStartsKeepsARideThatStillHasItsSamples(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeZwiftActivity(t, store, "rider-a", 7, activityNow()), "StoreActivity()")
	storeOneSample(t, store, 7)
	require.NoError(t, store.MarkActivityUnreadable(t.Context(), "rider-a", 7), "MarkActivityUnreadable()")

	starts, err := store.IndoorRideStarts(t.Context(), "rider-a")
	require.NoError(t, err, "IndoorRideStarts()")
	assert.Equal(t, []time.Time{activityNow()}, starts)
}

func TestHoldsRefusedRideFindsOnlyARecentRefusal(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, store.RecordActivitySkip(t.Context(), "rider-a", 7, "HTTP 404", activityNow()), "RecordActivitySkip()")

	held, err := store.HoldsRefusedRide(t.Context(), "rider-a", activityNow())
	require.NoError(t, err, "HoldsRefusedRide()")
	assert.True(t, held)
	held, err = store.HoldsRefusedRide(t.Context(), "rider-a", activityNow().Add(time.Second))
	require.NoError(t, err, "HoldsRefusedRide()")
	assert.False(t, held, "refused before the instant")

	require.NoError(t, store.Close(), "Close()")
	_, err = store.HoldsRefusedRide(t.Context(), "rider-a", activityNow())
	assert.ErrorContains(t, err, "checking for a refused ride")
}

// Only the head unit's copy: a Zwift ride is never removed by its own poll.
func TestDeleteTrainerCopyLeavesTheZwiftRide(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeZwiftActivity(t, store, "rider-a", 7, activityNow()), "StoreActivity()")

	removed, err := store.DeleteTrainerCopy(t.Context(), "rider-a", activityNow(), time.Minute, wahoo.IndoorWorkoutTypes())
	require.NoError(t, err, "DeleteTrainerCopy()")
	assert.Zero(t, removed)

	kept, err := store.KnownActivityIDs(t.Context(), "rider-a", activity.ProviderZwift)
	require.NoError(t, err, "KnownActivityIDs()")
	assert.Equal(t, []int64{7}, kept, "the Zwift ride itself")
}

// Each poller fills the rides its own upstream recorded: a summary belongs to
// the shape that wrote it, and neither poller can download the other's file.
func TestActivitiesAwaitingRecordsIsScopedToOneProvider(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeTestActivity(t, store, "rider-a", 1, 100), "StoreActivity()")
	require.NoError(t, storeZwiftActivity(t, store, "rider-a", 7, activityNow()), "StoreActivity() for Zwift")

	wahooPending, err := store.ActivitiesAwaitingRecords(
		t.Context(), "rider-a", activity.ProviderWahoo, activity.RecordsVersion, 10)
	require.NoError(t, err, "ActivitiesAwaitingRecords()")
	require.Len(t, wahooPending, 1)
	assert.Equal(t, int64(1), wahooPending[0].ID)

	zwiftPending, err := store.ActivitiesAwaitingRecords(
		t.Context(), "rider-a", activity.ProviderZwift, activity.RecordsVersion, 10)
	require.NoError(t, err, "ActivitiesAwaitingRecords() for Zwift")
	require.Len(t, zwiftPending, 1)
	assert.Equal(t, int64(7), zwiftPending[0].ID)
}

func TestSetActivityWorkoutRecordsAndClearsTheWorkout(t *testing.T) {
	t.Parallel()
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.EnsureTargetOwner(t.Context(), "rider-a"), "EnsureTargetOwner()")
	require.NoError(t, storeZwiftActivity(t, store, "rider-a", 7, activityNow()), "StoreActivity()")

	require.NoError(t, store.SetActivityWorkout(t.Context(), "rider-a", 7, "Sweet Spot", 12345, 1.0, true),
		"SetActivityWorkout()")
	stored, err := store.ActivitiesBetween(t.Context(), "rider-a", activityNow().Add(-time.Hour), activityNow().Add(time.Hour), 10)
	require.NoError(t, err, "ActivitiesBetween()")
	require.Len(t, stored, 1)
	assert.True(t, stored[0].HasWorkout)
	assert.Equal(t, "Sweet Spot", stored[0].WorkoutName)
	assert.Equal(t, int64(12345), stored[0].WorkoutHash)
	assert.InDelta(t, 1.0, stored[0].WorkoutCompletion, 1e-9)

	require.NoError(t, store.SetActivityWorkout(t.Context(), "rider-a", 7, "", 0, 0, false), "SetActivityWorkout() clearing it")
	stored, err = store.ActivitiesBetween(t.Context(), "rider-a", activityNow().Add(-time.Hour), activityNow().Add(time.Hour), 10)
	require.NoError(t, err, "ActivitiesBetween()")
	require.Len(t, stored, 1)
	assert.False(t, stored[0].HasWorkout, "cleared, so nothing is served")
}

func TestSetActivityWorkoutRefusesWhatItCannotAddress(t *testing.T) {
	store := openTestStore(t, testKey(1))
	err := store.SetActivityWorkout(t.Context(), "", 1, "name", 1, 1, true)
	require.ErrorContains(t, err, "a target and an activity id are required")
}

func TestSetActivityWorkoutReportsAnUnreadableStore(t *testing.T) {
	store := openTestStore(t, testKey(1))
	require.NoError(t, store.Close(), "Close()")

	err := store.SetActivityWorkout(t.Context(), "rider-a", 1, "name", 1, 1, true)
	require.ErrorContains(t, err, "recording an activity's workout")
}

func countRows(t *testing.T, store *Store, query string) int {
	t.Helper()
	var count int
	require.NoError(t, store.database.QueryRowContext(t.Context(), query).Scan(&count))

	return count
}
