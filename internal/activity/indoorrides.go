package activity

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// errRideState reports that stored state failed rather than the source.
var errRideState = errors.New("activity: stored state could not be read or updated")

// IndoorRideStore is the durable state both readers of an indoor platform's
// own account write rides to. Unlike the Wahoo Store it deletes: the platform's
// ride replaces the head unit's copy of the same ride.
type IndoorRideStore interface {
	KnownActivityIDs(ctx context.Context, targetID, provider string) ([]int64, error)
	StoreActivity(ctx context.Context, targetID string, listing Listing, summary Summary, now time.Time) error
	// DeleteTrainerCopy removes the Wahoo activities of an indoor type that
	// started within window of at, and reports how many went.
	DeleteTrainerCopy(ctx context.Context, targetID string, at time.Time, window time.Duration,
		indoorTypeIDs []int) (int, error)
	ActivitiesAwaitingRecords(ctx context.Context, targetID, provider string,
		recordsVersion, limit int) ([]PendingActivity, error)
	StoreActivityRecords(ctx context.Context, targetID string, id int64, fit FIT, recordsVersion int) error
	MarkActivityUnreadable(ctx context.Context, targetID string, id int64) error
}

// indoorRides stores the rides one indoor platform recorded.
type indoorRides struct {
	store    IndoorRideStore
	now      func() time.Time
	provider string
	// indoorTypes are the workout types a head unit's copy of a trainer ride is
	// recorded under; only those may be removed as a copy.
	indoorTypes []int
}

// keep records one ride, first removing the head unit's copy of it: the two are
// one ride, and the platform's file is the one kept for the power it carries.
func (r *indoorRides) keep(ctx context.Context, targetID string, listing Listing) error {
	removed, err := r.store.DeleteTrainerCopy(ctx, targetID, listing.Starts, trainerCopyWindow, r.indoorTypes)
	if err != nil {
		return errRideState
	}
	if removed > 0 {
		slog.Info("removed a trainer copy of an indoor ride", "target", targetID, "removed", removed)
	}
	if err := r.store.StoreActivity(ctx, targetID, listing, *listing.Summary, r.now()); err != nil {
		return errRideState
	}

	return nil
}

// fill downloads and decodes the FIT file of each stored ride whose samples are
// absent or predate RecordsVersion, under the same budget the Wahoo poll's fill
// phase spends. A download refusal unreadable accepts belongs to that one file;
// any other stops the run and is returned as it came.
func (r *indoorRides) fill(
	ctx context.Context, targetID string,
	download func(context.Context, Summary) ([]byte, error), unreadableFile func(error) bool,
) (stored, unreadable int, err error) {
	pending, err := r.store.ActivitiesAwaitingRecords(ctx, targetID, r.provider, RecordsVersion, MaxRecordsPerPoll)
	if err != nil {
		return 0, 0, errRideState
	}
	deadline := r.now().Add(RecordsBudgetPerPoll)
	for _, ride := range pending {
		if !r.now().Before(deadline) {
			break
		}
		raw, downloadErr := download(ctx, ride.Summary)
		if downloadErr != nil && !errors.Is(downloadErr, ErrNoActivityFile) && !unreadableFile(downloadErr) {
			return stored, unreadable, downloadErr
		}
		decoded, decodeErr := FIT{}, downloadErr
		if decodeErr == nil {
			decoded, decodeErr = DecodeFIT(raw)
		}
		if decodeErr != nil {
			if markErr := r.store.MarkActivityUnreadable(ctx, targetID, ride.ID); markErr != nil {
				return stored, unreadable, errRideState
			}
			unreadable++

			continue
		}
		if storeErr := r.store.StoreActivityRecords(ctx, targetID, ride.ID, decoded, RecordsVersion); storeErr != nil {
			return stored, unreadable, errRideState
		}
		stored++
	}

	return stored, unreadable, nil
}
