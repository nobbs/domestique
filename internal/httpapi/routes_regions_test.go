package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	openapi "github.com/nobbs/domestique/internal/httpapi/contract"
)

const bordersPath = "/v1/regions/borders?region=europe/germany/hessen&region=europe/atlantis"

func regionsHandler(t *testing.T, sessions Sessions, borders RegionBorders) *Handler {
	t.Helper()
	handler, err := New(
		&Options{
			contract: testContract, Alerts: &fakeAlerts{}, Tasks: &fakeTasks{}, Settings: settingsWith(testBasemaps()),
			Sessions: sessions, BrowserOriginURL: testBrowserOriginURL, RegionBorders: borders,
		},
		&fakeOAuth{}, &fakeState{}, &fakeSync{accepted: true}, &fakeAssets{}, &fakeWeather{}, &fakeWeatherGrid{},
	)
	require.NoError(t, err, "New()")

	return handler
}

// squareBorders holds one region, a square.
func squareBorders(regions []string) ([]RegionBorder, error) {
	return []RegionBorder{
		{Region: regions[0], Polygons: [][][][]float64{{{{8, 50}, {9, 50}, {9, 51}, {8, 50}}}}},
	}, nil
}

func TestGetRegionBordersAnswersTheOutlinesHeld(t *testing.T) {
	t.Parallel()

	response := httptest.NewRecorder()
	regionsHandler(t, newFakeSessions(), squareBorders).
		ServeHTTP(response, authenticatedRequest(http.MethodGet, bordersPath))

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	var body openapi.RegionBorders
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.Len(t, body.Borders, 1)
	assert.Equal(t, "europe/germany/hessen", body.Borders[0].Region)
	assert.Equal(t, [][][][]float64{{{{8, 50}, {9, 50}, {9, 51}, {8, 50}}}}, body.Borders[0].Polygons)
}

func TestGetRegionBordersRefusesWhatItCannotAnswer(t *testing.T) {
	t.Parallel()
	handler := regionsHandler(t, newFakeSessions(), squareBorders)
	for name, path := range map[string]string{
		"none":     "/v1/regions/borders",
		"too many": "/v1/regions/borders?" + strings.Repeat("region=a&", 101),
		"too long": "/v1/regions/borders?region=" + strings.Repeat("a", 201),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, authenticatedRequest(http.MethodGet, path))
			assert.Equal(t, http.StatusBadRequest, response.Code, response.Body.String())
		})
	}
}

func TestGetRegionBordersAnswersUnreadableBordersAsUnavailable(t *testing.T) {
	t.Parallel()

	response := httptest.NewRecorder()
	regionsHandler(t, newFakeSessions(), func([]string) ([]RegionBorder, error) { return nil, assert.AnError }).
		ServeHTTP(response, authenticatedRequest(http.MethodGet, bordersPath))

	assert.Equal(t, http.StatusServiceUnavailable, response.Code)
}

func TestGetRegionBordersIsAdminOnly(t *testing.T) {
	t.Parallel()

	response := httptest.NewRecorder()
	regionsHandler(t, nonAdminSessions("rider-a"), squareBorders).
		ServeHTTP(response, authenticatedRequest(http.MethodGet, bordersPath))

	assert.Equal(t, http.StatusForbidden, response.Code)
}
