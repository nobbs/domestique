package activity

import (
	"context"
	"errors"
	"log/slog"
	"slices"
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

// unstored reads a listing from its newest page until one holds a ride already
// stored, and returns what is not, oldest first. Kept in that order, a run cut
// short leaves no gap behind a stored ride, which is where the next one stops.
// A listing that fails part way is therefore kept nothing of.
func (r *indoorRides) unstored(
	ctx context.Context, targetID string, pages int,
	list func(ctx context.Context, page int) (listings []Listing, last bool, err error),
) ([]Listing, error) {
	ids, err := r.store.KnownActivityIDs(ctx, targetID, r.provider)
	if err != nil {
		return nil, errRideState
	}
	known, taken := identities(ids, nil), map[int64]struct{}{}
	var fresh []Listing
	for page := range pages {
		listings, last, listErr := list(ctx, page)
		if listErr != nil {
			return nil, listErr
		}
		reached := false
		for _, listing := range listings {
			if _, seen := known[listing.ID]; seen {
				reached = true

				continue
			}
			// A ride added meanwhile shifts the pages, so one may repeat a ride.
			if _, repeated := taken[listing.ID]; repeated || listing.Summary == nil {
				continue
			}
			taken[listing.ID] = struct{}{}
			fresh = append(fresh, listing)
		}
		if last || reached {
			break
		}
	}
	slices.Reverse(fresh)

	return fresh, nil
}

// keep records one ride. The head unit's copy of it stays until fill has read
// this ride's own file.
func (r *indoorRides) keep(ctx context.Context, targetID string, listing Listing) error {
	if err := r.store.StoreActivity(ctx, targetID, listing, *listing.Summary, r.now()); err != nil {
		return errRideState
	}

	return nil
}

// replaceCopy stores a ride's samples in place of the head unit's copy of it:
// the two are one ride, and the platform's file carries the trainer's power.
// The copy goes first, because a ride whose samples are stored is not filled again.
func (r *indoorRides) replaceCopy(ctx context.Context, targetID string, ride *PendingActivity, decoded *FIT) error {
	removed, err := r.store.DeleteTrainerCopy(ctx, targetID, ride.StartedAt, trainerCopyWindow, r.indoorTypes)
	if err != nil {
		return errRideState
	}
	if removed > 0 {
		slog.Info("removed a trainer copy of an indoor ride", "target", targetID, "removed", removed)
	}
	if err := r.store.StoreActivityRecords(ctx, targetID, ride.ID, *decoded, RecordsVersion); err != nil {
		return errRideState
	}

	return nil
}

// fill downloads and decodes the file of each stored ride whose samples are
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
	for index := range pending {
		ride := &pending[index]
		if !r.now().Before(deadline) {
			break
		}
		raw, downloadErr := download(ctx, ride.Summary)
		if downloadErr != nil && !errors.Is(downloadErr, ErrNoActivityFile) && !unreadableFile(downloadErr) {
			return stored, unreadable, downloadErr
		}
		decoded, decodeErr := FIT{}, downloadErr
		if decodeErr == nil {
			decoded, decodeErr = DecodeRecording(raw)
		}
		// A file without one sample or reading is no reason to give up the head unit's.
		if decodeErr != nil || len(decoded.Records) == 0 {
			if markErr := r.store.MarkActivityUnreadable(ctx, targetID, ride.ID); markErr != nil {
				return stored, unreadable, errRideState
			}
			slog.Warn("indoor recording could not be read", "target", targetID, "provider", r.provider,
				"reason", unreadableReason(downloadErr, decodeErr))
			unreadable++

			continue
		}
		if storeErr := r.replaceCopy(ctx, targetID, ride, &decoded); storeErr != nil {
			return stored, unreadable, storeErr
		}
		stored++
	}

	return stored, unreadable, nil
}

// unreadableReason is the stable category a given-up file is logged under. Nothing
// else says why: the ride itself keeps only that it was given up.
func unreadableReason(downloadErr, decodeErr error) string {
	switch {
	case errors.Is(downloadErr, ErrNoActivityFile):
		return "no_file"
	case downloadErr != nil:
		return "file_refused"
	case errors.Is(decodeErr, errNoReadings):
		return "no_readings"
	case decodeErr != nil:
		return "undecodable"
	default:
		return "no_samples"
	}
}
