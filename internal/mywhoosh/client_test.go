package mywhoosh

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testDevice = "0f0e0d0c-0b0a-4908-8706-050403020100"

func testSession() Session {
	return Session{AccessToken: "access", RefreshToken: "refresh", WhooshID: "whoosh-1"}
}

// hostTransport sends every request to one local server and keeps the host each
// was meant for, so a file URL can name the S3 host the client insists on.
type hostTransport struct {
	target *url.URL
	next   http.RoundTripper
	hosts  []string
}

func (h *hostTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	h.hosts = append(h.hosts, request.URL.Host)
	redirected := request.Clone(request.Context())
	redirected.URL.Scheme, redirected.URL.Host, redirected.Host = h.target.Scheme, h.target.Host, h.target.Host
	response, err := h.next.RoundTrip(redirected)
	if err != nil {
		return nil, fmt.Errorf("hostTransport: %w", err)
	}

	return response, nil
}

func testClient(t *testing.T, handler http.HandlerFunc) (*Client, *hostTransport) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	target, err := url.Parse(server.URL)
	require.NoError(t, err)
	transport := &hostTransport{target: target, next: server.Client().Transport}
	client, err := New(&Options{Transport: transport})
	require.NoError(t, err)

	return client, transport
}

func answering(body string) http.HandlerFunc {
	return func(writer http.ResponseWriter, _ *http.Request) { write(writer, body) }
}

// write answers a test request. A failed write shows up as the client's own
// unexpected answer.
func write(writer io.Writer, body string) {
	if _, err := io.WriteString(writer, body); err != nil {
		panic(err)
	}
}

func decodeBody(t *testing.T, request *http.Request) map[string]any {
	t.Helper()
	var body map[string]any
	assert.NoError(t, json.NewDecoder(request.Body).Decode(&body))

	return body
}

func TestNewRefusesWhatItCannotReachSafely(t *testing.T) {
	t.Parallel()
	for name, options := range map[string]*Options{
		"no options":       nil,
		"plain auth host":  {AuthBaseURL: "http://example.test"},
		"api with a path":  {APIBaseURL: "https://example.test/v2"},
		"negative timeout": {Timeout: -time.Second},
	} {
		_, err := New(options)
		require.Error(t, err, name)
	}
	_, err := New(&Options{})
	assert.NoError(t, err, "the defaults")
}

// The plain sign-in is refused while another device is signed in. Any other
// action would sign that device out, in the middle of a ride.
func TestSignInNeverForcesAnotherDeviceOut(t *testing.T) {
	t.Parallel()
	client, transport := testClient(t, func(writer http.ResponseWriter, request *http.Request) {
		assert.Equal(t, loginPath, request.URL.Path)
		assert.Empty(t, request.Header.Get("Authorization"))
		body := decodeBody(t, request)
		assert.InDelta(t, 1001, body["Action"], 0, "action")
		assert.Equal(t, "rider@example.test", body["Username"])
		assert.Equal(t, "hunter2", body["Password"])
		assert.Equal(t, testDevice, body["DeviceId"])
		assert.NotContains(t, strings.ToLower(fmt.Sprint(body)), "domestique", "the service names itself to nobody")
		write(writer,
			`{"Success":true,"LoginType":1,"AccessToken":"access","RefreshToken":"refresh","WhooshId":"whoosh-1"}`)
	})

	session, err := client.SignIn(t.Context(), testDevice, []byte("rider@example.test"), []byte("hunter2"))
	require.NoError(t, err)
	assert.Equal(t, testSession(), session)
	assert.Equal(t, []string{"services.mywhoosh.com"}, transport.hosts)
}

func TestSignInNamesWhyItWasRefused(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		want error
		body string
	}{
		"busy by type":        {want: ErrSessionBusy, body: `{"Success":false,"LoginType":4}`},
		"busy by message":     {want: ErrSessionBusy, body: `{"Success":false,"Message":"User Already logged in"}`},
		"approval by type":    {want: ErrDeviceApproval, body: `{"Success":false,"LoginType":6}`},
		"approval by message": {want: ErrDeviceApproval, body: `{"Success":false,"Message":"Device trust verification required"}`},
		"wrong password":      {want: ErrUnauthorized, body: `{"Success":false,"Message":"secret detail"}`},
		"no session":          {want: ErrUnexpected, body: `{"Success":true}`},
		"not json":            {want: ErrUnexpected, body: `<html>`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, _ := testClient(t, answering(test.body))
			_, err := client.SignIn(t.Context(), testDevice, []byte("rider@example.test"), []byte("hunter2"))
			require.ErrorIs(t, err, test.want)
			assert.NotContains(t, err.Error(), "secret detail")
			assert.NotContains(t, err.Error(), "hunter2")
		})
	}
	client, _ := testClient(t, answering(`{}`))
	_, err := client.SignIn(t.Context(), "", []byte("rider@example.test"), []byte("hunter2"))
	assert.ErrorContains(t, err, "are required", "a sign-in without a device id")
}

// The codes MyWhoosh refuses a sign-in with are not known, and one taken for an
// outage would send the password again with every poll.
func TestSignInIsRefusedUnderAnyStatus(t *testing.T) {
	t.Parallel()
	const busy, approval, refused = `{"LoginType":4}`, `{"Success":false,"Message":"Device trust"}`, `{"Success":false}`
	type answer struct {
		want   error
		body   string
		status int
	}
	tests := map[string]answer{
		"busy 409":     {status: http.StatusConflict, body: busy, want: ErrSessionBusy},
		"busy 500":     {status: http.StatusInternalServerError, body: busy, want: ErrSessionBusy},
		"approval 403": {status: http.StatusForbidden, body: approval, want: ErrDeviceApproval},
		"approval 423": {status: http.StatusLocked, body: approval, want: ErrDeviceApproval},
	}
	for _, status := range []int{400, 401, 403, 404, 409, 422, 423} {
		tests[fmt.Sprint("refused ", status)] = answer{status: status, body: refused, want: ErrUnauthorized}
		tests[fmt.Sprint("unexplained ", status)] = answer{status: status, body: `<html>`, want: ErrUnauthorized}
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, _ := testClient(t, func(writer http.ResponseWriter, _ *http.Request) {
				writer.WriteHeader(test.status)
				write(writer, test.body)
			})
			_, err := client.SignIn(t.Context(), testDevice, []byte("rider@example.test"), []byte("hunter2"))
			require.ErrorIs(t, err, test.want)

			_, err = client.Refresh(t.Context(), testSession())
			assert.ErrorIs(t, err, ErrUnauthorized, "a refused refresh leads to a sign-in, whatever its reason")
		})
	}
	for _, status := range []int{http.StatusTooManyRequests, http.StatusInternalServerError, http.StatusBadGateway} {
		client, _ := testClient(t, func(writer http.ResponseWriter, _ *http.Request) {
			writer.WriteHeader(status)
			write(writer, refused)
		})
		_, err := client.SignIn(t.Context(), testDevice, []byte("rider@example.test"), []byte("hunter2"))
		require.ErrorContains(t, err, fmt.Sprint(status))
		assert.NotErrorIs(t, err, ErrUnauthorized, "overload says nothing about the password")
	}
}

func TestRefreshRenewsWithoutAPassword(t *testing.T) {
	t.Parallel()
	client, _ := testClient(t, func(writer http.ResponseWriter, request *http.Request) {
		assert.Equal(t, http.MethodGet, request.Method)
		assert.Equal(t, refreshPath, request.URL.Path)
		assert.Equal(t, "Bearer refresh", request.Header.Get("Authorization"))
		write(writer, `{"Success":true,"AccessToken":"second"}`)
	})

	session, err := client.Refresh(t.Context(), testSession())
	require.NoError(t, err)
	assert.Equal(t, Session{AccessToken: "second", RefreshToken: "refresh", WhooshID: "whoosh-1"}, session,
		"what the answer leaves out is kept")

	_, err = client.Refresh(t.Context(), Session{AccessToken: "access"})
	require.ErrorIs(t, err, ErrUnauthorized, "no refresh token")
	refused, _ := testClient(t, answering(`{"Success":false}`))
	_, err = refused.Refresh(t.Context(), testSession())
	require.ErrorIs(t, err, ErrUnauthorized)
	empty, _ := testClient(t, answering(`{}`))
	_, err = empty.Refresh(t.Context(), testSession())
	assert.ErrorIs(t, err, ErrUnexpected)
}

func TestActivitiesReadsOnePage(t *testing.T) {
	t.Parallel()
	client, transport := testClient(t, func(writer http.ResponseWriter, request *http.Request) {
		assert.Equal(t, listingPath, request.URL.Path)
		assert.Equal(t, "Bearer access", request.Header.Get("Authorization"))
		body := decodeBody(t, request)
		assert.Equal(t, "DESC", body["sortDate"])
		assert.InDelta(t, 2, body["page"], 0)
		write(writer, `{"error":false,"code":200,"data":{"currentPage":2,"totalPages":3,"results":[
			{"id":"ride-1","sportType":"cycling","startDatetime":"2026-12-30T18:00:00.000Z","rideDuration":"01:02:03.5",
			 "activityFileId":"file-1","distance":12.5,"elevation":"210"},
			{"id":"","startDatetime":"2026-12-30T18:00:00Z"},
			{"id":"run-1","sportType":"running","startDatetime":"2026-12-29T18:00:00+02:00","distance":null}]}}`)
	})

	page, err := client.Activities(t.Context(), testSession(), 2, 30)
	require.NoError(t, err)
	assert.Equal(t, []string{"service14.mywhoosh.com"}, transport.hosts)
	assert.False(t, page.Last)
	require.Len(t, page.Activities, 2, "an entry without an id costs only itself")
	ride := page.Activities[0]
	assert.Equal(t, Activity{
		SourceID: "ride-1", Sport: "cycling", FileID: "file-1",
		StartedAt:      time.Date(2026, 12, 30, 18, 0, 0, 0, time.UTC),
		DistanceMetres: 12_500, RideSeconds: 3723.5, AscentMetres: 210,
	}, ride)
	assert.True(t, ride.IsRide())
	assert.False(t, page.Activities[1].IsRide(), "a run")
	assert.Equal(t, time.Date(2026, 12, 29, 16, 0, 0, 0, time.UTC), page.Activities[1].StartedAt)
}

// A page past the last one is refused, so the last has to be recognised.
func TestActivitiesRecognisesTheLastPage(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"counted": `{"code":200,"data":{"totalPages":1,"results":[{"id":"a","startDatetime":"2026-12-30T18:00:00Z"}]}}`,
		"empty":   `{"code":200,"data":{"totalPages":9,"results":[]}}`,
	} {
		client, _ := testClient(t, answering(body))
		page, err := client.Activities(t.Context(), testSession(), 1, 30)
		require.NoError(t, err, name)
		assert.True(t, page.Last, name)
	}
}

func TestActivitiesNamesWhatWentWrong(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		want error
		body string
		code int
	}{
		"token in the envelope": {want: ErrUnauthorized, body: `{"error":true,"code":401}`},
		"token by status":       {want: ErrUnauthorized, code: http.StatusUnauthorized},
		"token by 426":          {want: ErrUnauthorized, code: http.StatusUpgradeRequired},
		"refused":               {want: ErrUnexpected, body: `{"error":true,"code":422}`},
		"status false":          {want: ErrUnexpected, body: `{"status":false}`},
		"no data":               {want: ErrUnexpected, body: `{"code":200}`},
		"no results":            {want: ErrUnexpected, body: `{"code":200,"data":{}}`},
		"renamed fields":        {want: ErrUnexpected, body: `{"code":200,"data":{"results":[{"uuid":"a"},[]]}}`},
		"moved":                 {want: ErrUnexpected, code: http.StatusNotFound},
		"redirect":              {want: ErrUnexpected, code: http.StatusFound},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client, _ := testClient(t, func(writer http.ResponseWriter, _ *http.Request) {
				if test.code != 0 {
					writer.WriteHeader(test.code)
				}
				write(writer, test.body)
			})
			_, err := client.Activities(t.Context(), testSession(), 1, 30)
			assert.ErrorIs(t, err, test.want)
		})
	}

	// MyWhoosh's own trouble is neither this account's nor a change.
	client, _ := testClient(t, func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusBadGateway) })
	_, err := client.Activities(t.Context(), testSession(), 1, 30)
	require.ErrorContains(t, err, "HTTP 502")
	require.NotErrorIs(t, err, ErrUnexpected)
	require.NotErrorIs(t, err, ErrUnauthorized)

	_, err = client.Activities(t.Context(), Session{}, 1, 30)
	require.ErrorIs(t, err, ErrUnauthorized)
	_, err = client.Activities(t.Context(), testSession(), 0, 30)
	assert.ErrorContains(t, err, "must be positive")
}

func TestAnOversizedAnswerIsRefused(t *testing.T) {
	t.Parallel()
	client, _ := testClient(t, answering(strings.Repeat(" ", maximumBodyBytes+1)))
	_, err := client.Activities(t.Context(), testSession(), 1, 30)
	assert.ErrorIs(t, err, ErrUnexpected)
}

func TestDownloadFITReadsTheSignedFileWithoutTheToken(t *testing.T) {
	t.Parallel()
	client, transport := testClient(t, func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == downloadPath {
			assert.Equal(t, map[string]any{"key": "whoosh-1", "fileId": "file-1"}, decodeBody(t, request))
			write(writer, `{"code":200,"data":"https://bucket.s3.eu-west-1.amazonaws.com/ride/1?X-Amz-Signature=s"}`)

			return
		}
		assert.Empty(t, request.Header.Get("Authorization"), "the token must not reach S3")
		assert.Equal(t, "X-Amz-Signature=s", request.URL.RawQuery)
		write(writer, "fit")
	})

	data, err := client.DownloadFIT(t.Context(), testSession(), "file-1")
	require.NoError(t, err)
	assert.Equal(t, "fit", string(data))
	assert.Equal(t, []string{"service14.mywhoosh.com", "bucket.s3.eu-west-1.amazonaws.com"}, transport.hosts)
}

func TestDownloadFITRefusesAnyOtherLocation(t *testing.T) {
	t.Parallel()
	for _, location := range []string{
		"http://bucket.s3.amazonaws.com/a", "https://169.254.169.254/latest", "https://s3.amazonaws.com.evil.test/a",
		"https://bucket.s3.amazonaws.com:8443/a", "https://user@bucket.s3.amazonaws.com/a", "",
	} {
		client, transport := testClient(t, answering(fmt.Sprintf(`{"code":200,"data":%q}`, location)))
		_, err := client.DownloadFIT(t.Context(), testSession(), "file-1")
		require.ErrorIs(t, err, ErrUnexpected, location)
		assert.Len(t, transport.hosts, 1, "the location was contacted: %s", location)
	}
}

func TestDownloadFITTellsAMissingFileFromTheRest(t *testing.T) {
	t.Parallel()
	const file = `{"code":200,"data":"https://bucket.s3.amazonaws.com/a?sig=topsecret"}`
	for name, test := range map[string]struct {
		want  error
		first string
		code  int
	}{
		"refused by the envelope": {want: ErrActivityRefused, first: `{"error":true,"code":404}`},
		"token refused":           {want: ErrUnauthorized, first: `{"code":401}`},
		"expired link":            {want: ErrActivityRefused, first: file, code: http.StatusForbidden},
		"redirected":              {want: ErrUnexpected, first: file, code: http.StatusFound},
		"empty":                   {want: ErrActivityRefused, first: file, code: http.StatusOK},
	} {
		client, _ := testClient(t, func(writer http.ResponseWriter, request *http.Request) {
			if request.URL.Path == downloadPath {
				write(writer, test.first)

				return
			}
			writer.WriteHeader(test.code)
		})
		_, err := client.DownloadFIT(t.Context(), testSession(), "file-1")
		require.ErrorIs(t, err, test.want, name)
		assert.NotContains(t, err.Error(), "topsecret", name)
	}
	client, _ := testClient(t, answering(""))
	_, err := client.DownloadFIT(t.Context(), testSession(), "")
	require.ErrorIs(t, err, ErrActivityRefused, "no file")
	_, err = client.DownloadFIT(t.Context(), Session{}, "file-1")
	assert.ErrorIs(t, err, ErrUnauthorized, "no session")
}

// failingTransport fails as the network does; the error http.Client wraps it in
// carries the URL, which for a file is a signed one.
type failingTransport struct{}

func (failingTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("cut off")
}

func TestANetworkFailureCarriesNoURL(t *testing.T) {
	t.Parallel()
	client, err := New(&Options{Transport: failingTransport{}})
	require.NoError(t, err)
	_, err = client.readFile(t.Context(), "https://bucket.s3.amazonaws.com/a?sig=topsecret")
	require.ErrorContains(t, err, "cut off")
	assert.NotContains(t, err.Error(), "topsecret")
}

func TestSessionRedactsItself(t *testing.T) {
	t.Parallel()
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		assert.Equal(t, "[redacted]", fmt.Sprintf(verb, testSession()), verb)
	}
}

func TestDeviceIDsAreRandomUUIDs(t *testing.T) {
	t.Parallel()
	first, second := NewDeviceID(), NewDeviceID()
	assert.Regexp(t, `^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, first)
	assert.NotEqual(t, first, second)
}

// A stored ride is keyed by this number, so it must never change.
func TestActivityIDIsStableAndPositive(t *testing.T) {
	t.Parallel()
	ride, other := Activity{SourceID: "ride-1"}, Activity{SourceID: "ride-2"}
	assert.Equal(t, int64(7089280167339417815), ride.ID())
	assert.NotEqual(t, ride.ID(), other.ID())
	assert.Positive(t, other.ID())
}

func TestSummaryNamesTheFile(t *testing.T) {
	t.Parallel()
	with, without := Activity{SourceID: "a", FileID: "file-1"}, Activity{SourceID: "a"}
	raw, err := with.Summary()
	require.NoError(t, err)
	fileID, found := FileIDOf(raw)
	assert.True(t, found)
	assert.Equal(t, "file-1", fileID)

	raw, err = without.Summary()
	require.NoError(t, err)
	_, found = FileIDOf(raw)
	assert.False(t, found)
	_, found = FileIDOf([]byte("nonsense"))
	assert.False(t, found)
}

func TestRideSecondsReadsOnlyAClockFigure(t *testing.T) {
	t.Parallel()
	for value, want := range map[string]float64{"00:01:30": 90, "10:00:00.25": 36000.25, "": 0, "1:2": 0, "a:b:c": 0, "00:-1:00": 0} {
		assert.InDelta(t, want, rideSeconds(value), 1e-9, value)
	}
}
