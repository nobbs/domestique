package webui

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewReportsAnUnbuiltBundle(t *testing.T) {
	// The tree as a fresh clone has it: the committed placeholder, and no
	// bundle directory for the bundler to have written yet.
	_, err := newFromFS(fstest.MapFS{"app/dist/.gitkeep": {}}, bundleRoot)
	require.ErrorIs(t, err, ErrBundleMissing)
}

func TestAssetsServeTheBundle(t *testing.T) {
	assets, err := newFromFS(fstest.MapFS{
		"app/dist/bundle/index.html":            {Data: []byte("<!doctype html><title>domestique</title>")},
		"app/dist/bundle/assets/app-abc123.js":  {Data: []byte("export default null;")},
		"app/dist/bundle/assets/app-abc123.css": {Data: []byte(":root{}")},
	}, bundleRoot)
	require.NoError(t, err)

	index := httptest.NewRecorder()
	assets.Index(index, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/routes/1/1", http.NoBody))
	assert.Contains(t, index.Body.String(), "<!doctype html>", "Index() did not serve the entry document")

	asset := httptest.NewRecorder()
	assets.Static(asset, httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/assets/app-abc123.js", http.NoBody))
	assert.Equal(t, http.StatusOK, asset.Code)
	assert.Contains(t, asset.Body.String(), "export default null;", "Static() did not serve the bundled asset")

	missing := httptest.NewRecorder()
	assets.Static(missing, httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/assets/absent.js", http.NoBody))
	assert.Equal(t, http.StatusNotFound, missing.Code)
}

func TestStaticChoosesTheEncoding(t *testing.T) {
	assets, err := newFromFS(fstest.MapFS{
		"app/dist/bundle/index.html":               {Data: []byte("<!doctype html>")},
		"app/dist/bundle/assets/app-abc123.js":     {Data: []byte("plain script")},
		"app/dist/bundle/assets/app-abc123.js.br":  {Data: []byte("brotli")},
		"app/dist/bundle/assets/font-abc123.woff2": {Data: []byte("font")},
	}, bundleRoot)
	require.NoError(t, err)

	const script, font = "/assets/app-abc123.js", "/assets/font-abc123.woff2"
	tests := []struct {
		name, path, accept, byteRange string
		body, encoding, vary          string
		status                        int
	}{
		{"browser", script, "gzip, deflate, br, zstd", "", "brotli", "br", "Accept-Encoding", http.StatusOK},
		{"weighted", script, "gzip;q=0.5, BR; q=0.9", "", "brotli", "br", "Accept-Encoding", http.StatusOK},
		{"refused", script, "gzip, br;q=0", "", "plain script", "", "Accept-Encoding", http.StatusOK},
		{"unsupported", script, "gzip", "", "plain script", "", "Accept-Encoding", http.StatusOK},
		{"unstated", script, "", "", "plain script", "", "Accept-Encoding", http.StatusOK},
		{"range", script, "br", "bytes=0-4", "plain", "", "Accept-Encoding", http.StatusPartialContent},
		{"no compressed copy", font, "br", "", "font", "", "", http.StatusOK},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequestWithContext(t.Context(), http.MethodGet, test.path, http.NoBody)
			request.Header.Set("Accept-Encoding", test.accept)
			if test.byteRange != "" {
				request.Header.Set("Range", test.byteRange)
			}
			response := httptest.NewRecorder()
			assets.Static(response, request)

			assert.Equal(t, test.status, response.Code)
			assert.Equal(t, test.body, response.Body.String())
			assert.Equal(t, test.encoding, response.Header().Get("Content-Encoding"))
			assert.Equal(t, test.vary, response.Header().Get("Vary"))
			assert.Equal(t, strconv.Itoa(len(test.body)), response.Header().Get("Content-Length"))
			if test.path == script {
				assert.Equal(t, "text/javascript; charset=utf-8", response.Header().Get("Content-Type"))
			}
		})
	}
}

func TestStaticKeepsTheCallersVary(t *testing.T) {
	assets, err := newFromFS(fstest.MapFS{
		"app/dist/bundle/index.html":              {Data: []byte("<!doctype html>")},
		"app/dist/bundle/worker/map-abc123.js":    {Data: []byte("plain script")},
		"app/dist/bundle/worker/map-abc123.js.br": {Data: []byte("brotli")},
	}, bundleRoot)
	require.NoError(t, err)

	response := httptest.NewRecorder()
	response.Header().Set("Vary", "Cookie, Authorization")
	assets.Static(response, httptest.NewRequestWithContext(
		t.Context(), http.MethodGet, "/worker/map-abc123.js", http.NoBody))

	assert.Equal(t, []string{"Cookie, Authorization", "Accept-Encoding"}, response.Header().Values("Vary"))
}
