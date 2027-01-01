// Package webui embeds the built browser UI and serves it from the binary. The
// bundle is compiled in so the runtime keeps a read-only root filesystem and the
// UI and API ship as one artefact.
package webui

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// bundleRoot is where the bundler writes its output, one level below the
// embedded directory: see `build.outDir` in the app's vite config for why the
// two are not the same.
const bundleRoot = "app/dist/bundle"

// compressedSuffix names the Brotli copy `scripts/compress-bundle.mjs` writes
// beside a build artefact.
const compressedSuffix = ".br"

// ErrBundleMissing reports a binary built without its browser UI. The build
// fails loudly rather than serving a placeholder, so a released image can never
// be missing the UI silently.
var ErrBundleMissing = errors.New("browser UI bundle is missing: run `mise run ui-build` before building the binary")

// The all: prefix keeps the embed valid when the working tree holds only the
// committed .gitkeep, so the package compiles before the UI has been built.
// Nothing empties this directory — the bundler writes into `bundle` inside it.
//
//go:embed all:app/dist
var bundle embed.FS

// Assets serves the embedded browser UI build.
type Assets struct {
	rooted     fs.FS
	files      http.Handler
	indexBytes []byte
}

// New opens the embedded bundle. It fails when the UI has not been built.
func New() (*Assets, error) {
	return newFromFS(bundle, bundleRoot)
}

func newFromFS(files fs.FS, root string) (*Assets, error) {
	rooted, err := fs.Sub(files, root)
	if err != nil {
		return nil, fmt.Errorf("opening embedded browser UI: %w", err)
	}
	indexBytes, err := fs.ReadFile(rooted, "index.html")
	if err != nil {
		return nil, ErrBundleMissing
	}

	return &Assets{rooted: rooted, files: http.FileServerFS(rooted), indexBytes: indexBytes}, nil
}

// Index writes the application entry document. Every UI route serves the same
// document so the client router can resolve deep links.
func (a *Assets) Index(writer http.ResponseWriter, _ *http.Request) {
	writer.Header().Set("Content-Type", "text/html; charset=utf-8")
	if _, err := writer.Write(a.indexBytes); err != nil {
		return
	}
}

// Static serves one hashed build artefact from the embedded bundle: its Brotli
// copy when it has one and the client accepts it, the artefact itself otherwise.
func (a *Assets) Static(writer http.ResponseWriter, request *http.Request) {
	name := strings.TrimPrefix(request.URL.Path, "/")
	compressed, err := fs.Stat(a.rooted, name+compressedSuffix)
	contentType := mime.TypeByExtension(path.Ext(name))
	if err != nil || contentType == "" {
		a.files.ServeHTTP(writer, request)

		return
	}

	header := writer.Header()
	header.Add("Vary", "Accept-Encoding")
	// A range counts bytes of the encoding it is answered in, so a partial
	// answer always comes from the artefact itself.
	if request.Header.Get("Range") != "" || !acceptsBrotli(request) {
		a.files.ServeHTTP(writer, request)

		return
	}

	header.Set("Content-Type", contentType)
	header.Set("Content-Encoding", "br")
	// net/http leaves the length out of an encoded answer.
	header.Set("Content-Length", strconv.FormatInt(compressed.Size(), 10))
	http.ServeFileFS(writer, request, a.rooted, name+compressedSuffix) //nolint:gosec // The bundle is embedded, and fs.FS refuses a path that leaves it.
}

// acceptsBrotli reports whether the request names Brotli as an encoding it
// takes. A wildcard does not count: every browser that decodes it says so.
func acceptsBrotli(request *http.Request) bool {
	for _, header := range request.Header.Values("Accept-Encoding") {
		for offer := range strings.SplitSeq(header, ",") {
			coding, parameter, _ := strings.Cut(offer, ";")
			if !strings.EqualFold(strings.TrimSpace(coding), "br") {
				continue
			}
			weight, weighted := strings.CutPrefix(strings.ToLower(strings.TrimSpace(parameter)), "q=")
			if !weighted {
				return true
			}
			quality, err := strconv.ParseFloat(weight, 64)

			return err == nil && quality > 0
		}
	}

	return false
}
