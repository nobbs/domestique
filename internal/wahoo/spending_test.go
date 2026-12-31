package wahoo

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type spenderKey struct{}

func madeFor(ctx context.Context, task string) context.Context {
	return context.WithValue(ctx, spenderKey{}, task)
}

// quotaServer advertises a sandbox-sized quota and spends its shortest window
// one request at a time, then answers 429 with a body no log may repeat.
func quotaServer(t *testing.T, limit int) *httptest.Server {
	t.Helper()

	answered := 0
	server := httptest.NewTLSServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		answered++
		writer.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit)+", 100, 250")
		writer.Header().Set("X-RateLimit-Remaining",
			strconv.Itoa(max(0, limit-answered))+", "+strconv.Itoa(100-answered)+", "+strconv.Itoa(250-answered))
		writer.Header().Set("X-RateLimit-Reset", "0")
		if answered > limit {
			writer.Header().Set("X-RateLimit-Reset", "240")
			writer.WriteHeader(http.StatusTooManyRequests)
			_, err := writer.Write([]byte(`{"error":"private body"}`))
			assert.NoError(t, err)

			return
		}
		writeJSON(t, writer, map[string]int64{"id": 42})
	}))
	t.Cleanup(server.Close)

	return server
}

func newSpendingClient(t *testing.T, server *httptest.Server, now *time.Time) *Client {
	t.Helper()

	client := newTestClient(t, server)
	client.now = func() time.Time { return *now }
	client.countedSince = *now
	client.spender = func(ctx context.Context) string {
		task, ok := ctx.Value(spenderKey{}).(string)
		if !ok {
			return ""
		}

		return task
	}

	return client
}

// captureLogs redirects the default logger, so its callers must not run in
// parallel.
func captureLogs(t *testing.T) *bytes.Buffer {
	t.Helper()

	buffer := &bytes.Buffer{}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buffer, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })

	return buffer
}

// A held-back request names the window that ran out and what spent it, down to
// the task that is refused having spent almost none of it.
func TestClientTracesASpentQuotaToWhatSpentIt(t *testing.T) {
	logged := captureLogs(t)
	now := time.Date(2026, time.December, 7, 19, 0, 0, 0, time.UTC)
	client := newSpendingClient(t, quotaServer(t, 5), &now)

	_, err := client.AuthenticatedUser(madeFor(t.Context(), "sync:target"), "access-token")
	require.NoError(t, err)
	now = now.Add(30 * time.Minute)
	for range 3 {
		_, err = client.AuthenticatedUser(madeFor(t.Context(), "activity:poll"), "access-token")
		require.NoError(t, err)
	}
	require.Empty(t, logged.String(), "an unspent quota was logged")
	_, err = client.AuthenticatedUser(t.Context(), "access-token")
	require.NoError(t, err)

	assert.Contains(t, logged.String(), `level=INFO msg="wahoo quota spent" task=interactive remaining=0,95,245 limit=5,100,250`)
	logged.Reset()

	_, err = client.AuthenticatedUser(madeFor(t.Context(), "sync:target"), "access-token")
	require.ErrorIs(t, err, ErrRateLimited)

	assert.Contains(t, logged.String(), `level=WARN msg="wahoo request held back by a spent quota" task=sync:target remaining=0,95,245`)
	assert.Contains(t, logged.String(), "reset_at=unknown held_until=2026-12-07T19:35:00.000Z")
	assert.Contains(t, logged.String(), `spent_5m="activity:poll=3 interactive=1"`)
	assert.Contains(t, logged.String(), `spent_1h="activity:poll=3 interactive=1 sync:target=1"`)
	assert.Contains(t, logged.String(), "counted_since=2026-12-07T19:00:00.000Z")
	assert.NotContains(t, logged.String(), "access-token")
}

func TestClientLogsARefusalWithItsAdvertisedReset(t *testing.T) {
	logged := captureLogs(t)
	now := time.Date(2026, time.December, 7, 19, 0, 0, 0, time.UTC)
	client := newSpendingClient(t, quotaServer(t, 0), &now)

	_, err := client.AuthenticatedUser(madeFor(t.Context(), "sync:target"), "access-token")
	require.ErrorIs(t, err, ErrRateLimited)

	assert.Contains(t, logged.String(), `level=WARN msg="wahoo request rate limited" task=sync:target`)
	assert.Contains(t, logged.String(), "reset_at=2026-12-07T19:04:00Z")
	assert.NotContains(t, logged.String(), "private body")
	assert.NotContains(t, logged.String(), "access-token")
}

// After a restart only the lowest count is known, and nothing was counted yet.
func TestClientLogsWhatARestoredQuotaStillKnows(t *testing.T) {
	logged := captureLogs(t)
	now := time.Date(2026, time.December, 7, 19, 0, 0, 0, time.UTC)
	client := newSpendingClient(t, quotaServer(t, 5), &now)
	client.quotaStore = &fakeQuotaStore{found: true, quota: Quota{
		ObservedAt: now, ExpiresAt: now.Add(time.Hour), NotBefore: now.Add(time.Hour),
	}}

	_, err := client.AuthenticatedUser(madeFor(t.Context(), "sync:target"), "access-token")
	require.ErrorIs(t, err, ErrRateLimited)

	assert.Contains(t, logged.String(), `remaining=0 limit="" `)
	assert.Contains(t, logged.String(), `spent_24h="" counted_since=2026-12-07T19:00:00.000Z`)
}

func TestClientForgetsRequestsOlderThanTheLongestWindow(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.December, 7, 19, 0, 0, 0, time.UTC)
	client := newSpendingClient(t, quotaServer(t, 5), &now)

	_, err := client.AuthenticatedUser(t.Context(), "access-token")
	require.NoError(t, err)
	now = now.Add(dayWindow)
	_, err = client.AuthenticatedUser(t.Context(), "access-token")
	require.NoError(t, err)

	assert.Len(t, client.spent, 1)
	assert.Equal(t, "interactive=1", client.spentWithin(dayWindow))
}

func TestWindowCountsRefusesAnythingButCounts(t *testing.T) {
	t.Parallel()

	for value, want := range map[string]string{"25, 100,250": "25,100,250", "7": "7", "": "", "25, private": ""} {
		assert.Equal(t, want, windowCounts(http.Header{"X-Ratelimit-Limit": {value}}, "X-RateLimit-Limit"), value)
	}
}
