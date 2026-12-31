package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/session"
)

const (
	testReadToken  = "read-api-token"
	testWriteToken = "write-api-token"
)

// fakeTokens stands in for the API token service: one read-only token, one that
// may write, and a record of what was created and revoked.
type fakeTokens struct {
	err      error
	created  []session.Token
	revoked  []int64
	lifetime time.Duration
}

func (f *fakeTokens) Verify(_ context.Context, wire string) (session.Identity, error) {
	if f.err != nil {
		return session.Identity{}, f.err
	}
	identity := session.Identity{Subject: testSubject, Display: testDisplay, Admin: true}
	switch wire {
	case testReadToken:
		identity.Token = &session.Token{ID: 1}
	case testWriteToken:
		identity.Token = &session.Token{ID: 2, Writable: true}
	default:
		return session.Identity{}, session.ErrTokenInvalid
	}

	return identity, nil
}

func (f *fakeTokens) Create(
	_ context.Context, owner session.Identity, name string, writable bool, lifetime time.Duration,
) (string, session.Token, error) {
	if f.err != nil {
		return "", session.Token{}, f.err
	}
	createdAt := time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC)
	token := session.Token{
		ID: 3, Name: name, Owner: owner.Display, Writable: writable,
		CreatedAt: createdAt,
	}
	if lifetime != session.NoExpiry {
		token.ExpiresAt = createdAt.Add(lifetime)
	}
	f.created, f.lifetime = append(f.created, token), lifetime

	return "domestique_secret-value", token, nil
}

func (f *fakeTokens) List(context.Context) ([]session.Token, error) {
	return []session.Token{
		{ID: 2, Name: "deploys", Owner: testDisplay, Writable: true, LastUsedAt: time.Unix(1_800_000_000, 0)},
		{ID: 1, Name: "reader", Owner: testDisplay},
	}, f.err
}

func (f *fakeTokens) Revoke(_ context.Context, id int64) (bool, error) {
	f.revoked = append(f.revoked, id)

	return id == 1, f.err
}

// newTokenHandler registers every optional group a token could reach.
func newTokenHandler(t *testing.T, tokens Tokens, sessions Sessions) *Handler {
	t.Helper()
	handler, err := New(
		&Options{
			contract: testContract, Alerts: &fakeAlerts{},
			Tasks:    &fakeTasks{registered: []RegisteredTask{{Name: "sync:source"}}},
			Settings: settingsWith(testBasemaps()), Sessions: sessions, Tokens: tokens,
			Plans: &fakePlans{}, Places: &fakePlaces{}, Snapper: &fakeSnapper{}, PlanDeliveries: &fakePlanDeliveries{},
			RegionBorders:    squareBorders,
			BrowserOriginURL: testBrowserOriginURL,
		},
		&fakeOAuth{}, &fakeState{}, &fakeSync{accepted: true}, &fakeAssets{}, &fakeWeather{}, &fakeWeatherGrid{},
	)
	require.NoError(t, err, "New()")

	return handler
}

func tokenRequest(t *testing.T, method, target, token string) *http.Request {
	t.Helper()
	request := httptest.NewRequestWithContext(t.Context(), method, target, http.NoBody)
	request.Header.Set("Authorization", "Bearer "+token)

	return request
}

func errorCode(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if response.Code < http.StatusBadRequest {
		return ""
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body), response.Body.String())

	return body.Error.Code
}

// Everything any token may read. An operation added to the contract with
// apiToken belongs here only by decision.
var tokenReads = []string{ //nolint:gochecknoglobals // A fixed expectation.
	"GET /v1/activities",
	"GET /v1/activities/fitness",
	"GET /v1/activities/{activityId}/heartRateDistribution",
	"GET /v1/activities/{activityId}/series/{series}",
	"GET /v1/activities/{activityId}/splits",
	"GET /v1/activities/{activityId}/track",
	"GET /v1/places/reverse",
	"GET /v1/places/search",
	"GET /v1/places/snap",
	"GET /v1/plans",
	"GET /v1/plans/{planId}",
	"GET /v1/plans/{planId}/delivery",
	"GET /v1/providers/{provider}/routes/{routeId}/stages/{stage}",
	"GET /v1/providers/{provider}/routes/{routeId}/stages/{stage}/geometry",
	"GET /v1/providers/{provider}/sourceRoutes/{sourceRouteId}/routes/{stageOrder}",
	"GET /v1/providers/{provider}/sourceRoutes/{sourceRouteId}/routes/{stageOrder}/activities",
	"GET /v1/providers/{provider}/sourceRoutes/{sourceRouteId}/routes/{stageOrder}/climbs",
	"GET /v1/providers/{provider}/sourceRoutes/{sourceRouteId}/routes/{stageOrder}/geometry",
	"GET /v1/regions/borders",
	"GET /v1/routes",
	"GET /v1/routes/{routeId}/stages/{stage}",
	"GET /v1/routes/{routeId}/stages/{stage}/geometry",
	"GET /v1/settings",
	"GET /v1/settings/rider",
	"GET /v1/status",
	"GET /v1/sync/runs",
	"GET /v1/tasks",
	"GET /v1/tasks/runs",
	"GET /v1/weather",
	"GET /v1/weather-grid/latest",
	"GET /v1/weather-grid/object",
	"GET /v1/webui/config",
	"GET /v1/zwift/worlds/{worldId}/map",
}

// Everything a writable token may change. An operation added to the contract
// is closed to tokens until it says otherwise, and has to be added here to be
// opened: nothing that holds a credential, connects an account, or issues a
// token belongs in this list.
var tokenWrites = []string{ //nolint:gochecknoglobals // A fixed expectation.
	"DELETE /v1/plans/{planId}",
	"POST /v1/activities/{activityId}/reanalyse",
	"POST /v1/plans",
	"POST /v1/plans/route",
	"POST /v1/providers/{provider}/routes/{routeId}/stages/{stage}/reprocess",
	"POST /v1/providers/{provider}/sourceRoutes/{sourceRouteId}/routes/{stageOrder}/reprocess",
	"POST /v1/routes/{routeId}/stages/{stage}/reprocess",
	"POST /v1/tasks/{name}/run",
	"POST /v1/tasks/{name}/run/{argument}",
	"PUT /v1/plans/{planId}",
	"PUT /v1/settings/alerts",
	"PUT /v1/settings/basemaps",
	"PUT /v1/settings/features",
	"PUT /v1/settings/rider",
	"PUT /v1/settings/surface",
	"PUT /v1/settings/sync",
	"PUT /v1/settings/timezone",
	"PUT /v1/tasks/{name}/schedule",
}

// Every operation in the contract, asked with a read-only and with a writable
// token and no Origin: the reads listed above are open to both, the writes
// listed above to the second, and everything else to neither.
func TestWhatAnAPITokenMayReach(t *testing.T) {
	t.Parallel()

	handler := newTokenHandler(t, &fakeTokens{}, newFakeSessions())
	values := strings.NewReplacer(
		"{provider}", "veloplanner", "{sourceRouteId}", "12", "{stageOrder}", "1", "{routeId}", "12", "{stage}", "1",
		"{target}", "rider-a", "{planId}", "7", "{tokenId}", "1", "{activityId}", "1", "{worldId}", "1",
		"{name}", "sync:source", "{argument}", "a",
	)
	ask := func(method, path, token string) (int, string) {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, tokenRequest(t, method, values.Replace(path), token))

		return response.Code, errorCode(t, response)
	}

	document := loadOpenAPIContract(t)
	assert.Equal(t, []map[string][]string{{sessionScheme: {}}}, document.Security,
		"an operation that names no security of its own must be closed to tokens")
	reads, writes := []string{}, []string{}
	for path, operations := range document.Paths {
		for name, operation := range operations {
			method := strings.ToUpper(name)
			if path == "/healthz" || slices.Contains(operation.Tags, readinessTag) {
				continue
			}
			readStatus, readCode := ask(method, path, testReadToken)
			writeStatus, writeCode := ask(method, path, testWriteToken)
			operationName := method + " " + path

			switch {
			case strings.HasPrefix(path, "/oauth/"):
				assert.Equal(t, http.StatusUnauthorized, readStatus, operationName)
				assert.Equal(t, http.StatusUnauthorized, writeStatus, operationName)
			case method == http.MethodGet || method == http.MethodHead:
				assert.Equal(t, readCode, writeCode, operationName)
				if readStatus != http.StatusForbidden {
					assert.NotEqual(t, http.StatusUnauthorized, readStatus, operationName)
					reads = append(reads, operationName)

					continue
				}
				assert.Equal(t, "token_not_admitted", readCode, operationName)
			default:
				assert.Equal(t, http.StatusForbidden, readStatus, operationName)
				assert.Equal(t, "token_read_only", readCode, operationName)
				if writeStatus != http.StatusForbidden {
					assert.NotEqual(t, http.StatusUnauthorized, writeStatus, operationName)
					writes = append(writes, operationName)

					continue
				}
				assert.Equal(t, "token_not_admitted", writeCode, operationName)
			}
		}
	}
	slices.Sort(reads)
	assert.Equal(t, tokenReads, reads)
	slices.Sort(writes)
	assert.Equal(t, tokenWrites, writes)
}

// The router refuses a token at the token endpoints by itself, so a contract
// edit alone cannot let one token mint another.
func TestTheTokenEndpointsRefuseATokenWithoutTheContract(t *testing.T) {
	t.Parallel()

	tokens := &fakeTokens{}
	handler := newTokenHandler(t, tokens, newFakeSessions())
	identity, err := tokens.Verify(t.Context(), testWriteToken)
	require.NoError(t, err)

	for method, target := range map[string]string{
		http.MethodGet: "/v1/tokens", http.MethodPost: "/v1/tokens", http.MethodDelete: "/v1/tokens/1",
	} {
		request := httptest.NewRequestWithContext(
			context.WithValue(t.Context(), identityKey{}, identity), method, target, http.NoBody)
		response := httptest.NewRecorder()
		handler.mux.ServeHTTP(response, request)

		assert.Equal(t, http.StatusForbidden, response.Code, method)
	}
	assert.Empty(t, tokens.created)
	assert.Empty(t, tokens.revoked)
}

// Clearing a target is the one deletion no limit bounds, so it takes a person.
func TestAnAPITokenCannotClearATarget(t *testing.T) {
	t.Parallel()

	tasks := &fakeTasks{registered: []RegisteredTask{{Name: TaskSyncClear}}}
	handler := newTokenHandler(t, &fakeTokens{}, newFakeSessions())
	handler.tasks = tasks
	for _, target := range []string{
		"/v1/tasks/sync:clear/run/rider-a", "/v1/tasks/sync:clear/run", "/v1/tasks/sync%3Aclear/run/rider-a",
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, tokenRequest(t, http.MethodPost, target, testWriteToken))

		assert.Equal(t, http.StatusForbidden, response.Code, target)
		assert.Equal(t, "token_not_admitted", errorCode(t, response), target)
	}
	assert.Empty(t, tasks.started)
}

func TestAnAPITokenIsNoBrowserSession(t *testing.T) {
	t.Parallel()

	sessions := newFakeSessions()
	handler := newTokenHandler(t, &fakeTokens{}, sessions)
	for method, targets := range map[string][]string{
		http.MethodGet:  {"/", "/admin", "/worker/map.js", "/oauth/wahoo/start"},
		http.MethodPost: {"/auth/impersonate"},
	} {
		for _, target := range targets {
			request := tokenRequest(t, method, target, testWriteToken)
			request.Header.Set("Origin", testBrowserOrigin)
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, request)

			assert.Equal(t, http.StatusUnauthorized, response.Code, target)
		}
	}
	assert.Empty(t, sessions.impersonated)
}

// A caller that names a token is judged by it, so a revoked one cannot pass on
// a cookie sent beside it, and a read-only one does not borrow its rights.
func TestAPresentedTokenIsJudgedWithoutTheCookie(t *testing.T) {
	t.Parallel()

	handler := newTokenHandler(t, &fakeTokens{}, newFakeSessions())

	request := signedInRequest(http.MethodGet, "/v1/status")
	request.Header.Set("Authorization", "Bearer revoked")
	request.Header.Set("Accept", "text/html")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Equal(t, "Bearer", response.Header().Get("WWW-Authenticate"))
	assert.Nil(t, setCookie(t, response, sessionCookie), "the browser's own session is not this request's to end")

	request = signedInRequest(http.MethodPost, "/v1/tasks/sync:source/run")
	request.Header.Set("Authorization", "Bearer "+testReadToken)
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	assert.Equal(t, http.StatusForbidden, response.Code)
}

func TestAnotherAuthorizationSchemeLeavesTheCookieInCharge(t *testing.T) {
	t.Parallel()

	request := signedInRequest(http.MethodGet, "/v1/status")
	request.Header.Set("Authorization", "Basic abc")
	response := httptest.NewRecorder()
	newTokenHandler(t, &fakeTokens{}, newFakeSessions()).ServeHTTP(response, request)

	assert.Equal(t, http.StatusOK, response.Code)
}

func TestATokenThatCannotBeCheckedIsUnavailable(t *testing.T) {
	t.Parallel()

	response := httptest.NewRecorder()
	newTokenHandler(t, &fakeTokens{err: errors.New("database is locked")}, newFakeSessions()).
		ServeHTTP(response, tokenRequest(t, http.MethodGet, "/v1/status", testReadToken))

	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.NotContains(t, response.Body.String(), "locked")
}

// A deployment without the token service admits no bearer at all.
func TestWithoutATokenServiceNoBearerIsAdmitted(t *testing.T) {
	t.Parallel()

	response := httptest.NewRecorder()
	newSessionHandler(t, newFakeSessions()).
		ServeHTTP(response, tokenRequest(t, http.MethodGet, "/v1/status", testReadToken))

	assert.Equal(t, http.StatusUnauthorized, response.Code)
}

func TestTheLogNamesTheTokenThatActed(t *testing.T) {
	output := captureLog(t, slog.LevelInfo)
	handler := newTokenHandler(t, &fakeTokens{}, newFakeSessions())

	handler.ServeHTTP(httptest.NewRecorder(),
		tokenRequest(t, http.MethodPost, "/v1/tasks/sync:source/run?private=1", testWriteToken))

	var line map[string]any
	require.NoError(t, json.Unmarshal(output.Bytes(), &line), output.String())
	delete(line, "time")
	assert.Equal(t, map[string]any{
		"level": "INFO", "msg": "api token request", "token_id": 2.0,
		"method": "POST", "path": "/v1/tasks", "status": 202.0,
	}, line)

	output.Reset()
	handler.ServeHTTP(httptest.NewRecorder(), signedInRequest(http.MethodPost, "/v1/tasks/sync:source/run"))
	assert.NotContains(t, output.String(), "token_id", "a browser session is not a token")
}

func TestCreatingAnAPIToken(t *testing.T) {
	output := captureLog(t, slog.LevelInfo)
	tokens := &fakeTokens{}
	handler := newTokenHandler(t, tokens, newFakeSessions())

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedRequestWithBody(
		http.MethodPost, "/v1/tokens", `{"name":"Claude","writable":false,"expiresInDays":30}`))

	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	assert.JSONEq(t, `{"value":"domestique_secret-value","token":{"id":3,"name":"Claude","owner":"`+testDisplay+`",
		"writable":false,"createdAt":"2026-12-31T12:00:00Z","expiresAt":"2027-01-30T12:00:00Z"}}`, response.Body.String())
	assert.Equal(t, 30*24*time.Hour, tokens.lifetime)
	assert.Contains(t, output.String(), `"token_id":3`)
	assert.NotContains(t, output.String(), "secret-value")
}

func TestCreatingAnAPITokenWithoutAnExpiry(t *testing.T) {
	t.Parallel()
	tokens := &fakeTokens{}
	handler := newTokenHandler(t, tokens, newFakeSessions())

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedRequestWithBody(
		http.MethodPost, "/v1/tokens", `{"name":"Claude","writable":true,"expiresInDays":null}`))

	require.Equal(t, http.StatusCreated, response.Code, response.Body.String())
	assert.Equal(t, session.NoExpiry, tokens.lifetime)
	assert.NotContains(t, response.Body.String(), "expiresAt")
}

func TestCreatingAnAPITokenIsRefused(t *testing.T) {
	t.Parallel()

	valid := `{"name":"Claude","writable":false,"expiresInDays":30}`
	tests := map[string]struct {
		prepare func(*fakeSessions, *http.Request)
		body    string
		status  int
	}{
		"not an admin":   {body: valid, status: http.StatusForbidden, prepare: func(s *fakeSessions, _ *http.Request) { s.identity.Admin = false }},
		"foreign origin": {body: valid, status: http.StatusForbidden, prepare: func(_ *fakeSessions, r *http.Request) { r.Header.Set("Origin", "https://evil.example") }},
		"blank name":     {body: `{"name":"  ","writable":false,"expiresInDays":30}`, status: http.StatusBadRequest},
		"no expiry":      {body: `{"name":"Claude","writable":false}`, status: http.StatusBadRequest},
		"zero days":      {body: `{"name":"Claude","writable":false,"expiresInDays":0}`, status: http.StatusBadRequest},
		"too long-lived": {body: `{"name":"Claude","writable":false,"expiresInDays":91}`, status: http.StatusBadRequest},
		"no access":      {body: `{"name":"Claude","expiresInDays":30}`, status: http.StatusBadRequest},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			sessions, tokens := newFakeSessions(), &fakeTokens{}
			request := authenticatedRequestWithBody(http.MethodPost, "/v1/tokens", test.body)
			if test.prepare != nil {
				test.prepare(sessions, request)
			}
			response := httptest.NewRecorder()
			newTokenHandler(t, tokens, sessions).ServeHTTP(response, request)

			assert.Equal(t, test.status, response.Code, response.Body.String())
			assert.Empty(t, tokens.created)
		})
	}
}

func TestListingAndRevokingAPITokens(t *testing.T) {
	t.Parallel()

	tokens := &fakeTokens{}
	handler := newTokenHandler(t, tokens, newFakeSessions())

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, signedInRequest(http.MethodGet, "/v1/tokens"))
	require.Equal(t, http.StatusOK, response.Code)
	var list struct {
		Tokens []map[string]any `json:"tokens"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &list))
	require.Len(t, list.Tokens, 2)
	assert.Equal(t, "2027-01-15T08:00:00Z", list.Tokens[0]["lastUsedAt"])
	assert.NotContains(t, slices.Collect(maps.Keys(list.Tokens[1])), "lastUsedAt")

	for target, status := range map[string]int{
		"/v1/tokens/1": http.StatusNoContent, "/v1/tokens/9": http.StatusNotFound, "/v1/tokens/x": http.StatusBadRequest,
	} {
		response = httptest.NewRecorder()
		handler.ServeHTTP(response, signedInRequest(http.MethodDelete, target))
		assert.Equal(t, status, response.Code, target)
	}
	assert.ElementsMatch(t, []int64{1, 9}, tokens.revoked)
}

func TestTokenEndpointsReportAFailedStore(t *testing.T) {
	t.Parallel()

	handler := newTokenHandler(t, &fakeTokens{err: assert.AnError}, newFakeSessions())
	for _, request := range []*http.Request{
		signedInRequest(http.MethodGet, "/v1/tokens"),
		signedInRequest(http.MethodDelete, "/v1/tokens/1"),
		authenticatedRequestWithBody(http.MethodPost, "/v1/tokens", `{"name":"a","writable":true,"expiresInDays":1}`),
	} {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		assert.Equal(t, http.StatusServiceUnavailable, response.Code, request.Method)
	}
}
