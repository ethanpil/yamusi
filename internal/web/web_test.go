package web

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const index = "<!doctype html><title>app</title>"

func built(t *testing.T) http.Handler {
	t.Helper()
	return newTestHandler(t, fstest.MapFS{
		".gitkeep":              {},
		"index.html":            {Data: []byte(index)},
		"theme.js":              {Data: []byte("theme")},
		"manifest.webmanifest":  {Data: []byte("{}")},
		"icon.svg":              {Data: []byte("<svg/>")},
		"assets/index-a1b2.js":  {Data: []byte("app")},
		"assets/index-a1b2.css": {Data: []byte("css")},
		"assets/font-c3.woff2":  {Data: []byte("font")},
	})
}

func newTestHandler(t *testing.T, files fstest.MapFS) http.Handler {
	t.Helper()
	h, err := newHandler(files)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func do(h http.Handler, method, target string, header map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, nil)
	for key, value := range header {
		request.Header.Set(key, value)
	}
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	return response
}

func TestServesFiles(t *testing.T) {
	h := built(t)
	tests := []struct{ path, body, contentType, cache string }{
		{"/", index, "text/html; charset=utf-8", cacheCheck},
		{"/index.html", index, "text/html; charset=utf-8", cacheCheck},
		{"/theme.js", "theme", "text/javascript; charset=utf-8", cacheCheck},
		{"/manifest.webmanifest", "{}", "application/manifest+json", cacheCheck},
		{"/icon.svg", "<svg/>", "image/svg+xml", cacheCheck},
		{"/assets/index-a1b2.js", "app", "text/javascript; charset=utf-8", cacheForever},
		{"/assets/index-a1b2.css", "css", "text/css; charset=utf-8", cacheForever},
		{"/assets/font-c3.woff2", "font", "font/woff2", cacheForever},
		// Pages of the app.
		{"/settings", index, "text/html; charset=utf-8", cacheCheck},
		{"/albums/42/", index, "text/html; charset=utf-8", cacheCheck},
		{"/artists/st.vincent", index, "text/html; charset=utf-8", cacheCheck},
		{"/apiary", index, "text/html; charset=utf-8", cacheCheck},
	}
	for _, test := range tests {
		t.Run(test.path, func(t *testing.T) {
			got := do(h, http.MethodGet, test.path, nil)
			if got.Code != http.StatusOK || got.Body.String() != test.body {
				t.Fatalf("got %d %q, want 200 %q", got.Code, got.Body, test.body)
			}
			if value := got.Header().Get("Content-Type"); value != test.contentType {
				t.Errorf("Content-Type = %q, want %q", value, test.contentType)
			}
			if value := got.Header().Get("Cache-Control"); value != test.cache {
				t.Errorf("Cache-Control = %q, want %q", value, test.cache)
			}
		})
	}
}

func TestMissingFilesAreNotTheIndex(t *testing.T) {
	h := built(t)
	for _, target := range []string{
		"/assets/index-old.js", "/assets/", "/assets", "/missing.png", "/.gitkeep.json",
		"/api/v1/nothing", "/api", "/media/x",
	} {
		got := do(h, http.MethodGet, target, nil)
		if got.Code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", target, got.Code)
		}
		if cache := got.Header().Get("Cache-Control"); cache == cacheForever {
			t.Errorf("%s: a 404 must not be cached forever", target)
		}
	}
}

func TestBrowsersKeepUnchangedFiles(t *testing.T) {
	h := built(t)
	etag := do(h, http.MethodGet, "/", nil).Header().Get("ETag")
	if etag == "" {
		t.Fatal("no ETag")
	}
	got := do(h, http.MethodGet, "/settings", map[string]string{"If-None-Match": etag})
	if got.Code != http.StatusNotModified || got.Body.Len() != 0 {
		t.Errorf("same version: got %d with %d bytes, want an empty 304", got.Code, got.Body.Len())
	}

	newer := newTestHandler(t, fstest.MapFS{"index.html": {Data: []byte("newer")}})
	got = do(newer, http.MethodGet, "/", map[string]string{"If-None-Match": etag})
	if got.Code != http.StatusOK || got.Body.String() != "newer" {
		t.Errorf("new version: got %d %q, want 200 and the new page", got.Code, got.Body)
	}
}

func TestSecurityHeaders(t *testing.T) {
	for name, h := range map[string]http.Handler{
		"built":     built(t),
		"not built": newTestHandler(t, fstest.MapFS{}),
	} {
		header := do(h, http.MethodGet, "/", nil).Header()
		policy := header.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self'", "frame-ancestors 'none'"} {
			if !strings.Contains(policy, want) {
				t.Errorf("%s: policy %q lacks %q", name, policy, want)
			}
		}
		if strings.Contains(policy, "unsafe") {
			t.Errorf("%s: policy allows unsafe code: %q", name, policy)
		}
		if got := header.Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s: X-Content-Type-Options = %q", name, got)
		}
	}
}

func TestMethods(t *testing.T) {
	h := built(t)
	if got := do(h, http.MethodHead, "/", nil); got.Code != http.StatusOK || got.Body.Len() != 0 {
		t.Errorf("HEAD: got %d with %d bytes, want an empty 200", got.Code, got.Body.Len())
	}
	got := do(h, http.MethodPost, "/", nil)
	if got.Code != http.StatusMethodNotAllowed || got.Header().Get("Allow") != "GET, HEAD" {
		t.Errorf("POST: got %d, Allow %q", got.Code, got.Header().Get("Allow"))
	}
}

func TestExplainsMissingBuild(t *testing.T) {
	h := newTestHandler(t, fstest.MapFS{".gitkeep": {}})
	got := do(h, http.MethodGet, "/", nil)
	if got.Code != http.StatusServiceUnavailable || !strings.Contains(got.Body.String(), "npm run build") {
		t.Errorf("got %d %q, want 503 and how to build", got.Code, got.Body)
	}
	if cache := got.Header().Get("Cache-Control"); cache != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", cache)
	}
}

func TestRejectsUnknownFileTypes(t *testing.T) {
	_, err := newHandler(fstest.MapFS{"clip.xyz": {}})
	if err == nil || !strings.Contains(err.Error(), "clip.xyz") {
		t.Errorf("got %v, want an error that names the file", err)
	}
}

// TestEmbeddedApp passes with and without a web build, so it checks only that the files load.
func TestEmbeddedApp(t *testing.T) {
	h, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if got := do(h, http.MethodGet, "/", nil).Code; got != http.StatusOK && got != http.StatusServiceUnavailable {
		t.Errorf("got %d", got)
	}
}
