// Package openmeteogrid relays bytes from Open-Meteo's public spatial data
// files, one model's worth, to whoever asks. It decodes nothing: the reader on
// the other end already knows the ICON-D2 file format and its own chunking, so
// this owns exactly two upstream shapes and nothing about what is inside them.
package openmeteogrid

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	defaultBaseURL = "https://openmeteo.s3.amazonaws.com"
	defaultTimeout = 15 * time.Second
	// model is the one this service's browser bundle ever asks for. Fixed here
	// rather than taken from a caller, so the object key this package builds
	// can never be pointed at another path in the bucket.
	model = "dwd_icon_d2_native"

	// validStampFormat has no zone suffix: the bucket's own filenames drop it,
	// keeping only the two digits of the minute (always "00" in practice).
	validStampFormat = "2006-01-02T1504"

	// defaultLatestTTL: a new run lands roughly hourly, and the browser's own
	// reader already trusts a manifest for this long.
	defaultLatestTTL = 60 * time.Second
)

// Options configures an openmeteogrid client. There is no API key: the bucket
// is public.
type Options struct {
	Transport http.RoundTripper
	// Now is the clock the manifest cache's expiry is judged against. Nil is
	// time.Now.
	Now     func() time.Time
	BaseURL string
	Timeout time.Duration
	// LatestTTL bounds how long a Latest answer is shared across every
	// caller. Zero is 60 seconds; negative is an error.
	LatestTTL time.Duration
}

// Client relays Open-Meteo's spatial data. The host is hardcoded: BaseURL
// exists to be overridden by a test, not by an operator, the same as
// internal/openmeteo's.
type Client struct {
	client    *http.Client
	baseURL   *url.URL
	now       func() time.Time
	manifest  *manifestCache
	latestTTL time.Duration
}

// New creates an openmeteogrid client without contacting the upstream bucket.
func New(options *Options) (*Client, error) {
	if options == nil {
		return nil, errors.New("openmeteogrid: options are required")
	}
	baseURL := options.BaseURL
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	parsedBaseURL, err := parseOrigin(baseURL)
	if err != nil {
		return nil, fmt.Errorf("openmeteogrid: base url: %w", err)
	}
	timeout := options.Timeout
	if timeout == 0 {
		timeout = defaultTimeout
	}
	if timeout < 0 {
		return nil, errors.New("openmeteogrid: timeout must be positive")
	}
	transport := options.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	now := options.Now
	if now == nil {
		now = time.Now
	}
	latestTTL := options.LatestTTL
	if latestTTL == 0 {
		latestTTL = defaultLatestTTL
	}
	if latestTTL < 0 {
		return nil, errors.New("openmeteogrid: latest ttl must be positive")
	}

	return &Client{
		client:    &http.Client{Timeout: timeout, Transport: transport},
		baseURL:   parsedBaseURL,
		now:       now,
		latestTTL: latestTTL,
		manifest:  newManifestCache(),
	}, nil
}

// Latest fetches the model's own capture manifest: its reference time and the
// valid times it currently publishes. The caller decodes it; this package
// only moves the bytes. A 2xx answer is shared across every caller for
// LatestTTL; a matching If-None-Match is answered 304 from that copy.
func (c *Client) Latest(ctx context.Context, conditional http.Header) (*http.Response, error) {
	if entry, ok := c.manifest.lookup(c.now()); ok {
		return respondFromManifest(entry, conditional), nil
	}

	// The shared fetch runs detached from any one caller's cancellation, so a
	// leader giving up cannot fail the followers; the client timeout bounds it.
	// It stores its own result before returning, rather than leaving that to
	// whichever caller happens to read the singleflight channel: a leader that
	// gave up never reads it, and a follower arriving after the fetch has
	// already left the group would otherwise race the cache write and start a
	// second fetch of its own.
	results := c.manifest.group.DoChan("latest", func() (any, error) {
		if entry, ok := c.manifest.lookup(c.now()); ok {
			return entry, nil
		}

		entry, err := c.fetchManifestEntry(context.WithoutCancel(ctx))
		if err != nil {
			return nil, err
		}
		if entry.cacheable {
			c.manifest.store(entry, c.now().Add(c.latestTTL))
		}

		return entry, nil
	})
	var result singleflight.Result
	select {
	case result = <-results:
	case <-ctx.Done():
		return nil, fmt.Errorf("openmeteogrid: manifest request abandoned: %w", ctx.Err())
	}
	if result.Err != nil {
		return nil, result.Err
	}
	entry, ok := result.Val.(*manifestCacheEntry)
	if !ok {
		return nil, errors.New("openmeteogrid: manifest fetch returned an unexpected value")
	}

	return respondFromManifest(entry, conditional), nil
}

// fetchManifestEntry buffers one unconditional upstream answer so every caller
// sharing the miss, and every hit after it, is served from the same bytes.
func (c *Client) fetchManifestEntry(ctx context.Context) (*manifestCacheEntry, error) {
	endpoint := *c.baseURL
	endpoint.Path = "/data_spatial/" + model + "/latest.json"
	response, err := c.do(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	//nolint:errcheck // Closed once the body below is read; a close failure changes nothing this method returns.
	defer func() { _ = response.Body.Close() }()

	body, readErr := io.ReadAll(io.LimitReader(response.Body, maxManifestBodyBytes+1))
	if readErr != nil {
		return nil, fmt.Errorf("openmeteogrid: response could not be read: %w", readErr)
	}
	if len(body) > maxManifestBodyBytes {
		return nil, errors.New("openmeteogrid: manifest larger than this client buffers")
	}

	return &manifestCacheEntry{
		status:    response.StatusCode,
		header:    forwardedManifestHeaders(response.Header),
		body:      body,
		cacheable: response.StatusCode >= http.StatusOK && response.StatusCode < http.StatusMultipleChoices,
	}, nil
}

// Object fetches one .om file's bytes, or answers a HEAD, for the run named by
// referenceTime and the hour named by validTime. The caller closes the
// returned response's body, the same contract http.Client.Do itself has.
func (c *Client) Object(
	ctx context.Context, referenceTime, validTime time.Time, method string, conditional http.Header,
) (*http.Response, error) {
	if method != http.MethodGet && method != http.MethodHead {
		return nil, errors.New("openmeteogrid: method must be GET or HEAD")
	}
	utc := referenceTime.UTC()
	// The run's own hour, forced to :00 the way the bucket's own directories
	// are — mirrors openMeteoGrid.ts's omUrl exactly rather than trusting
	// whatever minute a caller's Date happens to carry.
	dir := fmt.Sprintf(
		"%04d/%02d/%02d/%02d00Z", utc.Year(), utc.Month(), utc.Day(), utc.Hour(),
	)
	endpoint := *c.baseURL
	endpoint.Path = "/data_spatial/" + model + "/" + dir + "/" + validTime.UTC().Format(validStampFormat) + ".om"

	return c.do(ctx, method, endpoint.String(), conditional)
}

func (c *Client) do(ctx context.Context, method, endpoint string, conditional http.Header) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, method, endpoint, http.NoBody)
	if err != nil {
		return nil, fmt.Errorf("openmeteogrid: creating request: %w", err)
	}
	// The only entries of a caller's conditional header this package forwards
	// upstream; everything else is dropped.
	for _, name := range [...]string{"Range", "If-None-Match", "If-Modified-Since", "If-Range"} {
		if value := conditional.Get(name); value != "" {
			request.Header.Set(name, value)
		}
	}
	// net/http adds Accept-Encoding: gzip and transparently decompresses
	// otherwise, desyncing the relayed ETag/Content-Length from the body this
	// package promises to pass through unchanged.
	request.Header.Set("Accept-Encoding", "identity")

	response, err := c.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("openmeteogrid: request failed: %w", err)
	}

	return response, nil
}

func parseOrigin(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return nil, errors.New("must be an absolute https origin")
	}

	return parsed, nil
}
