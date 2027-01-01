package activity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/muktihari/fit/profile/filedef"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/nobbs/domestique/internal/rider"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errPairRefused reads as errUnauthorized too, as the real client's does.
var errPairRefused = fmt.Errorf("%w: pair refused", errUnauthorized)

// fakeZwiftSource serves pages of listings and one FIT file, and classifies the
// errors a test set exactly as the real client does.
type fakeZwiftSource struct {
	signInErr    error
	duringSignIn func()
	listErr      error
	downloadErr  error
	workoutErr   error
	signedInWith [2]string
	fit          []byte
	pages        [][]Listing
	// unrecordable is how many entries a page held that narrowing dropped.
	unrecordable map[int]int
	downloaded   []int64
	// workouts maps an activity id to the workout its single-activity response
	// would carry; an id absent from it is a document that named nothing.
	workouts      map[int64]Workout
	workoutsAsked []int64
	signIns       int
	// listErrFrom is the first page listErr answers.
	listErrFrom int
	// ftpWatts and ftpOK are what FunctionalThresholdPowerWatts reports; unset by
	// default, the way an account with no positive Zwift FTP reads.
	ftpWatts float64
	ftpOK    bool
}

func (s *fakeZwiftSource) SignIn(_ context.Context, email, password []byte) (ZwiftReader, error) {
	s.signIns++
	if s.duringSignIn != nil {
		s.duringSignIn()
	}
	if s.signInErr != nil {
		return nil, s.signInErr
	}
	s.signedInWith = [2]string{string(email), string(password)}

	return s, nil
}

func (s *fakeZwiftSource) ListActivities(_ context.Context, start, limit int) ([]Listing, int, error) {
	page := start / limit
	if s.listErr != nil && page >= s.listErrFrom {
		return nil, 0, s.listErr
	}
	if page >= len(s.pages) {
		return nil, 0, nil
	}

	return slices.Clone(s.pages[page]), len(s.pages[page]) + s.unrecordable[page], nil
}

func (s *fakeZwiftSource) DownloadActivityFIT(_ context.Context, summary Summary) ([]byte, error) {
	s.downloaded = append(s.downloaded, zwiftSummaryID(summary))
	if s.downloadErr != nil {
		return nil, s.downloadErr
	}

	return s.fit, nil
}

func (s *fakeZwiftSource) ActivityWorkout(_ context.Context, id int64) (Workout, bool, error) {
	s.workoutsAsked = append(s.workoutsAsked, id)
	if s.workoutErr != nil {
		return Workout{}, false, s.workoutErr
	}
	workout, found := s.workouts[id]

	return workout, found, nil
}

func (s *fakeZwiftSource) FunctionalThresholdPowerWatts() (float64, bool) { return s.ftpWatts, s.ftpOK }

func (s *fakeZwiftSource) IsUnauthorized(err error) bool { return errors.Is(err, errUnauthorized) }

func (s *fakeZwiftSource) IsSignInRefused(err error) bool { return errors.Is(err, errPairRefused) }

func (s *fakeZwiftSource) IsUnreadable(err error) bool { return errors.Is(err, errUnreadable) }

// zwiftSummaryID reads back the id zwiftListing wrote into a summary document.
func zwiftSummaryID(summary Summary) int64 {
	var id int64
	for _, digit := range summary.Raw {
		id = id*10 + int64(digit-'0')
	}

	return id
}

type fakeZwiftStore struct {
	ftpErr         error
	ownerErr       error
	credentialsErr error
	recordsErr     error
	pendingErr     error
	storeErr       error
	deleteErr      error
	workoutSetErr  error
	refusalErr     error
	refused        rider.Credential
	records        map[int64]FIT
	password       string
	owner          string
	email          string
	unreadable     []int64
	pending        []PendingActivity
	deleted        []time.Time
	stored         []storedActivity
	known          []int64
	workoutsStored []storedWorkout
	heldSince      []time.Time
	ftpStored      []storedFTP
	deleteCount    int
	holds          bool
}

// storedFTP is one SetRiderZwiftFTP call the fake recorded.
type storedFTP struct {
	at      time.Time
	subject string
	watts   float64
}

// storedWorkout is one SetActivityWorkout call the fake recorded.
type storedWorkout struct {
	name       string
	hash       int64
	completion float64
	id         int64
	present    bool
}

func newFakeZwiftStore() *fakeZwiftStore {
	return &fakeZwiftStore{
		owner: "rider-a", email: "rider@example.test", password: "hunter2",
		records: map[int64]FIT{},
	}
}

func (s *fakeZwiftStore) TargetOwner(_ context.Context, _ string) (string, error) {
	return s.owner, s.ownerErr
}

func (s *fakeZwiftStore) RiderCredentials(
	_ context.Context, _ string,
) (map[rider.CredentialName]rider.Credential, error) {
	if s.credentialsErr != nil {
		return nil, s.credentialsErr
	}

	return map[rider.CredentialName]rider.Credential{
		rider.CredentialZwiftEmail:    rider.NewCredential([]byte(s.email)),
		rider.CredentialZwiftPassword: rider.NewCredential([]byte(s.password)),
		rider.CredentialZwiftRefused:  s.refused,
	}, nil
}

func (s *fakeZwiftStore) SetRiderCredentials(
	_ context.Context, _ string, credentials map[rider.CredentialName]rider.Credential,
) error {
	if s.refusalErr != nil {
		return s.refusalErr
	}
	s.refused = credentials[rider.CredentialZwiftRefused]

	return nil
}

// signInRefused is what the rider's page would be told.
func (s *fakeZwiftStore) signInRefused(t *testing.T) bool {
	t.Helper()
	credentials, err := s.RiderCredentials(t.Context(), s.owner)
	require.NoError(t, err)

	return rider.ZwiftRefused(credentials)
}

func (s *fakeZwiftStore) SetRiderZwiftFTP(_ context.Context, subject string, watts float64, at time.Time) error {
	if s.ftpErr != nil {
		return s.ftpErr
	}
	s.ftpStored = append(s.ftpStored, storedFTP{subject: subject, watts: watts, at: at})

	return nil
}

func (s *fakeZwiftStore) KnownActivityIDs(_ context.Context, _, _ string) ([]int64, error) {
	return slices.Clone(s.known), nil
}

func (s *fakeZwiftStore) StoreActivity(
	_ context.Context, _ string, listing Listing, summary Summary, now time.Time,
) error {
	if s.storeErr != nil {
		return s.storeErr
	}
	s.stored = append(s.stored, storedActivity{listing: listing, summary: summary, now: now})
	s.known = append(s.known, listing.ID)
	s.pending = append(s.pending, PendingActivity{ID: listing.ID, StartedAt: listing.Starts, Summary: summary})

	return nil
}

func (s *fakeZwiftStore) HoldsHeadUnitRide(_ context.Context, _ string, _ []int, since time.Time) (bool, error) {
	if s.ownerErr != nil {
		return false, s.ownerErr
	}
	s.heldSince = append(s.heldSince, since)

	return s.holds, nil
}

func (s *fakeZwiftStore) DeleteTrainerCopy(
	_ context.Context, _ string, at time.Time, _ time.Duration, _ []int,
) (int, error) {
	if s.deleteErr != nil {
		return 0, s.deleteErr
	}
	s.deleted = append(s.deleted, at)

	return s.deleteCount, nil
}

func (s *fakeZwiftStore) ActivitiesAwaitingRecords(
	_ context.Context, _, provider string, _, _ int,
) ([]PendingActivity, error) {
	if s.pendingErr != nil {
		return nil, s.pendingErr
	}
	if provider != ProviderZwift {
		return nil, nil
	}

	return slices.Clone(s.pending), nil
}

//nolint:gocritic // value param: conforms to the store contract.
func (s *fakeZwiftStore) StoreActivityRecords(_ context.Context, _ string, id int64, fit FIT, _ int) error {
	if s.recordsErr != nil {
		return s.recordsErr
	}
	s.records[id] = fit
	s.settled(id)

	return nil
}

func (s *fakeZwiftStore) MarkActivityUnreadable(_ context.Context, _ string, id int64) error {
	s.unreadable = append(s.unreadable, id)
	s.settled(id)

	return nil
}

func (s *fakeZwiftStore) SetActivityWorkout(
	_ context.Context, _ string, id int64, name string, hash int64, completion float64, present bool,
) error {
	if s.workoutSetErr != nil {
		return s.workoutSetErr
	}
	s.workoutsStored = append(s.workoutsStored,
		storedWorkout{id: id, name: name, hash: hash, completion: completion, present: present})

	return nil
}

// settled drops a ride from what is still awaiting its records, as storing or
// marking it does in the real store.
func (s *fakeZwiftStore) settled(id int64) {
	s.pending = slices.DeleteFunc(s.pending, func(ride PendingActivity) bool { return ride.ID == id })
}

// zwiftListing is one listed ride as the composition root's mapping builds it:
// an indoor virtual type, carrying its own summary.
func zwiftListing(id int64, starts time.Time) Listing {
	summary := Summary{Raw: fmt.Appendf(nil, "%d", id), DistanceMetres: 30_000, MovingSeconds: 3_600}

	return Listing{ID: id, TypeID: 68, Starts: starts, Summary: &summary, Provider: ProviderZwift}
}

func newTestZwiftPoller(t *testing.T, source ZwiftSource, store ZwiftStore) *ZwiftPoller {
	t.Helper()
	poller, err := NewZwiftPoller(source, store, []int{68}, pollNow)
	require.NoError(t, err, "NewZwiftPoller()")

	return poller
}

func TestNewZwiftPollerNeedsItsCollaborators(t *testing.T) {
	_, err := NewZwiftPoller(nil, newFakeZwiftStore(), []int{68}, pollNow)
	require.ErrorContains(t, err, "are required")
}

// Most riders have entered no Zwift credentials; there is nothing to poll for
// them, and nothing to report as broken either.
func TestZwiftPollIsNotReadyWithoutCredentials(t *testing.T) {
	store := newFakeZwiftStore()
	store.password = ""
	source := &fakeZwiftSource{}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, NotReady, result.Outcome)
	assert.Empty(t, source.signedInWith[0], "the account was read without credentials")
}

func TestZwiftPollIsNotReadyForAnUnownedSlot(t *testing.T) {
	store := newFakeZwiftStore()
	store.owner = ""

	assert.Equal(t, NotReady, newTestZwiftPoller(t, &fakeZwiftSource{}, store).Poll(t.Context(), "rider-a").Outcome)
}

// The first poll of a connected account stores each ride and fills its samples.
func TestZwiftPollStoresAndFillsNewRides(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{
		fit:   testFIT(t),
		pages: [][]Listing{{zwiftListing(1, at(0)), zwiftListing(2, at(90))}},
	}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Polled, result.Outcome)
	assert.Equal(t, 2, result.Stored, "stored")
	assert.Equal(t, 2, result.RecordsStored, "records stored")
	assert.Equal(t, [2]string{"rider@example.test", "hunter2"}, source.signedInWith, "credentials")
	assert.Len(t, store.records, 2, "the samples of both rides")
	assert.Equal(t, ProviderZwift, store.stored[0].listing.Provider, "the stored provider")
}

// What Zwift lists a new ride as is stored beside it, read once its listing
// is stored.
func TestZwiftPollStoresTheWorkoutBesideANewRide(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{
		fit:      testFIT(t),
		pages:    [][]Listing{{zwiftListing(1, at(0))}},
		workouts: map[int64]Workout{1: {Name: "Sweet Spot Progression", Hash: 998877, Completion: 0.87}},
	}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Polled, result.Outcome)
	require.Len(t, store.workoutsStored, 1)
	assert.Equal(t, storedWorkout{
		id: 1, name: "Sweet Spot Progression", hash: 998877, completion: 0.87, present: true,
	}, store.workoutsStored[0])
}

// A store that cannot record the workout fails the poll like any other write
// failure, even though the ride itself is already stored.
func TestZwiftPollFailsWhenTheStoreCannotRecordTheWorkout(t *testing.T) {
	store := newFakeZwiftStore()
	store.workoutSetErr = errors.New("unreadable")
	source := &fakeZwiftSource{
		fit: testFIT(t), pages: [][]Listing{{zwiftListing(1, at(0))}},
		workouts: map[int64]Workout{1: {Name: "Sweet Spot Progression"}},
	}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Failed, result.Outcome)
	assert.Equal(t, FailureState, result.Failure)
}

// A document that named nothing stores nothing for the ride.
func TestZwiftPollStoresNothingForAFreeRide(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{fit: testFIT(t), pages: [][]Listing{{zwiftListing(1, at(0))}}}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Polled, result.Outcome)
	assert.Equal(t, []int64{1}, source.workoutsAsked, "the ride was still asked about")
	assert.Empty(t, store.workoutsStored, "nothing was stored for a ride with no workout")
}

// A refused workout read is logged and skipped, never failing the poll: the
// ride's listing is already stored by the time it is asked about.
func TestZwiftPollLeavesTheRideStoredWhenItsWorkoutReadIsRefused(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{
		fit: testFIT(t), pages: [][]Listing{{zwiftListing(1, at(0))}},
		workoutErr: fmt.Errorf("refused: %w", errUnreadable),
	}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Polled, result.Outcome, "the ride's own storage still succeeded")
	assert.Len(t, store.stored, 1, "the ride stayed stored")
	assert.Empty(t, store.workoutsStored, "nothing was stored for a refused workout read")
}

// A workout read that fails for a reason belonging to the connection or the
// grant, rather than to that one activity, fails the poll like any other.
func TestZwiftPollFailsOnAWorkoutReadThatIsNotTheActivitysOwnFault(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{
		fit: testFIT(t), pages: [][]Listing{{zwiftListing(1, at(0))}},
		workoutErr: errors.New("upstream failed"),
	}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Failed, result.Outcome)
	assert.Equal(t, FailureUpstream, result.Failure)
}

// A second poll over the same account has nothing to add and nothing to fill.
func TestZwiftPollReportsAnAccountWithNothingNew(t *testing.T) {
	store := newFakeZwiftStore()
	store.known = []int64{1}
	source := &fakeZwiftSource{fit: testFIT(t), pages: [][]Listing{{zwiftListing(1, at(0))}}}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Unchanged, result.Outcome)
	assert.Empty(t, store.stored, "a known ride was stored again")
	assert.Empty(t, source.downloaded, "a known ride's file was downloaded again")
}

// A page holding only rides already stored is where a poll stops: everything
// below it is older still.
func TestZwiftPollStopsAtTheFirstPageHoldingNothingNew(t *testing.T) {
	store := newFakeZwiftStore()
	store.known = []int64{1}
	source := &fakeZwiftSource{
		fit:   testFIT(t),
		pages: [][]Listing{{zwiftListing(1, at(0))}, {zwiftListing(2, at(-90))}},
	}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Unchanged, result.Outcome)
	assert.Empty(t, store.stored, "the poll read past a page holding nothing new")
}

// A page holding nothing but runs narrows to no ride at all, and says nothing
// about the rides behind it.
func TestZwiftPollReadsPastAPageOfRuns(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{
		fit:          testFIT(t),
		pages:        [][]Listing{{}, {zwiftListing(2, at(-90))}},
		unrecordable: map[int]int{0: 3},
	}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Polled, result.Outcome)
	require.Len(t, store.stored, 1, "the ride behind the page of runs")
	assert.Equal(t, int64(2), store.stored[0].listing.ID)
}

// Offset paging repeats a ride when the account adds one mid-poll; the repeat is
// neither stored nor counted twice.
func TestZwiftPollStoresARideRepeatedAcrossPagesOnce(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{
		fit:   testFIT(t),
		pages: [][]Listing{{zwiftListing(1, at(0))}, {zwiftListing(1, at(0)), zwiftListing(2, at(-90))}},
	}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, 2, result.Stored)
	assert.Len(t, store.stored, 2, "the repeated ride was stored again")
}

// A refused pair is the rider's to re-enter: it is sent once, and not again
// until they save one.
func TestZwiftPollSendsARefusedPairOnce(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{signInErr: errPairRefused}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Failed, result.Outcome)
	assert.Equal(t, FailureAuthorization, result.Failure)
	assert.Empty(t, store.stored, "a refused grant stored a ride")
	assert.True(t, store.signInRefused(t), "the rider's page is not told")

	for range 2 {
		result = newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")
		assert.Equal(t, NotReady, result.Outcome)
	}
	assert.Equal(t, 1, source.signIns, "a refused pair was sent again")

	source.signInErr, store.password = nil, "another"
	newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")
	assert.Equal(t, 2, source.signIns, "a pair saved since is not tried")
}

// Zwift not answering, or turning away a request it was not the password's
// fault for, says nothing about the pair and is tried again.
func TestZwiftPollKeepsNoRefusalForAFailureThatIsNotOne(t *testing.T) {
	for name, expected := range map[string]struct {
		err     error
		failure Failure
	}{
		"upstream":     {err: errUpstream, failure: FailureUpstream},
		"unauthorized": {err: errUnauthorized, failure: FailureAuthorization},
	} {
		store := newFakeZwiftStore()
		source := &fakeZwiftSource{signInErr: expected.err}

		for range 2 {
			result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")
			assert.Equal(t, Failed, result.Outcome, name)
			assert.Equal(t, expected.failure, result.Failure, name)
		}
		assert.False(t, store.signInRefused(t), name)
		assert.Equal(t, 2, source.signIns, name)
	}
}

// A rider who removes or changes the pair mid-poll is left no refusal of the old one.
func TestZwiftPollKeepsNoRefusalOfAPairChangedMeanwhile(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{signInErr: errPairRefused, duringSignIn: func() { store.password = "" }}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, FailureAuthorization, result.Failure)
	assert.False(t, store.refused.IsSet())
}

func TestZwiftPollReportsARefusalItCannotStore(t *testing.T) {
	for name, broken := range map[string]func(*fakeZwiftStore){
		"write":   func(s *fakeZwiftStore) { s.refusalErr = errUpstream },
		"re-read": func(s *fakeZwiftStore) { s.credentialsErr = errUpstream },
	} {
		store := newFakeZwiftStore()
		source := &fakeZwiftSource{signInErr: errPairRefused, duringSignIn: func() { broken(store) }}

		result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

		assert.Equal(t, FailureState, result.Failure, name)
	}
}

func TestZwiftPollReportsAListingThatFailedUpstream(t *testing.T) {
	source := &fakeZwiftSource{listErr: errUpstream}

	result := newTestZwiftPoller(t, source, newFakeZwiftStore()).Poll(t.Context(), "rider-a")

	assert.Equal(t, Failed, result.Outcome)
	assert.Equal(t, FailureUpstream, result.Failure)
}

// A file that will not decode is the ride's own fault: it is marked, and the
// rides after it are still filled.
func TestZwiftPollMarksAnUndecodableFileAndCarriesOn(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{
		fit:   []byte("not a fit file"),
		pages: [][]Listing{{zwiftListing(1, at(0)), zwiftListing(2, at(90))}},
	}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Polled, result.Outcome)
	assert.Equal(t, 2, result.RecordsUnreadable, "both files were unreadable")
	assert.ElementsMatch(t, []int64{1, 2}, store.unreadable, "the rides marked unreadable")
	assert.ElementsMatch(t, []int64{1, 2}, source.downloaded, "the second file was still asked for")
}

// A download refused for the connection's sake stops the poll: the next one
// retries it, and nothing is marked.
func TestZwiftPollStopsOnADownloadThatIsNotTheFilesOwnFault(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{
		fit:         testFIT(t),
		downloadErr: errUpstream,
		pages:       [][]Listing{{zwiftListing(1, at(0))}},
	}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Failed, result.Outcome)
	assert.Equal(t, FailureUpstream, result.Failure)
	assert.Empty(t, store.unreadable, "an upstream failure marked a ride unreadable")
}

// The head unit records the same trainer ride, and the two are one ride: the
// Zwift file is kept for the power it carries, and the copy goes.
func TestZwiftPollRemovesTheTrainerCopyOfARideItStores(t *testing.T) {
	store := newFakeZwiftStore()
	store.deleteCount = 1
	source := &fakeZwiftSource{fit: testFIT(t), pages: [][]Listing{{zwiftListing(1, at(0))}}}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	require.Equal(t, Polled, result.Outcome)
	assert.Equal(t, []time.Time{at(0)}, store.deleted, "the start the copy was looked for at")
	require.Len(t, store.stored, 1, "the Zwift ride was stored")
}

// Until the platform's own file is read, the head unit's recording is the only one.
func TestZwiftPollKeepsTheTrainerCopyWithoutAReadableFile(t *testing.T) {
	t.Parallel()
	file := &filedef.Activity{}
	file.FileId.SetType(typedef.FileActivity)
	file.Sessions = append(file.Sessions, mesgdef.NewSession(nil).SetTimestamp(pollNow()))
	sampleless := encode(t, file)
	for name, source := range map[string]*fakeZwiftSource{
		"undecodable":     {fit: []byte("not a fit file")},
		"refused":         {downloadErr: errUnreadable},
		"names no file":   {downloadErr: ErrNoActivityFile},
		"failed download": {downloadErr: errUpstream},
		"no samples":      {fit: sampleless},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := newFakeZwiftStore()
			source.pages = [][]Listing{{zwiftListing(1, at(0))}}
			newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")
			require.Len(t, store.stored, 1)
			assert.Empty(t, store.deleted, "the head unit's copy went")
			assert.Empty(t, store.records)
		})
	}
}

// Rides a cut-short run left behind must still be found: a poll stops at the
// first ride it already holds.
func TestZwiftPollLeavesNoGapWhenItIsCutShort(t *testing.T) {
	t.Parallel()
	pages := [][]Listing{{zwiftListing(3, at(0)), zwiftListing(2, at(-60))}, {zwiftListing(1, at(-90))}}
	for name, cut := range map[string]struct {
		breaks func(*fakeZwiftSource)
		stored int
	}{
		"listing": {breaks: func(s *fakeZwiftSource) { s.listErr, s.listErrFrom = errUpstream, 1 }},
		"ride":    {breaks: func(s *fakeZwiftSource) { s.workoutErr = errUpstream }, stored: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := newFakeZwiftStore()
			source := &fakeZwiftSource{fit: testFIT(t), pages: pages}
			cut.breaks(source)
			assert.Equal(t, FailureUpstream, newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a").Failure)
			assert.Len(t, store.stored, cut.stored)

			source.listErr, source.workoutErr = nil, nil
			assert.Equal(t, Polled, newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a").Outcome)
			assert.ElementsMatch(t, []int64{1, 2, 3}, store.known)
		})
	}
}

func TestZwiftPollReportsUnreadableState(t *testing.T) {
	store := newFakeZwiftStore()
	store.ownerErr = errUpstream

	result := newTestZwiftPoller(t, &fakeZwiftSource{}, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Failed, result.Outcome)
	assert.Equal(t, FailureState, result.Failure)
}

// Every failure to read or write stored state stops the poll under one
// category, so an operator sees a database problem rather than an upstream one.
func TestZwiftPollReportsEveryStateFailure(t *testing.T) {
	for name, brokenStore := range map[string]func(*fakeZwiftStore){
		"credentials": func(s *fakeZwiftStore) { s.credentialsErr = errUpstream },
		"delete":      func(s *fakeZwiftStore) { s.deleteErr = errUpstream },
		"store":       func(s *fakeZwiftStore) { s.storeErr = errUpstream },
		"pending":     func(s *fakeZwiftStore) { s.pendingErr = errUpstream },
		"records":     func(s *fakeZwiftStore) { s.recordsErr = errUpstream },
	} {
		t.Run(name, func(t *testing.T) {
			store := newFakeZwiftStore()
			brokenStore(store)
			source := &fakeZwiftSource{fit: testFIT(t), pages: [][]Listing{{zwiftListing(1, at(0))}}}

			result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

			assert.Equal(t, Failed, result.Outcome, "outcome")
			assert.Equal(t, FailureState, result.Failure, "failure")
		})
	}
}

// A signed-in rider whose Zwift profile carries a positive FTP has it stored
// against their own subject, dated to this poll.
func TestZwiftPollStoresTheFTPAfterSignIn(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{ftpWatts: 249, ftpOK: true}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Unchanged, result.Outcome)
	require.Len(t, store.ftpStored, 1, "the ftp was stored")
	assert.Equal(t, storedFTP{subject: "rider-a", watts: 249, at: pollNow()}, store.ftpStored[0])
}

// A profile holding no positive FTP clears the one stored, so the page never
// offers a figure Zwift no longer holds.
func TestZwiftPollClearsTheFTPWhenTheProfileHoldsNone(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Unchanged, result.Outcome)
	require.Len(t, store.ftpStored, 1)
	assert.Zero(t, store.ftpStored[0].watts, "zero, which the store takes as removal")
}

// Storing the FTP is state like any other the poll writes: a failure there
// stops the poll under the same category.
func TestZwiftPollReportsAnFTPStoreFailure(t *testing.T) {
	store := newFakeZwiftStore()
	store.ftpErr = errUpstream
	source := &fakeZwiftSource{ftpWatts: 249, ftpOK: true}

	result := newTestZwiftPoller(t, source, store).Poll(t.Context(), "rider-a")

	assert.Equal(t, Failed, result.Outcome)
	assert.Equal(t, FailureState, result.Failure)
}

// The records budget bounds one run: the fill under way finishes, and the next
// poll picks up what is left rather than holding the resource indefinitely.
func TestZwiftPollStopsFillingWhenTheBudgetIsSpent(t *testing.T) {
	store := newFakeZwiftStore()
	source := &fakeZwiftSource{
		fit:   testFIT(t),
		pages: [][]Listing{{zwiftListing(1, at(0)), zwiftListing(2, at(90))}},
	}
	// The clock is past the budget from the first fill onwards, so the phase
	// starts none at all and the rides stay awaiting their samples.
	spent := 0
	poller, err := NewZwiftPoller(source, store, []int{68}, func() time.Time {
		spent++

		return pollNow().Add(time.Duration(spent) * RecordsBudgetPerPoll)
	})
	require.NoError(t, err, "NewZwiftPoller()")

	result := poller.Poll(t.Context(), "rider-a")

	assert.Equal(t, Polled, result.Outcome)
	assert.Equal(t, 2, result.Stored, "both rides were stored")
	assert.Zero(t, result.RecordsStored, "no fill was started past the budget")
	assert.Len(t, store.pending, 2, "both rides still await their samples")
}

// The chained poll asks the store about the analysis hold, not about every ride.
func TestHoldsTrainerCopyAsksAboutTheHeldIndoorRides(t *testing.T) {
	t.Parallel()
	store := newFakeZwiftStore()
	store.holds = true
	now := time.Date(2026, 9, 13, 18, 0, 0, 0, time.UTC)
	poller, err := NewZwiftPoller(&fakeZwiftSource{}, store, []int{12}, func() time.Time { return now })
	require.NoError(t, err)

	held, err := poller.HoldsTrainerCopy(t.Context(), "rider-a")
	require.NoError(t, err)
	assert.True(t, held)
	assert.Equal(t, []time.Time{now.Add(-trainerCopyHold)}, store.heldSince)

	store.ownerErr = errors.New("unreadable")
	_, err = poller.HoldsTrainerCopy(t.Context(), "rider-a")
	assert.Error(t, err)
}
