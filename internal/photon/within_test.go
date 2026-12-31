package photon_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/photon"
)

// wedge is the part of a square, from 8/49 to 10/51, that lies north-west of
// its diagonal, so the rectangle around it holds more than it does.
func wedge() *photon.Within {
	return &photon.Within{
		West: 8, South: 49, East: 10, North: 51,
		Holds: func(latitude, longitude float64) bool { return latitude-49 > longitude-8 },
	}
}

func confined(
	t *testing.T, within func() *photon.Within, names photon.Names, handler http.HandlerFunc,
) *photon.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := photon.New(&photon.Options{
		BaseURL: server.URL, MinInterval: time.Nanosecond, Transport: server.Client().Transport,
		Within: within, Names: names,
	})
	require.NoError(t, err)

	return client
}

func TestSearchAnswersOnlyPlacesInTheArea(t *testing.T) {
	t.Parallel()
	var asked url.Values
	client := confined(t, wedge, nil, func(writer http.ResponseWriter, request *http.Request) {
		asked = request.URL.Query()
		features := make([]string, 0, 16)
		for range 8 {
			features = append(features, feature("9.9", "49.1", `"name":"Outside"`), feature("8.1", "50.9", `"name":"Inside"`))
		}
		write(t, writer, collection(features...))
	})

	places, err := client.Search(t.Context(), "place", nil)

	require.NoError(t, err)
	assert.Equal(t, "8,49,10,51", asked.Get("bbox"), "west, south, east, north")
	assert.Equal(t, "30", asked.Get("limit"), "more than are answered, since some are dropped")
	require.Len(t, places, photon.SearchLimit)
	for _, place := range places {
		assert.Equal(t, "Inside", place.Name)
	}
}

func TestReverseAsksNothingOutsideTheArea(t *testing.T) {
	t.Parallel()
	var calls atomic.Int64
	limited := false
	within := func() *photon.Within {
		if limited {
			return wedge()
		}

		return nil
	}
	names := &keptNames{held: map[string]string{}}
	client := confined(t, within, names, func(writer http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		write(t, writer, answer(`"name":"Turmberg"`))
	})
	known, err := client.Reverse(t.Context(), 49.1, 9.9)
	require.NoError(t, err)
	require.Equal(t, "Turmberg", known)

	limited = true
	known, err = client.Reverse(t.Context(), 49.1, 9.9)
	require.NoError(t, err)
	assert.Equal(t, "Turmberg", known, "a name already known stays")
	unknown, err := client.Reverse(t.Context(), 49.2, 9.8)
	require.NoError(t, err)
	assert.Empty(t, unknown)
	assert.Equal(t, int64(1), calls.Load())
	assert.Len(t, names.held, 1, "no answer is kept for a coordinate that was not asked about")

	limited = false
	named, err := client.Reverse(t.Context(), 49.2, 9.8)
	require.NoError(t, err)
	assert.Equal(t, "Turmberg", named, "it is asked about once the area covers it")
}

func TestAnAreaThatHoldsNothingIsNeverAskedAbout(t *testing.T) {
	t.Parallel()
	nowhere := func() *photon.Within {
		return &photon.Within{Holds: func(float64, float64) bool { return true }}
	}
	client := confined(t, nowhere, nil, func(http.ResponseWriter, *http.Request) {
		assert.Fail(t, "the geocoder was asked")
	})

	places, err := client.Search(t.Context(), "Turmberg", nil)
	require.NoError(t, err)
	assert.Empty(t, places)
	name, err := client.Reverse(t.Context(), 0, 0)
	require.NoError(t, err)
	assert.Empty(t, name)
}
