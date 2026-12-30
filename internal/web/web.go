// Package web serves the built web app that is embedded in the binary.
package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"

	dist "github.com/ethanpil/yamusi/web"
)

const (
	indexFile = "index.html"
	// assetDir holds files with a hash of their content in the name.
	assetDir = "assets/"

	cacheForever = "public, max-age=31536000, immutable"
	// cacheCheck lets browsers keep a file but makes them ask each time whether it changed.
	cacheCheck = "no-cache"
)

// contentSecurityPolicy allows only this server. blob: is for album art previews and for
// recordings that haven't been uploaded yet.
const contentSecurityPolicy = "default-src 'none'; " +
	"script-src 'self'; " +
	"style-src 'self'; " +
	"font-src 'self'; " +
	"img-src 'self' data: blob:; " +
	"media-src 'self' blob:; " +
	"connect-src 'self'; " +
	"manifest-src 'self'; " +
	"form-action 'self'; " +
	"base-uri 'none'; " +
	"frame-ancestors 'none'"

const notBuilt = `<!doctype html>
<html lang="en">
<head><meta charset="utf-8"><title>Yamusi web app missing</title></head>
<body>
<h1>The web app isn't built</h1>
<p>The yamusi server is running, but this binary was compiled without its web app. Build the app,
then compile yamusi again:</p>
<pre>cd web
npm ci
npm run build
cd ..
go build ./cmd/yamusi</pre>
<p>To work on the web app, run <code>npm run dev</code> in <code>web</code> and open the address it
prints.</p>
</body>
</html>
`

// contentTypes covers every kind of file in the web app. The standard library's table depends on
// files that a minimal container doesn't have.
var contentTypes = map[string]string{
	".css":         "text/css; charset=utf-8",
	".html":        "text/html; charset=utf-8",
	".ico":         "image/x-icon",
	".jpg":         "image/jpeg",
	".js":          "text/javascript; charset=utf-8",
	".json":        "application/json",
	".map":         "application/json",
	".png":         "image/png",
	".svg":         "image/svg+xml",
	".txt":         "text/plain; charset=utf-8",
	".wasm":        "application/wasm",
	".webmanifest": "application/manifest+json",
	".webp":        "image/webp",
	".woff2":       "font/woff2",
}

// file is one file of the app, ready to send.
type file struct {
	data        []byte
	contentType string
	cache       string
	etag        string
}

// handler serves the app's files from memory.
type handler struct {
	files map[string]file
}

// New returns a handler for the embedded web app. Mount it at "/", below the API and media routes.
func New() (http.Handler, error) {
	return newHandler(dist.Dist())
}

func newHandler(source fs.FS) (*handler, error) {
	files := make(map[string]file)
	err := fs.WalkDir(source, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			return nil
		}
		loaded, err := load(source, name)
		if err != nil {
			return err
		}
		files[name] = loaded
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load the web app: %w", err)
	}
	return &handler{files: files}, nil
}

func load(source fs.FS, name string) (file, error) {
	contentType, ok := contentTypes[path.Ext(name)]
	if !ok {
		// Failing at startup, and so in tests, beats serving a file that browsers refuse.
		return file{}, errors.New("no content type for " + name)
	}
	data, err := fs.ReadFile(source, name)
	if err != nil {
		return file{}, err
	}
	cache := cacheCheck
	if strings.HasPrefix(name, assetDir) {
		cache = cacheForever
	}
	sum := sha256.Sum256(data)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	return file{data: data, contentType: contentType, cache: cache, etag: etag}, nil
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	setSecurityHeaders(w.Header())

	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	found, ok := h.files[name]
	if !ok {
		if !isAppRoute(name) {
			http.NotFound(w, r)
			return
		}
		if found, ok = h.files[indexFile]; !ok {
			serveNotBuilt(w)
			return
		}
	}
	w.Header().Set("Content-Type", found.contentType)
	w.Header().Set("Cache-Control", found.cache)
	w.Header().Set("ETag", found.etag)
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(found.data))
}

// isAppRoute says whether an unknown path may be a page of the app, which the app itself resolves.
// A missing script or image must be a 404, because browsers would try to run or draw the index
// page. The same goes for unknown API paths, which clients would try to parse.
func isAppRoute(name string) bool {
	for _, prefix := range []string{"api/", "media/", assetDir} {
		if strings.HasPrefix(name+"/", prefix) {
			return false
		}
	}
	_, isFile := contentTypes[path.Ext(name)]
	return !isFile
}

func setSecurityHeaders(header http.Header) {
	header.Set("Content-Security-Policy", contentSecurityPolicy)
	header.Set("X-Content-Type-Options", "nosniff")
	header.Set("Referrer-Policy", "no-referrer")
}

func serveNotBuilt(w http.ResponseWriter) {
	w.Header().Set("Content-Type", contentTypes[".html"])
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusServiceUnavailable)
	// A failed write means that the browser left.
	_, _ = w.Write([]byte(notBuilt))
}
