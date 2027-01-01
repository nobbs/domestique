// Package mywhoosh speaks the undocumented API MyWhoosh's own apps sign in to,
// used only to read a rider's own recorded rides.
package mywhoosh

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	// DefaultAuthBaseURL is the host the apps sign in at.
	DefaultAuthBaseURL = "https://services.mywhoosh.com"
	// DefaultAPIBaseURL is the host the apps read a rider's rides from.
	DefaultAPIBaseURL = "https://service14.mywhoosh.com"

	loginPath    = "/http-service/api/login"
	refreshPath  = "/http-service/api/tokens/generate"
	listingPath  = "/v2/rider/profile/activities"
	downloadPath = "/v2/rider/profile/download-activity-file"

	// loginAction is the plain sign-in, which MyWhoosh refuses while another
	// device is signed in. The action that signs that device out is never sent.
	loginAction = 1001
	// devicePlatform and deviceName are what MyWhoosh lists this service as, in
	// the account and in the email that asks the rider to approve it.
	devicePlatform = "Android"
	deviceName     = "Ride sync"

	loginTypeBusy     = 4
	loginTypeApproval = 6

	defaultTimeout   = 30 * time.Second
	maximumBodyBytes = 4 << 20
	// maximumFITBytes refuses a reply too large to be one indoor ride's file.
	maximumFITBytes = 32 << 20
)

// ErrUnauthorized reports a refused email and password, or a token a call no
// longer accepts.
var ErrUnauthorized = errors.New("mywhoosh: authorization was rejected")

// ErrSessionBusy reports a sign-in refused because another device is signed in.
var ErrSessionBusy = errors.New("mywhoosh: another device is signed in")

// ErrDeviceApproval reports a sign-in that waits for the rider to approve this
// device through MyWhoosh's email.
var ErrDeviceApproval = errors.New("mywhoosh: the device needs approval")

// ErrActivityRefused reports one ride's file that MyWhoosh refuses or no longer has.
var ErrActivityRefused = errors.New("mywhoosh: activity was refused")

// ErrUnexpected reports an answer this client does not understand, which for an
// undocumented API most often means that it changed.
var ErrUnexpected = errors.New("mywhoosh: unexpected answer")

// fitHostPattern matches only a bucket-scoped S3 virtual-hosted URL; anchored
// so neither a trailing nor a spoofed leading label can slip past it.
var fitHostPattern = regexp.MustCompile(`^[a-z0-9.-]+\.s3(\.[a-z0-9-]+)?\.amazonaws\.com$`)

// Options configures a MyWhoosh API client.
type Options struct {
	Transport   http.RoundTripper
	AuthBaseURL string
	APIBaseURL  string
	Timeout     time.Duration
}

// Session is one signed-in rider's grant.
type Session struct {
	AccessToken  string
	RefreshToken string
	// WhooshID is the account's own id, which a file request has to name.
	WhooshID string
}

// String redacts a session from every formatting verb and log line.
func (Session) String() string { return "[redacted]" }

// GoString is the same for %#v.
func (Session) GoString() string { return "[redacted]" }

// Client is a MyWhoosh API client.
type Client struct {
	httpClient  *http.Client
	authBaseURL *url.URL
	apiBaseURL  *url.URL
}

// New creates a MyWhoosh client without contacting the API.
func New(options *Options) (*Client, error) {
	if options == nil {
		return nil, errors.New("mywhoosh: options are required")
	}
	authBaseURL, err := parseOrigin(cmp.Or(options.AuthBaseURL, DefaultAuthBaseURL))
	if err != nil {
		return nil, fmt.Errorf("mywhoosh: auth base url: %w", err)
	}
	apiBaseURL, err := parseOrigin(cmp.Or(options.APIBaseURL, DefaultAPIBaseURL))
	if err != nil {
		return nil, fmt.Errorf("mywhoosh: api base url: %w", err)
	}
	timeout := cmp.Or(options.Timeout, defaultTimeout)
	if timeout < 0 {
		return nil, errors.New("mywhoosh: timeout must not be negative")
	}
	transport := options.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}

	return &Client{
		httpClient: &http.Client{
			Timeout:   timeout,
			Transport: transport,
			// A redirect could carry the password elsewhere, and would undo the
			// host check on a file URL.
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
		authBaseURL: authBaseURL,
		apiBaseURL:  apiBaseURL,
	}, nil
}

// NewDeviceID returns a random id for one rider's installation of this service.
// MyWhoosh approves and counts devices by it, so it must be kept and reused.
func NewDeviceID() string { return newUUID() }

// SignIn opens a session with a rider's own email and password. It never signs
// another device out: while one is signed in it answers ErrSessionBusy.
func (c *Client) SignIn(ctx context.Context, deviceID string, email, password []byte) (Session, error) {
	if deviceID == "" || len(email) == 0 || len(password) == 0 {
		return Session{}, errors.New("mywhoosh: device id, email and password are required")
	}
	body := map[string]any{
		"Username":      string(email),
		"Password":      string(password),
		"Platform":      devicePlatform,
		"Action":        loginAction,
		"CorrelationId": newUUID(),
		"DeviceId":      deviceID,
		"DeviceName":    deviceName,
		"Authorization": "",
	}
	request, err := newRequest(ctx, http.MethodPost, endpoint(c.authBaseURL, loginPath), body, "")
	if err != nil {
		return Session{}, err
	}
	answer, err := c.grant(request)
	if err != nil {
		return Session{}, err
	}
	if answer.AccessToken == "" || answer.WhooshID == "" {
		return Session{}, fmt.Errorf("%w: sign-in carried no session", ErrUnexpected)
	}

	return Session{
		AccessToken: answer.AccessToken, RefreshToken: answer.RefreshToken, WhooshID: answer.WhooshID,
	}, nil
}

// Refresh trades the refresh token for a fresh session without a sign-in.
func (c *Client) Refresh(ctx context.Context, session Session) (Session, error) {
	if session.RefreshToken == "" {
		return Session{}, fmt.Errorf("%w: no refresh token is held", ErrUnauthorized)
	}
	request, err := newRequest(ctx, http.MethodGet, endpoint(c.authBaseURL, refreshPath), nil, session.RefreshToken)
	if err != nil {
		return Session{}, err
	}
	answer, err := c.grant(request)
	// Whatever a refresh was refused for, only a sign-in can say what to do.
	if errors.Is(err, ErrSessionBusy) || errors.Is(err, ErrDeviceApproval) {
		return Session{}, fmt.Errorf("%w: refresh", ErrUnauthorized)
	}
	if err != nil {
		return Session{}, err
	}
	if answer.AccessToken == "" {
		return Session{}, fmt.Errorf("%w: refresh carried no session", ErrUnexpected)
	}

	return Session{
		AccessToken: answer.AccessToken,
		// An answer without a new refresh token leaves the old one valid.
		RefreshToken: cmp.Or(answer.RefreshToken, session.RefreshToken),
		WhooshID:     session.WhooshID,
	}, nil
}

// grantAnswer is the part of a sign-in or refresh answer this client reads.
type grantAnswer struct {
	//nolint:tagliatelle // MyWhoosh's sign-in API uses PascalCase.
	Success *bool `json:"Success"`
	//nolint:tagliatelle // MyWhoosh's sign-in API uses PascalCase.
	Message string `json:"Message"`
	//nolint:tagliatelle // MyWhoosh's sign-in API uses PascalCase.
	AccessToken string `json:"AccessToken"`
	//nolint:tagliatelle // MyWhoosh's sign-in API uses PascalCase.
	RefreshToken string `json:"RefreshToken"`
	//nolint:tagliatelle // MyWhoosh's sign-in API uses PascalCase.
	WhooshID string `json:"WhooshId"`
	//nolint:tagliatelle // MyWhoosh's sign-in API uses PascalCase.
	LoginType int `json:"LoginType"`
}

// grant sends a sign-in or refresh. A refusal may come under any HTTP status, so
// the body is read first; a client error it does not explain is a refusal too,
// since repeating it unchanged would only send the password again.
func (c *Client) grant(request *http.Request) (*grantAnswer, error) {
	status, body, err := c.read(request)
	if err != nil {
		return nil, err
	}
	var answer grantAnswer
	decodeErr := json.Unmarshal(body, &answer)
	refused := answer.Success != nil && !*answer.Success
	switch {
	case status == http.StatusOK && decodeErr != nil:
		return nil, fmt.Errorf("%w: response had another shape", ErrUnexpected)
	case status == http.StatusOK && !refused:
		return &answer, nil
	}
	reason := answer.refusal()
	isClientError := status >= http.StatusBadRequest && status < http.StatusInternalServerError &&
		status != http.StatusTooManyRequests
	if status == http.StatusOK || isClientError || !errors.Is(reason, ErrUnauthorized) {
		return nil, fmt.Errorf("%w: HTTP %d", reason, status)
	}

	return nil, classifyStatus(status)
}

// refusal names why a sign-in was refused. The message is only matched, never
// carried into an error.
func (a *grantAnswer) refusal() error {
	message := strings.ToLower(a.Message)
	switch {
	case a.LoginType == loginTypeBusy || strings.Contains(message, "already logged in"):
		return ErrSessionBusy
	case a.LoginType == loginTypeApproval || strings.Contains(message, "device trust"):
		return ErrDeviceApproval
	default:
		return ErrUnauthorized
	}
}

// Activities returns one page of the rider's own rides, newest first. Pages
// count from one; one past the last is refused rather than empty.
func (c *Client) Activities(ctx context.Context, session Session, page, limit int) (ActivityPage, error) {
	if session.AccessToken == "" {
		return ActivityPage{}, fmt.Errorf("%w: no session is held", ErrUnauthorized)
	}
	if page <= 0 || limit <= 0 {
		return ActivityPage{}, errors.New("mywhoosh: page and limit must be positive")
	}
	var data struct {
		Results    *[]json.RawMessage `json:"results"`
		TotalPages int                `json:"totalPages"`
	}
	body := map[string]any{"sortDate": "DESC", "page": page, "limit": limit}
	if err := c.call(ctx, listingPath, body, session, &data); err != nil {
		return ActivityPage{}, err
	}
	if data.Results == nil {
		return ActivityPage{}, fmt.Errorf("%w: listing carried no results", ErrUnexpected)
	}

	return newActivityPage(*data.Results, page, data.TotalPages)
}

// DownloadFIT reads one ride's FIT file: MyWhoosh answers a signed S3 URL,
// which is refused unless it is a bucket-scoped https S3 object.
func (c *Client) DownloadFIT(ctx context.Context, session Session, fileID string) ([]byte, error) {
	if session.AccessToken == "" || session.WhooshID == "" {
		return nil, fmt.Errorf("%w: no session is held", ErrUnauthorized)
	}
	if fileID == "" {
		return nil, fmt.Errorf("%w: no file is named", ErrActivityRefused)
	}
	var fileURL string
	body := map[string]any{"key": session.WhooshID, "fileId": fileID}
	if err := c.call(ctx, downloadPath, body, session, &fileURL); err != nil {
		if errors.Is(err, errRefusedEnvelope) {
			return nil, fmt.Errorf("%w: file request", ErrActivityRefused)
		}

		return nil, err
	}

	return c.readFile(ctx, fileURL)
}

func (c *Client) readFile(ctx context.Context, fileURL string) (data []byte, err error) {
	parsed, parseErr := url.Parse(fileURL)
	if parseErr != nil || parsed.Scheme != "https" || parsed.User != nil || !fitHostPattern.MatchString(parsed.Host) {
		return nil, fmt.Errorf("%w: file url", ErrUnexpected)
	}
	// No token travels here: the URL carries its own signature.
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), http.NoBody)
	if requestErr != nil {
		return nil, fmt.Errorf("%w: file url", ErrUnexpected)
	}
	response, doErr := c.do(request)
	if doErr != nil {
		return nil, doErr
	}
	defer func() { err = errors.Join(err, response.Body.Close()) }()

	switch status := response.StatusCode; {
	case status == http.StatusForbidden || status == http.StatusNotFound || status == http.StatusGone:
		return nil, fmt.Errorf("%w: HTTP %d", ErrActivityRefused, status)
	case status != http.StatusOK:
		return nil, classifyStatus(status)
	}
	data, readErr := io.ReadAll(io.LimitReader(response.Body, maximumFITBytes+1))
	if readErr != nil {
		return nil, errors.New("mywhoosh: fit file could not be read")
	}
	if len(data) == 0 || len(data) > maximumFITBytes {
		return nil, fmt.Errorf("%w: fit file was empty or exceeded the size limit", ErrActivityRefused)
	}

	return data, nil
}

// errRefusedEnvelope is a refusal the answer's own envelope carried under HTTP
// 200. It is an unexpected answer unless the caller knows what was refused.
var errRefusedEnvelope = fmt.Errorf("%w: refused", ErrUnexpected)

// call sends one profile request and decodes what its envelope holds.
func (c *Client) call(ctx context.Context, path string, body any, session Session, output any) error {
	request, err := newRequest(ctx, http.MethodPost, endpoint(c.apiBaseURL, path), body, session.AccessToken)
	if err != nil {
		return err
	}
	var envelope struct {
		Status *bool           `json:"status"`
		Data   json.RawMessage `json:"data"`
		Code   int             `json:"code"`
		Error  bool            `json:"error"`
	}
	if err := c.doJSON(request, &envelope); err != nil {
		return err
	}
	switch {
	case envelope.Code == http.StatusUnauthorized:
		return fmt.Errorf("%w: code %d", ErrUnauthorized, envelope.Code)
	case envelope.Error, envelope.Status != nil && !*envelope.Status,
		envelope.Code != 0 && envelope.Code != http.StatusOK:
		return fmt.Errorf("%w with code %d", errRefusedEnvelope, envelope.Code)
	}
	if err := json.Unmarshal(envelope.Data, output); err != nil {
		return fmt.Errorf("%w: data had another shape", ErrUnexpected)
	}

	return nil
}

func (c *Client) doJSON(request *http.Request, output any) error {
	status, body, err := c.read(request)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return classifyStatus(status)
	}
	if err := json.Unmarshal(body, output); err != nil {
		return fmt.Errorf("%w: response had another shape", ErrUnexpected)
	}

	return nil
}

// read sends a request and reads its bounded answer, whatever its status.
func (c *Client) read(request *http.Request) (status int, body []byte, err error) {
	response, err := c.do(request)
	if err != nil {
		return 0, nil, err
	}
	defer func() { err = errors.Join(err, response.Body.Close()) }()

	body, readErr := io.ReadAll(io.LimitReader(response.Body, maximumBodyBytes+1))
	switch {
	case response.StatusCode != http.StatusOK && (readErr != nil || len(body) > maximumBodyBytes):
		// The status alone still says enough.
		return response.StatusCode, nil, nil
	case readErr != nil:
		return 0, nil, errors.New("mywhoosh: response could not be read")
	case len(body) > maximumBodyBytes:
		return 0, nil, fmt.Errorf("%w: response exceeded the size limit", ErrUnexpected)
	}

	return response.StatusCode, body, nil
}

// do sends a request. A *url.Error carries the URL, signature included, so only
// its cause travels.
func (c *Client) do(request *http.Request) (*http.Response, error) {
	response, err := c.httpClient.Do(request)
	if err != nil {
		if urlErr, ok := errors.AsType[*url.Error](err); ok {
			err = urlErr.Err
		}

		return nil, fmt.Errorf("mywhoosh: request failed: %w", err)
	}

	return response, nil
}

// classifyStatus names a status other than 200. Overload and MyWhoosh's own
// failures are neither this account's nor a change, so they carry no sentinel.
func classifyStatus(status int) error {
	switch {
	// Some of the API answers 426 for a token it no longer accepts.
	case status == http.StatusUnauthorized || status == http.StatusUpgradeRequired:
		return fmt.Errorf("%w: HTTP %d", ErrUnauthorized, status)
	case status == http.StatusTooManyRequests || status >= http.StatusInternalServerError:
		return fmt.Errorf("mywhoosh: request returned HTTP %d", status)
	default:
		return fmt.Errorf("%w: HTTP %d", ErrUnexpected, status)
	}
}

func newRequest(ctx context.Context, method string, target *url.URL, body any, token string) (*http.Request, error) {
	var payload io.Reader = http.NoBody
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, errors.New("mywhoosh: request could not be encoded")
		}
		payload = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, target.String(), payload)
	if err != nil {
		return nil, fmt.Errorf("mywhoosh: creating request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}

	return request, nil
}

func endpoint(base *url.URL, path string) *url.URL {
	target := *base
	target.Path = path

	return &target
}

// newUUID is a random version 4 UUID, the form MyWhoosh's own apps send.
func newUUID() string {
	var raw [16]byte
	// crypto/rand.Read never fails: it ends the process instead.
	_, _ = rand.Read(raw[:])
	raw[6] = raw[6]&0x0f | 0x40
	raw[8] = raw[8]&0x3f | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", raw[:4], raw[4:6], raw[6:8], raw[8:10], raw[10:])
}

func parseOrigin(value string) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil ||
		parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
		return nil, errors.New("must be an absolute https origin")
	}

	return parsed, nil
}
