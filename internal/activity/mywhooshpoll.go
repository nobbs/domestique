package activity

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/nobbs/domestique/internal/rider"
)

const (
	// MyWhooshPagesPerPoll bounds how far back into a rider's history one poll
	// reads, as ZwiftPagesPerPoll does.
	MyWhooshPagesPerPoll = 5
	// MyWhooshListingPageSize is how many rides one listing request asks for.
	MyWhooshListingPageSize = 30

	// myWhooshFileWait is how long a listed ride without a file is left unstored:
	// MyWhoosh may list a ride before it has made the file, and a stored ride's
	// file is never looked up again.
	myWhooshFileWait = 24 * time.Hour
	// refusedRideWindow is how recently Wahoo must have refused a notified ride
	// for it to be worth a check: Wahoo notifies of a ride another app recorded
	// and then withholds it.
	refusedRideWindow = time.Hour
)

// FailureChanged means the source answered something not understood, which for
// an undocumented API most often means that it changed.
const FailureChanged Failure = "changed"

// MyWhooshProblem is why the source refused one request.
type MyWhooshProblem int

const (
	// MyWhooshUnreachable is no answer, or a failure of MyWhoosh's own.
	MyWhooshUnreachable MyWhooshProblem = iota
	// MyWhooshUnauthorized is a refused password, or a token no longer accepted.
	MyWhooshUnauthorized
	// MyWhooshBusy is a sign-in refused because another device is signed in.
	MyWhooshBusy
	// MyWhooshUnapproved is a sign-in waiting for the rider to approve the device.
	MyWhooshUnapproved
	// MyWhooshUnreadable is a refusal that belongs to one ride's file.
	MyWhooshUnreadable
	// MyWhooshChanged is an answer not understood.
	MyWhooshChanged
)

// MyWhooshSource is the rider's MyWhoosh account in this package's vocabulary.
type MyWhooshSource interface {
	// NewDeviceID is a fresh id to sign in as, kept and reused from then on.
	NewDeviceID() string
	// SignIn never signs another device out.
	SignIn(ctx context.Context, deviceID string, email, password []byte) (rider.MyWhooshSession, error)
	// Refresh renews a session without a sign-in.
	Refresh(ctx context.Context, session rider.MyWhooshSession) (rider.MyWhooshSession, error)
	// ListActivities returns one page, counted from one, newest first.
	ListActivities(ctx context.Context, session rider.MyWhooshSession, page, limit int) (MyWhooshPage, error)
	DownloadActivityFIT(ctx context.Context, session rider.MyWhooshSession, summary Summary) ([]byte, error)
	ProblemOf(err error) MyWhooshProblem
}

// MyWhooshRide is one listed ride, and whether its file exists yet.
type MyWhooshRide struct {
	Listing Listing
	HasFile bool
}

// MyWhooshPage is one page of rides, narrowed to those this service records.
type MyWhooshPage struct {
	Rides []MyWhooshRide
	// Last reports that no page follows; one past the last is refused.
	Last bool
}

// MyWhooshStore is the durable state one MyWhoosh poll reads and writes.
type MyWhooshStore interface {
	IndoorRideStore
	TargetOwner(ctx context.Context, targetID string) (string, error)
	RiderCredentials(ctx context.Context, subject string) (map[rider.CredentialName]rider.Credential, error)
	SetRiderCredentials(ctx context.Context, subject string,
		credentials map[rider.CredentialName]rider.Credential) error
	HoldsHeadUnitRide(ctx context.Context, targetID string, typeIDs []int, since time.Time) (bool, error)
	// HoldsRefusedRide reports whether Wahoo refused one of the target's
	// activities at or after since.
	HoldsRefusedRide(ctx context.Context, targetID string, since time.Time) (bool, error)
}

// MyWhooshPoller reads one target owner's own MyWhoosh rides into the store.
type MyWhooshPoller struct {
	source MyWhooshSource
	store  MyWhooshStore
	now    func() time.Time
	rides  indoorRides
}

// NewMyWhooshPoller builds a MyWhoosh poller over its source and store.
func NewMyWhooshPoller(
	source MyWhooshSource, store MyWhooshStore, indoorTypes []int, now func() time.Time,
) (*MyWhooshPoller, error) {
	if source == nil || store == nil || now == nil || len(indoorTypes) == 0 {
		return nil, errors.New("activity: a source, a store, the indoor workout types and a clock are required")
	}

	return &MyWhooshPoller{
		source: source, store: store, now: now,
		rides: indoorRides{store: store, provider: ProviderMyWhoosh, indoorTypes: indoorTypes, now: now},
	}, nil
}

// HoldsTrainerCopy reports whether a recorded ride is a reason to check
// MyWhoosh ahead of the schedule: a head unit's indoor ride still held back for
// its copy, or a ride Wahoo has just notified of and then withheld.
func (p *MyWhooshPoller) HoldsTrainerCopy(ctx context.Context, targetID string) (bool, error) {
	held, err := p.store.HoldsHeadUnitRide(ctx, targetID, p.rides.indoorTypes, p.now().Add(-trainerCopyHold))
	if err != nil {
		return false, fmt.Errorf("checking for a trainer copy: %w", err)
	}
	if held {
		return true, nil
	}
	refused, err := p.store.HoldsRefusedRide(ctx, targetID, p.now().Add(-refusedRideWindow))
	if err != nil {
		return false, fmt.Errorf("checking for a refused ride: %w", err)
	}

	return refused, nil
}

// Poll stores every ride of one target's owner that their MyWhoosh account has
// and this service has not, and fills the samples of those stored.
//
// It is not ready without credentials, and while the last sign-in waits for the
// rider. Every other attempt leaves its outcome for the account page.
func (p *MyWhooshPoller) Poll(ctx context.Context, targetID string) Result {
	subject, err := p.store.TargetOwner(ctx, targetID)
	if err != nil {
		return Result{Outcome: Failed, Failure: FailureState}
	}
	if subject == "" {
		return Result{Outcome: NotReady}
	}
	credentials, err := p.store.RiderCredentials(ctx, subject)
	if err != nil {
		return Result{Outcome: Failed, Failure: FailureState}
	}
	if !rider.HasMyWhooshPair(credentials) {
		return Result{Outcome: NotReady}
	}
	if status, _, found := rider.StoredMyWhooshStatus(credentials); found && status.WaitsForRider() {
		return Result{Outcome: NotReady}
	}

	account := &myWhooshAccount{poller: p, subject: subject, credentials: credentials}
	account.session, _ = rider.StoredMyWhooshSession(credentials)
	result, readErr := p.read(ctx, targetID, account)
	// A run cut short says nothing about the account.
	if ctx.Err() != nil {
		return Result{Outcome: Failed, Failure: FailureUpstream, Stored: result.Stored}
	}
	status := rider.MyWhooshConnected
	if readErr != nil && !errors.Is(readErr, errRideState) && !errors.Is(readErr, errAccountChanged) {
		status, result.Outcome, result.Failure = p.refusal(targetID, readErr)
		readErr = nil
	}
	if readErr == nil {
		readErr = account.keep(ctx, map[rider.CredentialName]rider.Credential{
			rider.CredentialMyWhooshStatus: rider.NewMyWhooshStatus(credentials, status, p.now()),
		})
	}
	switch {
	case errors.Is(readErr, errAccountChanged):
		return Result{Outcome: NotReady, Stored: result.Stored}
	case readErr != nil:
		return Result{Outcome: Failed, Failure: FailureState, Stored: result.Stored}
	}

	return result
}

// read stores what is new and fills it, returning what stopped it early.
func (p *MyWhooshPoller) read(ctx context.Context, targetID string, account *myWhooshAccount) (Result, error) {
	stored, err := p.storeNew(ctx, targetID, account)
	if err != nil {
		return Result{Stored: stored}, err
	}
	records, unreadable, err := p.rides.fill(ctx, targetID, func(ctx context.Context, summary Summary) ([]byte, error) {
		var raw []byte
		downloadErr := account.do(ctx, func(session rider.MyWhooshSession) (err error) {
			raw, err = p.source.DownloadActivityFIT(ctx, session, summary)

			return err //nolint:wrapcheck // Classified by ProblemOf.
		})

		return raw, downloadErr
	}, func(err error) bool { return p.source.ProblemOf(err) == MyWhooshUnreadable })
	result := Result{Outcome: Polled, Stored: stored, RecordsStored: records, RecordsUnreadable: unreadable}
	if err != nil {
		return result, err
	}
	if stored == 0 && records == 0 && unreadable == 0 {
		return Result{Outcome: Unchanged}, nil
	}
	slog.Info("mywhoosh activities polled", "target", targetID,
		"stored", stored, "records", records, "unreadable", unreadable)

	return result, nil
}

// storeNew stores every listed ride the target does not hold, stopping at the
// first page that held nothing new.
func (p *MyWhooshPoller) storeNew(ctx context.Context, targetID string, account *myWhooshAccount) (stored int, err error) {
	ids, err := p.store.KnownActivityIDs(ctx, targetID, ProviderMyWhoosh)
	if err != nil {
		return 0, errRideState
	}
	known := identities(ids, nil)
	for number := 1; number <= MyWhooshPagesPerPoll; number++ {
		var page MyWhooshPage
		if err := account.do(ctx, func(session rider.MyWhooshSession) (err error) {
			page, err = p.source.ListActivities(ctx, session, number, MyWhooshListingPageSize)

			return err //nolint:wrapcheck // Classified by ProblemOf.
		}); err != nil {
			return stored, err
		}
		fresh := 0
		for index := range page.Rides {
			listing := page.Rides[index].Listing
			if _, seen := known[listing.ID]; seen || listing.Summary == nil {
				continue
			}
			fresh++
			if !page.Rides[index].HasFile && p.now().Sub(listing.Starts) < myWhooshFileWait {
				continue
			}
			if p.rides.keep(ctx, targetID, listing) != nil {
				return stored, errRideState
			}
			stored++
			known[listing.ID] = struct{}{}
		}
		if page.Last || (len(page.Rides) > 0 && fresh == 0) {
			break
		}
	}

	return stored, nil
}

// refusal names what stopped a check, for the account page and for the task's
// history. What only the rider can resolve is not a failure of the task.
func (p *MyWhooshPoller) refusal(targetID string, err error) (rider.MyWhooshStatus, Outcome, Failure) {
	slog.Warn("mywhoosh poll stopped", "target", targetID, "error", err)
	if errors.Is(err, errFreshSessionRefused) {
		return rider.MyWhooshChanged, Failed, FailureChanged
	}
	switch p.source.ProblemOf(err) {
	case MyWhooshUnauthorized:
		return rider.MyWhooshRefused, Failed, FailureAuthorization
	case MyWhooshBusy:
		return rider.MyWhooshBusy, NotReady, FailureNone
	case MyWhooshUnapproved:
		return rider.MyWhooshApproval, NotReady, FailureNone
	case MyWhooshChanged, MyWhooshUnreadable:
		return rider.MyWhooshChanged, Failed, FailureChanged
	case MyWhooshUnreachable:
	}

	return rider.MyWhooshUnreachable, Failed, FailureUpstream
}

// myWhooshAccount is one rider's account for the length of one poll. It signs in
// only when neither the stored session nor its refresh is accepted.
type myWhooshAccount struct {
	poller      *MyWhooshPoller
	credentials map[rider.CredentialName]rider.Credential
	session     rider.MyWhooshSession
	subject     string
	renewed     bool
}

// do runs one request, renewing the session at most once per poll when it is
// missing or no longer accepted.
func (a *myWhooshAccount) do(ctx context.Context, request func(rider.MyWhooshSession) error) error {
	if a.session.AccessToken == "" {
		if err := a.signIn(ctx); err != nil {
			return err
		}
	}
	err := request(a.session)
	if !a.unauthorized(err) {
		return err
	}
	if !a.renewed {
		if renewErr := a.renew(ctx); renewErr != nil {
			return renewErr
		}
		if err = request(a.session); !a.unauthorized(err) {
			return err
		}
	}

	// The account was accepted moments ago, so the password is not at fault.
	return errFreshSessionRefused
}

func (a *myWhooshAccount) unauthorized(err error) bool {
	return err != nil && a.poller.source.ProblemOf(err) == MyWhooshUnauthorized
}

// renew refreshes the session, and signs in only when the refresh is refused.
func (a *myWhooshAccount) renew(ctx context.Context) error {
	refreshed, err := a.poller.source.Refresh(ctx, a.session)
	if a.unauthorized(err) {
		return a.signIn(ctx)
	}
	if err != nil {
		return err //nolint:wrapcheck // Classified by ProblemOf.
	}

	return a.hold(ctx, refreshed)
}

// signIn opens a session with the password, as the device the account already
// knows. A new device id is stored before it is used, so a sign-in that waits
// for approval is repeated as the device the rider approved.
func (a *myWhooshAccount) signIn(ctx context.Context) error {
	device := a.credentials[rider.CredentialMyWhooshDevice]
	if !device.IsSet() {
		device = rider.NewCredential([]byte(a.poller.source.NewDeviceID()))
		if err := a.keep(ctx, map[rider.CredentialName]rider.Credential{
			rider.CredentialMyWhooshDevice: device,
		}); err != nil {
			return err
		}
	}
	session, err := a.poller.source.SignIn(ctx, string(device.Bytes()),
		a.credentials[rider.CredentialMyWhooshEmail].Bytes(), a.credentials[rider.CredentialMyWhooshPassword].Bytes())
	if err != nil {
		return err //nolint:wrapcheck // Classified by ProblemOf.
	}

	return a.hold(ctx, session)
}

func (a *myWhooshAccount) hold(ctx context.Context, session rider.MyWhooshSession) error {
	a.session, a.renewed = session, true

	return a.keep(ctx, map[rider.CredentialName]rider.Credential{
		rider.CredentialMyWhooshSession: rider.NewMyWhooshSession(a.credentials, session),
	})
}

// keep stores what this poll learnt, unless the rider changed or removed the
// account meanwhile: nothing may outlive a removal.
func (a *myWhooshAccount) keep(ctx context.Context, learnt map[rider.CredentialName]rider.Credential) error {
	current, err := a.poller.store.RiderCredentials(ctx, a.subject)
	if err != nil {
		return errRideState
	}
	if !rider.SameMyWhooshPair(current, a.credentials) {
		return errAccountChanged
	}
	if err := a.poller.store.SetRiderCredentials(ctx, a.subject, learnt); err != nil {
		return errRideState
	}

	return nil
}

var (
	// errFreshSessionRefused is a session refused right after it was issued.
	errFreshSessionRefused = errors.New("activity: mywhoosh refused its own session")
	// errAccountChanged is a rider who changed or removed the account mid-poll.
	errAccountChanged = errors.New("activity: the mywhoosh account was changed during the poll")
)
