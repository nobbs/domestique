package photon_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/photon"
)

// geocoder is a scripted instance: each call takes the next reply, and the last
// one stands from then on.
type geocoder struct {
	replies []reply
	calls   atomic.Int64
	mutex   sync.Mutex
}

type reply struct {
	retryAfter string
	status     int
	takes      time.Duration
}

func (g *geocoder) RoundTrip(request *http.Request) (*http.Response, error) {
	g.calls.Add(1)
	g.mutex.Lock()
	next := g.replies[0]
	if len(g.replies) > 1 {
		g.replies = g.replies[1:]
	}
	g.mutex.Unlock()
	select {
	case <-request.Context().Done():
		return nil, fmt.Errorf("asking: %w", request.Context().Err())
	case <-time.After(next.takes):
	}
	if next.status == 0 {
		return nil, errors.New("connection refused")
	}
	header := http.Header{}
	if next.retryAfter != "" {
		header.Set("Retry-After", next.retryAfter)
	}

	return &http.Response{
		StatusCode: next.status, Header: header, Body: io.NopCloser(strings.NewReader(answer(`"name":"Turmberg"`))),
	}, nil
}

func scripted(t *testing.T, replies ...reply) (*photon.Client, *geocoder) {
	t.Helper()
	upstream := &geocoder{replies: replies}
	client, err := photon.New(&photon.Options{BaseURL: "https://photon.test", Transport: upstream})
	require.NoError(t, err)

	return client, upstream
}

// refusedFor asserts a call was refused for its rate, and for how long.
func refusedFor(t *testing.T, err error, expected time.Duration) {
	t.Helper()
	var failure *photon.Error
	require.ErrorAs(t, err, &failure)
	assert.Equal(t, photon.FailureLimited, failure.Category)
	assert.InDelta(t, expected.Seconds(), failure.RetryAfter.Seconds(), 1)
}

func refused() reply { return reply{status: http.StatusTooManyRequests} }

func named() reply { return reply{status: http.StatusOK} }

func TestARefusalPausesForAsLongAsTheGeocoderAsks(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		retryAfter string
		pause      time.Duration
	}{
		"seconds":       {retryAfter: "90", pause: 90 * time.Second},
		"past a double": {retryAfter: "3600", pause: time.Hour},
		"past a day":    {retryAfter: "9000000", pause: 24 * time.Hour},
		// The test clock starts at midnight UTC on 1 January 2000.
		"a date":       {retryAfter: "Sat, 01 Jan 2000 00:05:00 GMT", pause: 5 * time.Minute},
		"a past date":  {retryAfter: "Fri, 31 Dec 1999 00:00:00 GMT", pause: time.Minute},
		"no time":      {pause: time.Minute},
		"nothing left": {retryAfter: "0", pause: time.Minute},
		"nonsense":     {retryAfter: "soon", pause: time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				client, upstream := scripted(t, reply{status: http.StatusTooManyRequests, retryAfter: test.retryAfter}, named())

				_, err := client.Reverse(t.Context(), 49, 8)
				refusedFor(t, err, test.pause)

				time.Sleep(test.pause - time.Second)
				_, err = client.Search(t.Context(), "Turmberg", nil)
				refusedFor(t, err, time.Second)
				assert.Equal(t, int64(1), upstream.calls.Load(), "nothing is asked during the pause")

				time.Sleep(time.Second)
				name, err := client.Reverse(t.Context(), 49, 8)
				require.NoError(t, err)
				assert.Equal(t, "Turmberg", name)
			})
		})
	}
}

func TestARefusedTestDoublesThePauseUpToAQuarterOfAnHour(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		client, upstream := scripted(t, refused(), refused(), refused(), refused(), refused(), refused(), named(), refused())

		for index, minutes := range []time.Duration{1, 2, 4, 8, 15, 15} {
			_, err := client.Reverse(t.Context(), 49, 8)
			refusedFor(t, err, minutes*time.Minute)
			assert.Equal(t, int64(index+1), upstream.calls.Load())
			time.Sleep(minutes * time.Minute)
		}

		_, err := client.Reverse(t.Context(), 49, 8)
		require.NoError(t, err)
		_, err = client.Reverse(t.Context(), 50, 8)
		refusedFor(t, err, time.Minute)
	})
}

func TestKnownNamesStillShowDuringAPause(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		client, upstream := scripted(t, named(), refused())
		_, err := client.Reverse(t.Context(), 49, 8)
		require.NoError(t, err)
		_, err = client.Reverse(t.Context(), 50, 8)
		refusedFor(t, err, time.Minute)

		name, err := client.Reverse(t.Context(), 49, 8)

		require.NoError(t, err)
		assert.Equal(t, "Turmberg", name)
		assert.Equal(t, int64(2), upstream.calls.Load())
	})
}

// reverseAll asks after count coordinates at once and answers their errors.
func reverseAll(t *testing.T, client *photon.Client, count int) []error {
	t.Helper()
	failures := make([]error, count)
	var waiting sync.WaitGroup
	for index := range count {
		waiting.Go(func() { _, failures[index] = client.Reverse(t.Context(), float64(index), 8) })
	}
	waiting.Wait()

	return failures
}

func TestOneCallTestsTheGeocoderWhileTheOthersWait(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		outcome reply
		calls   int64
	}{
		"answered": {outcome: reply{status: http.StatusOK, takes: time.Second}, calls: 1 + 20},
		"refused":  {outcome: reply{status: http.StatusTooManyRequests, takes: time.Second}, calls: 1 + 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				client, upstream := scripted(t, refused(), test.outcome, named())
				_, err := client.Reverse(t.Context(), 49, 9)
				refusedFor(t, err, time.Minute)
				time.Sleep(time.Minute)

				failures := reverseAll(t, client, 20)

				assert.Equal(t, test.calls, upstream.calls.Load())
				for _, failure := range failures {
					if test.outcome.status == http.StatusOK {
						require.NoError(t, failure)
					} else {
						refusedFor(t, failure, 2*time.Minute)
					}
				}
			})
		})
	}
}

// Twenty waypoints at once are paced 200 ms apart, so a refusal after a second
// finds some calls sent and the rest still queued: the sent ones cannot be taken
// back, the queued ones must not go out, and the burst counts as one refusal.
func TestARefusalStopsTheCallsAlreadyQueued(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		client, upstream := scripted(t, reply{status: http.StatusTooManyRequests, takes: 900 * time.Millisecond})

		for _, failure := range reverseAll(t, client, 20) {
			var limited *photon.Error
			require.ErrorAs(t, failure, &limited)
			assert.Equal(t, photon.FailureLimited, limited.Category)
			assert.LessOrEqual(t, limited.RetryAfter, time.Minute, "one burst is one refusal")
		}

		assert.Equal(t, int64(5), upstream.calls.Load())
	})
}

func TestATestWithoutAnAnswerLeavesTheNextCallToTest(t *testing.T) {
	t.Parallel()
	for name, unanswered := range map[string]reply{
		"unreachable":    {},
		"geocoder fault": {status: http.StatusBadGateway},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				client, _ := scripted(t, refused(), unanswered, refused())
				_, err := client.Reverse(t.Context(), 49, 8)
				refusedFor(t, err, time.Minute)
				time.Sleep(time.Minute)

				_, err = client.Reverse(t.Context(), 49, 8)
				var failure *photon.Error
				require.ErrorAs(t, err, &failure)
				assert.NotEqual(t, photon.FailureLimited, failure.Category)

				_, err = client.Reverse(t.Context(), 49, 8)
				refusedFor(t, err, 2*time.Minute)
			})
		})
	}
}

// Taking turns at a silent geocoder would hold the last caller for minutes.
func TestCallsWaitingOnATestThatFailsFailWithIt(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		outcome reply
		took    time.Duration
	}{
		"never answers":  {outcome: reply{status: http.StatusOK, takes: time.Hour}, took: 10 * time.Second},
		"unreachable":    {outcome: reply{takes: time.Second}, took: time.Second},
		"geocoder fault": {outcome: reply{status: http.StatusBadGateway, takes: time.Second}, took: time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				client, upstream := scripted(t, refused(), test.outcome, named())
				_, err := client.Reverse(t.Context(), 49, 9)
				refusedFor(t, err, time.Minute)
				time.Sleep(time.Minute)

				started := time.Now()
				failures := reverseAll(t, client, 20)

				assert.Equal(t, test.took, time.Since(started))
				assert.Equal(t, int64(2), upstream.calls.Load(), "the refusal and one test")
				for _, failure := range failures {
					require.Error(t, failure)
				}
				_, err = client.Reverse(t.Context(), 49, 9)
				require.NoError(t, err, "the next new call is the test")
			})
		})
	}
}

func TestAWaitingCallTakesOverATestItsBrowserAbandoned(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		client, upstream := scripted(t, refused(), reply{status: http.StatusOK, takes: 5 * time.Second}, named())
		_, err := client.Reverse(t.Context(), 49, 8)
		refusedFor(t, err, time.Minute)
		time.Sleep(time.Minute)
		ctx, cancel := context.WithCancel(t.Context())
		go func() {
			_, testErr := client.Reverse(ctx, 49, 8)
			assert.ErrorIs(t, testErr, context.Canceled)
		}()
		synctest.Wait()
		time.AfterFunc(time.Second, cancel)

		name, err := client.Reverse(t.Context(), 50, 8)

		require.NoError(t, err)
		assert.Equal(t, "Turmberg", name)
		assert.Equal(t, int64(3), upstream.calls.Load())
	})
}

func TestACallWaitingOnTheTestStopsWhenAbandoned(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		client, upstream := scripted(t, refused(), reply{status: http.StatusOK, takes: 5 * time.Second})
		_, err := client.Reverse(t.Context(), 49, 8)
		refusedFor(t, err, time.Minute)
		time.Sleep(time.Minute)
		go func() {
			_, testErr := client.Reverse(t.Context(), 49, 8)
			assert.NoError(t, testErr)
		}()
		synctest.Wait()

		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err = client.Reverse(ctx, 50, 8)

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Equal(t, int64(2), upstream.calls.Load())
		time.Sleep(5 * time.Second)
	})
}
