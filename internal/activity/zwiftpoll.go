package activity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nobbs/domestique/internal/rider"
)

// ZwiftPagesPerPoll bounds how far back into a rider's history one poll reads.
// The listing is newest first and a poll stops at the first page holding a ride
// already stored, so this only bounds the first read of a long history.
const ZwiftPagesPerPoll = 5

// ZwiftListingPageSize is how many activities one listing request asks for.
const ZwiftListingPageSize = 30

// ZwiftSource is the rider's Zwift account in this package's own vocabulary.
// Signing in yields a reader for the length of one poll; the grant behind it is
// never handed to a store.
type ZwiftSource interface {
	SignIn(ctx context.Context, email, password []byte) (ZwiftReader, error)
	// DownloadActivityFIT reads the file a stored summary names. It takes no
	// reader: the file is a public object the grant plays no part in.
	DownloadActivityFIT(ctx context.Context, summary Summary) ([]byte, error)
	IsUnauthorized(err error) bool
	// IsSignInRefused reports that Zwift refused the email and password
	// themselves, rather than a request made with or beside them.
	IsSignInRefused(err error) bool
	// IsUnreadable reports a refusal that belongs to one activity or its file
	// rather than to the connection, the quota or the grant.
	IsUnreadable(err error) bool
}

// ZwiftReader reads one signed-in rider's own activities.
type ZwiftReader interface {
	// ListActivities returns one page of the rider's activities, newest first,
	// narrowed to the rides this service records and each carrying its summary,
	// and how many entries the page held before narrowing. A page that held
	// none is the end of the list.
	ListActivities(ctx context.Context, start, limit int) (listings []Listing, held int, err error)
	// ActivityWorkout reads the name Zwift lists a ride under, with its hash
	// and completion. found is false when the document named nothing.
	ActivityWorkout(ctx context.Context, id int64) (workout Workout, found bool, err error)
	// FunctionalThresholdPowerWatts is the FTP Zwift's own profile carried at
	// sign-in, false when it sent none or a value that is not positive.
	FunctionalThresholdPowerWatts() (watts float64, ok bool)
}

// Workout is what Zwift lists a ride as: its name, a structured workout's or
// a free ride's route, its stable hash, and how much of it was completed.
type Workout struct {
	Name       string
	Hash       int64
	Completion float64
}

// ZwiftStore is the durable state one Zwift poll reads and writes.
type ZwiftStore interface {
	IndoorRideStore
	TargetOwner(ctx context.Context, targetID string) (string, error)
	RiderCredentials(ctx context.Context, subject string) (map[rider.CredentialName]rider.Credential, error)
	SetRiderCredentials(ctx context.Context, subject string,
		credentials map[rider.CredentialName]rider.Credential) error
	// SetRiderZwiftFTP records the FTP a poll's sign-in read off the rider's
	// own profile, and when it read it; zero removes it.
	SetRiderZwiftFTP(ctx context.Context, subject string, watts float64, at time.Time) error
	// SetActivityWorkout records what Zwift lists a ride as, or clears it
	// when present is false.
	SetActivityWorkout(ctx context.Context, targetID string, id int64, name string, hash int64, completion float64, present bool) error
	// HoldsHeadUnitRide reports whether the target holds a Wahoo activity of
	// one of typeIDs that ended at or after since.
	HoldsHeadUnitRide(ctx context.Context, targetID string, typeIDs []int, since time.Time) (bool, error)
}

// ZwiftPoller reads one target owner's own Zwift rides into the store.
type ZwiftPoller struct {
	source ZwiftSource
	store  ZwiftStore
	now    func() time.Time
	rides  indoorRides
}

// NewZwiftPoller builds a Zwift poller over its source and store.
func NewZwiftPoller(source ZwiftSource, store ZwiftStore, indoorTypes []int, now func() time.Time) (*ZwiftPoller, error) {
	if source == nil || store == nil || now == nil || len(indoorTypes) == 0 {
		return nil, errors.New("activity: a source, a store, the indoor workout types and a clock are required")
	}

	return &ZwiftPoller{
		source: source, store: store, now: now,
		rides: indoorRides{store: store, provider: ProviderZwift, indoorTypes: indoorTypes, now: now},
	}, nil
}

// HoldsTrainerCopy reports whether the target holds a head unit's indoor ride
// the analysis is still holding back for its Zwift copy, which is the one
// thing worth a Zwift poll ahead of the schedule.
func (p *ZwiftPoller) HoldsTrainerCopy(ctx context.Context, targetID string) (bool, error) {
	held, err := p.store.HoldsHeadUnitRide(ctx, targetID, p.rides.indoorTypes, p.now().Add(-trainerCopyHold))
	if err != nil {
		return false, fmt.Errorf("checking for a trainer copy: %w", err)
	}

	return held, nil
}

// Poll stores every ride of one target's owner that their Zwift account has
// recorded and this service has not, newest first, and fills the samples of
// those stored.
//
// A rider who has entered no Zwift credentials is not ready rather than failed:
// most riders have none, and there is nothing to poll for them. A refused
// pair is kept as refused and not sent again until the rider saves one, which
// is not ready either.
func (p *ZwiftPoller) Poll(ctx context.Context, targetID string) Result {
	subject, err := p.store.TargetOwner(ctx, targetID)
	if err != nil {
		return Result{Outcome: Failed, Failure: FailureState}
	}
	if subject == "" {
		return Result{Outcome: NotReady}
	}
	credentials, credentialsErr := p.store.RiderCredentials(ctx, subject)
	if credentialsErr != nil {
		return Result{Outcome: Failed, Failure: FailureState}
	}
	email, password := credentials[rider.CredentialZwiftEmail], credentials[rider.CredentialZwiftPassword]
	if !email.IsSet() || !password.IsSet() || rider.ZwiftRefused(credentials) {
		return Result{Outcome: NotReady}
	}
	reader, signInErr := p.source.SignIn(ctx, email.Bytes(), password.Bytes())
	if signInErr != nil {
		if p.source.IsSignInRefused(signInErr) {
			if err := p.keepRefusal(ctx, subject, credentials); err != nil {
				return Result{Outcome: Failed, Failure: FailureState}
			}
		}

		return Result{Outcome: Failed, Failure: p.classify(targetID, signInErr)}
	}
	// A profile holding no FTP clears the last one, so the page never offers
	// a figure Zwift no longer holds.
	watts, ok := reader.FunctionalThresholdPowerWatts()
	if !ok {
		watts = 0
	}
	if err := p.store.SetRiderZwiftFTP(ctx, subject, watts, p.now()); err != nil {
		return Result{Outcome: Failed, Failure: FailureState}
	}

	stored, failure := p.storeNew(ctx, targetID, reader)
	if failure != FailureNone {
		return Result{Outcome: Failed, Failure: failure, Stored: stored}
	}
	records, unreadable, failure := p.fillRecords(ctx, targetID)
	result := Result{Stored: stored, RecordsStored: records, RecordsUnreadable: unreadable}
	if failure != FailureNone {
		result.Outcome, result.Failure = Failed, failure

		return result
	}
	if stored == 0 && records == 0 && unreadable == 0 {
		return Result{Outcome: Unchanged}
	}
	slog.Info("zwift activities polled", "target", targetID,
		"stored", stored, "records", records, "unreadable", unreadable)
	result.Outcome = Polled

	return result
}

// keepRefusal records that Zwift refused the pair this poll signed in with,
// unless the rider changed or removed it meanwhile.
func (p *ZwiftPoller) keepRefusal(
	ctx context.Context, subject string, used map[rider.CredentialName]rider.Credential,
) error {
	current, err := p.store.RiderCredentials(ctx, subject)
	if err != nil {
		return fmt.Errorf("re-reading the rider's zwift credentials: %w", err)
	}
	if !rider.SameZwiftPair(current, used) {
		return nil
	}
	if err := p.store.SetRiderCredentials(ctx, subject, map[rider.CredentialName]rider.Credential{
		rider.CredentialZwiftRefused: rider.NewZwiftRefusal(used),
	}); err != nil {
		return fmt.Errorf("recording the rider's zwift sign-in: %w", err)
	}

	return nil
}

// storeNew stores every listed ride the target does not hold, oldest first.
func (p *ZwiftPoller) storeNew(ctx context.Context, targetID string, reader ZwiftReader) (stored int, failure Failure) {
	fresh, err := p.rides.unstored(ctx, targetID, ZwiftPagesPerPoll,
		func(ctx context.Context, page int) ([]Listing, bool, error) {
			listings, held, listErr := reader.ListActivities(ctx, page*ZwiftListingPageSize, ZwiftListingPageSize)

			return listings, held == 0, listErr //nolint:wrapcheck // Classified by classify.
		})
	switch {
	case errors.Is(err, errRideState):
		return 0, FailureState
	case err != nil:
		return 0, p.classify(targetID, err)
	}
	for _, listing := range fresh {
		if failure := p.storeOne(ctx, targetID, listing, reader); failure != FailureNone {
			return stored, failure
		}
		stored++
	}

	return stored, FailureNone
}

// storeOne records one ride, then reads what Zwift lists that ride as, whose
// own refusal is logged and skipped rather than failing the poll: the ride is
// already stored.
func (p *ZwiftPoller) storeOne(ctx context.Context, targetID string, listing Listing, reader ZwiftReader) Failure {
	if err := p.rides.keep(ctx, targetID, listing); err != nil {
		return FailureState
	}

	workout, found, workoutErr := reader.ActivityWorkout(ctx, listing.ID)
	if workoutErr != nil {
		if p.source.IsUnreadable(workoutErr) {
			slog.Warn("zwift workout read refused", "target", targetID, "activity", listing.ID, "error", workoutErr)

			return FailureNone
		}

		return p.classify(targetID, workoutErr)
	}
	if !found {
		return FailureNone
	}
	if err := p.store.SetActivityWorkout(ctx, targetID, listing.ID, workout.Name, workout.Hash, workout.Completion, true); err != nil {
		return FailureState
	}

	return FailureNone
}

// fillRecords fills the samples of the stored Zwift rides that lack them.
func (p *ZwiftPoller) fillRecords(ctx context.Context, targetID string) (stored, unreadable int, failure Failure) {
	stored, unreadable, err := p.rides.fill(ctx, targetID, p.source.DownloadActivityFIT, p.source.IsUnreadable)
	switch {
	case err == nil:
		return stored, unreadable, FailureNone
	case errors.Is(err, errRideState):
		return stored, unreadable, FailureState
	default:
		return stored, unreadable, p.classify(targetID, err)
	}
}

// classify names a failure without ever marking the target for
// re-authorization: a Zwift grant is a password the rider re-enters, not an
// authorization this service can send them back to.
func (p *ZwiftPoller) classify(targetID string, err error) Failure {
	if p.source.IsUnauthorized(err) {
		slog.Error("zwift rejected the rider credentials", "target", targetID, "error", err)

		return FailureAuthorization
	}
	slog.Warn("zwift poll failed", "target", targetID, "error", err)

	return FailureUpstream
}
