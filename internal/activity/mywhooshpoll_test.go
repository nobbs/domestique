package activity

import (
	"context"
	"errors"
	"maps"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/rider"
)

var (
	errBusy     = errors.New("busy")
	errApproval = errors.New("approval")
	errChanged  = errors.New("changed")
)

// fakeMyWhooshSource accepts one access token at a time and records each call.
type fakeMyWhooshSource struct {
	signInErr  error
	refreshErr error
	listErr    error
	// pageErr answers every page after the first.
	pageErr     error
	downloadErr error
	onSignIn    func()
	// accepted is the access token listings and downloads accept.
	accepted   string
	issues     string
	signedInAs []string
	calls      []string
	pages      [][]MyWhooshRide
	fit        []byte
}

func (s *fakeMyWhooshSource) NewDeviceID() string { return "device-1" }

func (s *fakeMyWhooshSource) SignIn(
	_ context.Context, deviceID string, email, password []byte,
) (rider.MyWhooshSession, error) {
	s.calls = append(s.calls, "sign-in")
	s.signedInAs = append(s.signedInAs, deviceID+" "+string(email)+" "+string(password))
	if s.onSignIn != nil {
		s.onSignIn()
	}
	if s.signInErr != nil {
		return rider.MyWhooshSession{}, s.signInErr
	}

	return rider.MyWhooshSession{AccessToken: s.issues, RefreshToken: "refresh", WhooshID: "whoosh"}, nil
}

func (s *fakeMyWhooshSource) Refresh(
	_ context.Context, session rider.MyWhooshSession,
) (rider.MyWhooshSession, error) {
	s.calls = append(s.calls, "refresh")
	if s.refreshErr != nil {
		return rider.MyWhooshSession{}, s.refreshErr
	}
	session.AccessToken = s.issues

	return session, nil
}

func (s *fakeMyWhooshSource) ListActivities(
	_ context.Context, session rider.MyWhooshSession, page, _ int,
) (MyWhooshPage, error) {
	s.calls = append(s.calls, "list")
	if s.listErr != nil {
		return MyWhooshPage{}, s.listErr
	}
	if session.AccessToken != s.accepted {
		return MyWhooshPage{}, errUnauthorized
	}
	if s.pageErr != nil && page > 1 {
		return MyWhooshPage{}, s.pageErr
	}
	if page > max(len(s.pages), 1) {
		return MyWhooshPage{}, errChanged
	}
	if len(s.pages) == 0 {
		return MyWhooshPage{Last: true}, nil
	}

	return MyWhooshPage{Rides: s.pages[page-1], Last: page == len(s.pages)}, nil
}

func (s *fakeMyWhooshSource) DownloadActivityFIT(
	_ context.Context, session rider.MyWhooshSession, _ Summary,
) ([]byte, error) {
	s.calls = append(s.calls, "download")
	if session.AccessToken != s.accepted {
		return nil, errUnauthorized
	}

	return s.fit, s.downloadErr
}

func (s *fakeMyWhooshSource) ProblemOf(err error) MyWhooshProblem {
	for known, problem := range map[error]MyWhooshProblem{
		errUnauthorized: MyWhooshUnauthorized, errBusy: MyWhooshBusy, errApproval: MyWhooshUnapproved,
		errUnreadable: MyWhooshUnreadable, errChanged: MyWhooshChanged,
	} {
		if errors.Is(err, known) {
			return problem
		}
	}

	return MyWhooshUnreachable
}

// fakeMyWhooshStore keeps a rider's credentials beside the ride storage the
// Zwift fake already has.
type fakeMyWhooshStore struct {
	*fakeZwiftStore
	setErr      error
	refusedErr  error
	credentials map[rider.CredentialName]rider.Credential
	refused     bool
}

func (s *fakeMyWhooshStore) RiderCredentials(
	context.Context, string,
) (map[rider.CredentialName]rider.Credential, error) {
	return maps.Clone(s.credentials), s.credentialsErr
}

func (s *fakeMyWhooshStore) SetRiderCredentials(
	_ context.Context, _ string, credentials map[rider.CredentialName]rider.Credential,
) error {
	if s.setErr != nil {
		return s.setErr
	}
	maps.Copy(s.credentials, credentials)

	return nil
}

func (s *fakeMyWhooshStore) HoldsRefusedRide(context.Context, string, time.Time) (bool, error) {
	return s.refused, s.refusedErr
}

func (s *fakeMyWhooshStore) ActivitiesAwaitingRecords(
	_ context.Context, _, provider string, _, _ int,
) ([]PendingActivity, error) {
	if provider != ProviderMyWhoosh {
		return nil, nil
	}

	return append([]PendingActivity(nil), s.pending...), s.pendingErr
}

func (s *fakeMyWhooshStore) status() rider.MyWhooshStatus {
	status, _, _ := rider.StoredMyWhooshStatus(s.credentials)

	return status
}

func newMyWhooshStore() *fakeMyWhooshStore {
	return &fakeMyWhooshStore{
		fakeZwiftStore: newFakeZwiftStore(),
		credentials: map[rider.CredentialName]rider.Credential{
			rider.CredentialMyWhooshEmail:    rider.NewCredential([]byte("rider@example.test")),
			rider.CredentialMyWhooshPassword: rider.NewCredential([]byte("hunter2")),
		},
	}
}

func (s *fakeMyWhooshStore) holdSession(token string) {
	s.credentials[rider.CredentialMyWhooshDevice] = rider.NewCredential([]byte("device-0"))
	s.credentials[rider.CredentialMyWhooshSession] = rider.NewMyWhooshSession(s.credentials,
		rider.MyWhooshSession{AccessToken: token, RefreshToken: "refresh", WhooshID: "whoosh"})
}

func myWhooshRide(id int64, starts time.Time, hasFile bool) MyWhooshRide {
	return MyWhooshRide{HasFile: hasFile, Listing: Listing{
		ID: id, TypeID: 68, Starts: starts, Provider: ProviderMyWhoosh, Summary: &Summary{Raw: []byte(`{}`)},
	}}
}

func pollMyWhoosh(t *testing.T, source *fakeMyWhooshSource, store *fakeMyWhooshStore) Result {
	t.Helper()
	poller, err := NewMyWhooshPoller(source, store, []int{68}, pollNow)
	require.NoError(t, err)

	return poller.Poll(t.Context(), "rider-a")
}

func TestNewMyWhooshPollerNeedsItsCollaborators(t *testing.T) {
	t.Parallel()
	_, err := NewMyWhooshPoller(nil, newMyWhooshStore(), []int{68}, pollNow)
	require.ErrorContains(t, err, "are required")
}

func TestMyWhooshPollIsNotReadyWithoutAnAccount(t *testing.T) {
	t.Parallel()
	source := &fakeMyWhooshSource{}
	store := newMyWhooshStore()
	delete(store.credentials, rider.CredentialMyWhooshPassword)
	assert.Equal(t, Result{Outcome: NotReady}, pollMyWhoosh(t, source, store), "no password")

	store = newMyWhooshStore()
	store.owner = ""
	assert.Equal(t, Result{Outcome: NotReady}, pollMyWhoosh(t, source, store), "no owner")
	assert.Empty(t, source.calls, "MyWhoosh was contacted")
}

func TestMyWhooshPollSignsInStoresAndFills(t *testing.T) {
	t.Parallel()
	source := &fakeMyWhooshSource{
		issues: "one", accepted: "one", fit: testFIT(t),
		pages: [][]MyWhooshRide{{myWhooshRide(1, at(-90), true)}, {myWhooshRide(2, at(-900), true)}},
	}
	store := newMyWhooshStore()

	result := pollMyWhoosh(t, source, store)

	assert.Equal(t, Result{Outcome: Polled, Stored: 2, RecordsStored: 2}, result)
	assert.Equal(t, []string{"sign-in", "list", "list", "download", "download"}, source.calls)
	assert.Equal(t, []string{"device-1 rider@example.test hunter2"}, source.signedInAs)
	assert.Len(t, store.records, 2)
	assert.Len(t, store.deleted, 2, "the head unit's copies were looked for")
	assert.Equal(t, rider.MyWhooshConnected, store.status())

	again := pollMyWhoosh(t, source, store)
	assert.Equal(t, Result{Outcome: Unchanged}, again)
	assert.Equal(t, "list", source.calls[len(source.calls)-1])
	assert.Len(t, source.signedInAs, 1, "the session was reused")
}

// Some rides come as a GPX file, under the same id and address as a FIT one.
func TestMyWhooshPollFillsARideFromAGPX(t *testing.T) {
	t.Parallel()
	store := newMyWhooshStore()
	source := &fakeMyWhooshSource{
		issues: "one", accepted: "one", fit: myWhooshGPX(gpxTrackPoint("0", "00", `<power>150.0</power>`)),
		pages: [][]MyWhooshRide{{myWhooshRide(1, at(-90), true)}},
	}

	assert.Equal(t, Result{Outcome: Polled, Stored: 1, RecordsStored: 1}, pollMyWhoosh(t, source, store))
	assert.Empty(t, store.unreadable)
}

// The ride keeps no reason, so the log line is the only one there is.
func TestMyWhooshPollLogsWhyARecordingWasGivenUp(t *testing.T) {
	logs := captureLogs(t)
	store := newMyWhooshStore()
	source := &fakeMyWhooshSource{
		issues: "one", accepted: "one", fit: []byte("<html>a private page</html>"),
		pages: [][]MyWhooshRide{{myWhooshRide(1, at(-90), true)}},
	}

	assert.Equal(t, 1, pollMyWhoosh(t, source, store).RecordsUnreadable)
	assert.Contains(t, logs.String(), "indoor recording could not be read")
	assert.Contains(t, logs.String(), "reason=undecodable")
	assert.NotContains(t, logs.String(), "private")
}

// Elements under other names read like a ride without sensors, and storing that
// would drop the head unit's copy and count the ride as read.
func TestMyWhooshPollGivesUpAGPXWithoutReadings(t *testing.T) {
	logs := captureLogs(t)
	store := newMyWhooshStore()
	source := &fakeMyWhooshSource{
		issues: "one", accepted: "one",
		fit:   myWhooshGPX(gpxTrackPoint("0", "00", `<watts>150</watts><heartrate>140</heartrate>`)),
		pages: [][]MyWhooshRide{{myWhooshRide(1, at(-90), true)}},
	}

	result := pollMyWhoosh(t, source, store)
	assert.Equal(t, 1, result.RecordsUnreadable)
	assert.Zero(t, result.RecordsStored)
	assert.Empty(t, store.deleted, "the head unit's copy went")
	assert.Contains(t, logs.String(), "reason=no_readings")
}

// A sign-in can disturb another device, so it is what remains when neither the
// stored session nor its refresh is accepted.
func TestMyWhooshPollRefreshesBeforeItSignsIn(t *testing.T) {
	t.Parallel()
	store := newMyWhooshStore()
	store.holdSession("stale")
	source := &fakeMyWhooshSource{issues: "one", accepted: "one"}
	assert.Equal(t, Unchanged, pollMyWhoosh(t, source, store).Outcome)
	assert.Equal(t, []string{"list", "refresh", "list"}, source.calls)
	session, _ := rider.StoredMyWhooshSession(store.credentials)
	assert.Equal(t, "one", session.AccessToken, "the refreshed session is kept")

	store.holdSession("stale")
	source = &fakeMyWhooshSource{issues: "one", accepted: "one", refreshErr: errUnauthorized}
	assert.Equal(t, Unchanged, pollMyWhoosh(t, source, store).Outcome)
	assert.Equal(t, []string{"list", "refresh", "sign-in", "list"}, source.calls)
	assert.Equal(t, []string{"device-0 rider@example.test hunter2"}, source.signedInAs, "the approved device")

	store.holdSession("stale")
	source = &fakeMyWhooshSource{refreshErr: errUpstream}
	assert.Equal(t, FailureUpstream, pollMyWhoosh(t, source, store).Failure)
	assert.Equal(t, []string{"list", "refresh"}, source.calls, "an unanswered refresh is no reason to sign in")
}

func TestMyWhooshPollSaysWhatStoppedIt(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		err     error
		status  rider.MyWhooshStatus
		failure Failure
		outcome Outcome
	}{
		"refused":     {err: errUnauthorized, status: rider.MyWhooshRefused, outcome: Failed, failure: FailureAuthorization},
		"busy":        {err: errBusy, status: rider.MyWhooshBusy, outcome: NotReady},
		"approval":    {err: errApproval, status: rider.MyWhooshApproval, outcome: NotReady},
		"changed":     {err: errChanged, status: rider.MyWhooshChanged, outcome: Failed, failure: FailureChanged},
		"unreachable": {err: errUpstream, status: rider.MyWhooshUnreachable, outcome: Failed, failure: FailureUpstream},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			store := newMyWhooshStore()
			source := &fakeMyWhooshSource{signInErr: test.err}
			assert.Equal(t, Result{Outcome: test.outcome, Failure: test.failure}, pollMyWhoosh(t, source, store))
			assert.Equal(t, test.status, store.status())
			assert.Equal(t, "device-1", string(store.credentials[rider.CredentialMyWhooshDevice].Bytes()),
				"the device id outlives a sign-in that did not succeed")

			pollMyWhoosh(t, source, store)
			want := 2
			if test.status.WaitsForRider() {
				want = 1
			}
			assert.Len(t, source.signedInAs, want, "sign-ins after a second poll")
		})
	}
}

// A session refused right after it was issued is an API that changed, and not a
// reason to sign in over and over.
func TestMyWhooshPollDoesNotLoopOverAFreshSession(t *testing.T) {
	t.Parallel()
	store := newMyWhooshStore()
	source := &fakeMyWhooshSource{issues: "one", accepted: "never"}
	assert.Equal(t, Result{Outcome: Failed, Failure: FailureChanged}, pollMyWhoosh(t, source, store))
	assert.Equal(t, []string{"sign-in", "list"}, source.calls)

	store.holdSession("stale")
	source.calls = nil
	assert.Equal(t, FailureChanged, pollMyWhoosh(t, source, store).Failure)
	assert.Equal(t, []string{"list", "refresh", "list"}, source.calls)
	assert.Equal(t, rider.MyWhooshChanged, store.status())
}

// MyWhoosh may list a ride before it has made the file, which a stored ride
// would never be asked for again.
func TestMyWhooshPollWaitsForAFile(t *testing.T) {
	t.Parallel()
	store := newMyWhooshStore()
	source := &fakeMyWhooshSource{
		issues: "one", accepted: "one", downloadErr: ErrNoActivityFile,
		pages: [][]MyWhooshRide{{myWhooshRide(1, at(-60), false), myWhooshRide(2, at(-24*60), false)}},
	}
	assert.Equal(t, Result{Outcome: Polled, Stored: 1, RecordsUnreadable: 1}, pollMyWhoosh(t, source, store))
	assert.Equal(t, []int64{2}, store.unreadable, "only the ride a day old is stored without its file")
	assert.Empty(t, store.deleted, "the head unit's copy is all there is of it")

	source.pages, source.downloadErr, source.fit = [][]MyWhooshRide{{myWhooshRide(1, at(-60), true)}}, nil, testFIT(t)
	assert.Equal(t, Result{Outcome: Polled, Stored: 1, RecordsStored: 1}, pollMyWhoosh(t, source, store))
}

func TestMyWhooshPollFinishesAnInterruptedFirstImport(t *testing.T) {
	t.Parallel()
	store := newMyWhooshStore()
	source := &fakeMyWhooshSource{
		issues: "one", accepted: "one", fit: testFIT(t), pageErr: errUpstream,
		pages: [][]MyWhooshRide{
			{myWhooshRide(3, at(-60), true), myWhooshRide(2, at(-900), true)}, {myWhooshRide(1, at(-9000), true)},
		},
	}
	assert.Equal(t, FailureUpstream, pollMyWhoosh(t, source, store).Failure)

	source.pageErr = nil
	assert.Equal(t, Result{Outcome: Polled, Stored: 3, RecordsStored: 3}, pollMyWhoosh(t, source, store))
}

func TestMyWhooshPollTellsAMissingFileFromAFailedDownload(t *testing.T) {
	t.Parallel()
	pages := [][]MyWhooshRide{{myWhooshRide(1, at(-60), true)}}
	store := newMyWhooshStore()
	source := &fakeMyWhooshSource{issues: "one", accepted: "one", pages: pages, downloadErr: errUnreadable}
	assert.Equal(t, 1, pollMyWhoosh(t, source, store).RecordsUnreadable)
	assert.Equal(t, rider.MyWhooshConnected, store.status())

	store = newMyWhooshStore()
	source.downloadErr = errUpstream
	result := pollMyWhoosh(t, source, store)
	assert.Equal(t, FailureUpstream, result.Failure)
	assert.Equal(t, 1, result.Stored)
	assert.Empty(t, store.unreadable, "the ride is asked for again")
}

// A rider who removes the account mid-poll must not find a session stored after.
func TestMyWhooshPollStoresNothingForARemovedAccount(t *testing.T) {
	t.Parallel()
	store := newMyWhooshStore()
	source := &fakeMyWhooshSource{issues: "one", accepted: "one", onSignIn: func() { clear(store.credentials) }}
	assert.Equal(t, Result{Outcome: NotReady}, pollMyWhoosh(t, source, store))
	assert.Empty(t, store.credentials)
	assert.Equal(t, []string{"sign-in"}, source.calls)
}

func TestMyWhooshPollReportsUnreadableState(t *testing.T) {
	t.Parallel()
	failure := errors.New("state failed")
	for name, spoil := range map[string]func(*fakeMyWhooshStore){
		"owner":       func(s *fakeMyWhooshStore) { s.ownerErr = failure },
		"credentials": func(s *fakeMyWhooshStore) { s.credentialsErr = failure },
		"device":      func(s *fakeMyWhooshStore) { s.setErr = failure },
		"ride":        func(s *fakeMyWhooshStore) { s.storeErr = failure },
		"copy":        func(s *fakeMyWhooshStore) { s.deleteErr = failure },
		"pending":     func(s *fakeMyWhooshStore) { s.pendingErr = failure },
		"records":     func(s *fakeMyWhooshStore) { s.recordsErr = failure },
	} {
		store := newMyWhooshStore()
		spoil(store)
		source := &fakeMyWhooshSource{
			issues: "one", accepted: "one", fit: testFIT(t), pages: [][]MyWhooshRide{{myWhooshRide(1, at(-60), true)}},
		}
		result := pollMyWhoosh(t, source, store)
		assert.Equal(t, Failed, result.Outcome, name)
		assert.Equal(t, FailureState, result.Failure, name)
	}
}

// A run cut short by a shutdown must not tell the rider that MyWhoosh is down.
func TestMyWhooshPollKeepsTheStatusWhenCutShort(t *testing.T) {
	t.Parallel()
	store := newMyWhooshStore()
	ctx, cancel := context.WithCancel(t.Context())
	poller, err := NewMyWhooshPoller(
		&fakeMyWhooshSource{signInErr: errUpstream, onSignIn: cancel}, store, []int{68}, pollNow)
	require.NoError(t, err)
	assert.Equal(t, Failed, poller.Poll(ctx, "rider-a").Outcome)
	assert.NotContains(t, store.credentials, rider.CredentialMyWhooshStatus)
}

// Wahoo notifies of a ride MyWhoosh recorded and then withholds it, so that
// refusal is a reason to check as much as a head unit's own copy is.
func TestMyWhooshIsCheckedForAHeldOrARefusedRide(t *testing.T) {
	t.Parallel()
	store := newMyWhooshStore()
	poller, err := NewMyWhooshPoller(&fakeMyWhooshSource{}, store, []int{68}, pollNow)
	require.NoError(t, err)
	check := func(want bool, name string) {
		held, holdErr := poller.HoldsTrainerCopy(t.Context(), "rider-a")
		require.NoError(t, holdErr, name)
		assert.Equal(t, want, held, name)
	}
	check(false, "neither")
	store.refused = true
	check(true, "a refused ride")
	store.refused, store.holds = false, true
	check(true, "a head unit's copy")

	store.holds, store.refusedErr = false, errors.New("unreadable")
	_, err = poller.HoldsTrainerCopy(t.Context(), "rider-a")
	require.ErrorContains(t, err, "refused ride")
	store.ownerErr = errors.New("unreadable")
	_, err = poller.HoldsTrainerCopy(t.Context(), "rider-a")
	assert.ErrorContains(t, err, "trainer copy")
}
