package wahoodevice

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A log carries only the reason, so each way a request can fail needs its own.
func TestClientNamesAStableReasonForAFailure(t *testing.T) {
	for name, test := range map[string]struct {
		handler http.HandlerFunc
		want    string
		closed  bool
	}{
		"refused status": {
			handler: func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusServiceUnavailable) },
			want:    "http_503",
		},
		"no answer": {handler: http.NotFound, closed: true, want: "unreachable"},
		"answer cut short": {
			handler: func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Content-Length", "100")
				writer.WriteHeader(http.StatusOK)
			},
			want: "unreachable",
		},
	} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewTLSServer(test.handler)
			defer server.Close()
			client, err := New(&Options{BaseURL: server.URL, Transport: server.Client().Transport})
			require.NoError(t, err, "New()")
			if test.closed {
				server.Close()
			}

			_, err = client.Routes(t.Context(), "token")
			require.Error(t, err)
			var named interface{ FailureReason() string }
			require.ErrorAs(t, err, &named, "the failure names no reason")
			assert.Equal(t, test.want, named.FailureReason())
		})
	}
}
