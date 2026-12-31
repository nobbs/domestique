package wahoo

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The windows Wahoo counts requests in. The longest is also how long a request
// is remembered.
const (
	shortWindow = 5 * time.Minute
	hourWindow  = time.Hour
	dayWindow   = 24 * time.Hour
)

// unattributed is who a request is counted against when nothing named itself: a
// rider at the browser rather than a background activity.
const unattributed = "interactive"

// spentRequest is one request Wahoo answered, and so counted.
type spentRequest struct {
	at      time.Time
	spender string
}

// spend remembers one answered request against whatever asked for it.
func (c *Client) spend(ctx context.Context) {
	now := c.now()
	c.spent = slices.DeleteFunc(c.spent, func(request spentRequest) bool {
		return now.Sub(request.at) >= dayWindow
	})
	c.spent = append(c.spent, spentRequest{at: now, spender: c.spenderOf(ctx)})
}

func (c *Client) spenderOf(ctx context.Context) string {
	if c.spender != nil {
		if name := c.spender(ctx); name != "" {
			return name
		}
	}

	return unattributed
}

// spentWithin counts the requests of one window by spender, as
// "activity:poll=25 sync:target=3".
func (c *Client) spentWithin(window time.Duration) string {
	now := c.now()
	counts := map[string]int{}
	for _, request := range c.spent {
		if now.Sub(request.at) < window {
			counts[request.spender]++
		}
	}
	totals := make([]string, 0, len(counts))
	for _, spender := range slices.Sorted(maps.Keys(counts)) {
		totals = append(totals, fmt.Sprintf("%s=%d", spender, counts[spender]))
	}

	return strings.Join(totals, " ")
}

// logQuota says which window ran out and what spent it. The counts reach back
// only to counted_since, because they do not survive a restart.
func (c *Client) logQuota(ctx context.Context, level slog.Level, message string) {
	// A restored reading holds the lowest count alone, not each window's.
	remaining := c.windowsRemaining
	if remaining == "" {
		remaining = strconv.Itoa(c.rateLimitRemaining)
	}
	// Wahoo names a reset only on a response that was itself limited.
	reset := "unknown"
	if c.rateLimitResetAt.After(c.now()) {
		reset = c.rateLimitResetAt.Format(time.RFC3339)
	}
	slog.Log(ctx, level, message,
		"task", c.spenderOf(ctx),
		"remaining", remaining,
		"limit", c.windowsLimit,
		"observed_at", c.quotaObservedAt,
		"reset_at", reset,
		"held_until", c.notBefore,
		"spent_5m", c.spentWithin(shortWindow),
		"spent_1h", c.spentWithin(hourWindow),
		"spent_24h", c.spentWithin(dayWindow),
		"counted_since", c.countedSince,
	)
}

// windowCounts is one of Wahoo's per-window headers in the order Wahoo lists the
// windows, or empty when it holds anything but counts.
func windowCounts(header http.Header, name string) string {
	var counts []string
	for item := range strings.SplitSeq(header.Get(name), ",") {
		count, err := strconv.Atoi(strings.TrimSpace(item))
		if err != nil {
			return ""
		}
		counts = append(counts, strconv.Itoa(count))
	}

	return strings.Join(counts, ",")
}
