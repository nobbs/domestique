package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testContract is the one parsed and compiled contract every test handler
// shares: building it once per New() dominated the package.
//
//nolint:gochecknoglobals // one per binary is the point; New() reads it only
var testContract = func() *servedContract {
	contract, err := newServedContract()
	if err != nil {
		panic(err)
	}
	// Compiling a schema writes to the document it came from. Doing all of them
	// here leaves the parallel tests nothing to compile, only to read.
	if err := new(Handler).useContractValidation(contract); err != nil {
		panic(err)
	}

	return contract
}()

// A handler built without a shared contract compiles its own and still holds
// requests to the contract, which is how the composition root builds one.
func TestNewWithoutASharedContractStillValidates(t *testing.T) {
	t.Parallel()

	handler, err := New(
		&Options{
			Alerts:           &fakeAlerts{},
			Tasks:            &fakeTasks{},
			Settings:         settingsWith(testBasemaps()),
			Sessions:         newFakeSessions(),
			BrowserOriginURL: testBrowserOriginURL,
		},
		&fakeOAuth{}, &fakeState{}, &fakeSync{accepted: true}, &fakeAssets{}, &fakeWeather{}, &fakeWeatherGrid{},
	)
	require.NoError(t, err, "New()")

	response := httptest.NewRecorder()
	handler.ServeHTTP(response, authenticatedRequest(http.MethodGet, "/v1/providers/veloplanner/sourceRoutes/abc/routes/1"))
	assert.Equal(t, http.StatusBadRequest, response.Code, "a malformed identifier is refused by the contract")
}
