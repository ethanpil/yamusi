package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/ethanpil/yamusi/internal/store"
)

// loginCookieOf returns the login cookie that a response sets.
func loginCookieOf(t *testing.T, w *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, c := range w.Result().Cookies() {
		if strings.HasSuffix(c.Name, "yamusi_login") {
			return c
		}
	}
	t.Fatalf("no login cookie in %v", w.Header())
	return nil
}

// setPassword protects the API and returns the cookie of the browser that did it.
func (h *harness) setPassword() *http.Cookie {
	h.t.Helper()
	return loginCookieOf(h.t, h.want(204, h.do("PUT", "/api/v1/password", `{"new":"`+testPassword+`"}`)))
}

func (h *harness) login(options ...requestOption) *httptest.ResponseRecorder {
	h.t.Helper()
	return h.do("POST", "/api/v1/login", `{"password":"`+testPassword+`"}`, options...)
}

func (h *harness) session(options ...requestOption) Session {
	h.t.Helper()
	return decode[Session](h.t, h.want(200, h.do("GET", "/api/v1/session", "", options...)))
}

func TestOpenWithoutPassword(t *testing.T) {
	h := newHarness(t)
	h.want(200, h.do("GET", "/api/v1/settings", ""))
	if got, want := h.session(), (Session{Authenticated: true, Version: "1.2.3"}); got != want {
		t.Errorf("session = %+v, want %+v", got, want)
	}
	h.want(400, h.login())
}

func TestPasswordProtectsEverythingButThePublicPaths(t *testing.T) {
	h := newHarness(t)
	h.setPassword()
	for _, path := range []string{
		"/api/v1/settings", "/api/v1/state", "/api/v1/events", "/api/v1/tokens", "/api/v1/openapi.json",
		"/api/v1/nothing", "/api/v1/session/", "/api/v1/health/x", "/api/v2",
	} {
		h.want(401, h.do("GET", path, ""))
	}
	h.want(200, h.do("GET", HealthPath, ""))
	h.want(200, h.do("GET", "/", ""))
	h.want(200, h.do("GET", "/media/x", ""))
	if got := h.session(); !got.PasswordSet || got.Authenticated {
		t.Errorf("session = %+v", got)
	}
}

func TestLoginAndLogout(t *testing.T) {
	h := newHarness(t)
	h.setPassword()
	h.want(401, h.do("POST", "/api/v1/login", `{"password":"wrong"}`))

	cookie := loginCookieOf(t, h.want(204, h.login()))
	if !cookie.HttpOnly || cookie.Secure || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Errorf("cookie = %+v", cookie)
	}
	if !h.session(withCookie(cookie)).Authenticated {
		t.Error("the login isn't recognized")
	}
	h.want(200, h.do("GET", "/api/v1/settings", "", withCookie(cookie)))

	gone := loginCookieOf(t, h.want(204, h.do("POST", "/api/v1/logout", "", withCookie(cookie))))
	if gone.MaxAge >= 0 {
		t.Errorf("logout keeps the cookie: %+v", gone)
	}
	h.want(401, h.do("GET", "/api/v1/settings", "", withCookie(cookie)))
}

func TestSecureCookieUnderHTTPS(t *testing.T) {
	h := newHarness(t)
	h.setPassword()
	https := withHeader("X-Forwarded-Proto", "https")
	cookie := loginCookieOf(t, h.want(204, h.login(https)))
	if !cookie.Secure || cookie.Name != "__Host-yamusi_login" {
		t.Errorf("cookie = %+v", cookie)
	}
	h.want(200, h.do("GET", "/api/v1/settings", "", https, withCookie(cookie)))
}

func TestLoginLastsWhileUsed(t *testing.T) {
	h := newHarness(t)
	cookie := h.setPassword()

	if w := h.want(200, h.do("GET", "/api/v1/settings", "", withCookie(cookie))); len(w.Result().Cookies()) != 0 {
		t.Error("a fresh login was renewed")
	}
	h.clock.advance(loginTTL - time.Hour)
	renewed := loginCookieOf(t, h.want(200, h.do("GET", "/api/v1/settings", "", withCookie(cookie))))
	if renewed.Value != cookie.Value || renewed.MaxAge <= 0 {
		t.Errorf("renewed cookie = %+v", renewed)
	}
	h.clock.advance(loginTTL - time.Hour)
	h.want(200, h.do("GET", "/api/v1/settings", "", withCookie(cookie)))
	h.clock.advance(loginTTL + time.Second)
	h.want(401, h.do("GET", "/api/v1/settings", "", withCookie(cookie)))
}

func TestLoginRateLimit(t *testing.T) {
	h := newHarness(t)
	h.setPassword()
	for range guessBurst {
		h.want(401, h.do("POST", "/api/v1/login", `{"password":"wrong"}`))
	}
	w := h.want(429, h.login())
	if got := w.Header().Get("Retry-After"); got != "15" {
		t.Errorf("Retry-After = %q, want 15", got)
	}
	h.want(204, h.login(from("192.0.2.99:1234")))

	h.clock.advance(guessInterval)
	h.want(204, h.login())
	// The correct password clears the count.
	for range guessBurst {
		h.want(401, h.do("POST", "/api/v1/login", `{"password":"wrong"}`))
	}
}

func TestClientOf(t *testing.T) {
	for in, want := range map[string]string{
		"192.0.2.1:80":              "192.0.2.1",
		"[::ffff:192.0.2.1]:80":     "192.0.2.1",
		"[2001:db8:1:2:3::4]:80":    "2001:db8:1:2::/64",
		"[fe80::1%eth0]:80":         "fe80::/64",
		"something without a port!": "something without a port!",
	} {
		if got := clientOf(in); got != want {
			t.Errorf("clientOf(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChangePassword(t *testing.T) {
	h := newHarness(t)
	first := h.setPassword()
	other := loginCookieOf(t, h.want(204, h.login()))

	h.want(403, h.do("PUT", "/api/v1/password", `{"new":"another one"}`, withCookie(first)))
	h.want(403, h.do("PUT", "/api/v1/password", `{"current":"wrong","new":"another one"}`, withCookie(first)))
	h.want(401, h.do("PUT", "/api/v1/password", `{"current":"`+testPassword+`","new":"another one"}`))

	w := h.want(204, h.do("PUT", "/api/v1/password", `{"current":"`+testPassword+`","new":"another one"}`, withCookie(first)))
	h.want(200, h.do("GET", "/api/v1/settings", "", withCookie(loginCookieOf(t, w))))
	h.want(401, h.do("GET", "/api/v1/settings", "", withCookie(other)))
	h.want(401, h.login())
	h.want(204, h.do("POST", "/api/v1/login", `{"password":"another one"}`))
}

func TestRemovePassword(t *testing.T) {
	h := newHarness(t)
	cookie := h.setPassword()
	h.want(403, h.do("POST", "/api/v1/password/remove", `{"current":"wrong"}`, withCookie(cookie)))
	h.want(204, h.do("POST", "/api/v1/password/remove", `{"current":"`+testPassword+`"}`, withCookie(cookie)))
	h.want(200, h.do("GET", "/api/v1/settings", ""))
}

func TestPasswordGuessesAreLimitedWhenChangingItToo(t *testing.T) {
	h := newHarness(t)
	cookie := h.setPassword()
	for range guessBurst {
		h.want(403, h.do("POST", "/api/v1/password/remove", `{"current":"wrong"}`, withCookie(cookie)))
	}
	h.want(429, h.do("POST", "/api/v1/password/remove", `{"current":"`+testPassword+`"}`, withCookie(cookie)))
}

func TestAPITokens(t *testing.T) {
	h := newHarness(t)
	cookie := h.setPassword()
	created := decode[NewToken](t, h.want(201, h.do("POST", "/api/v1/tokens", `{"name":"Dashboard"}`, withCookie(cookie))))
	if created.Secret == "" || created.Name != "Dashboard" {
		t.Fatalf("created = %+v", created)
	}

	bearer := withBearer(created.Secret)
	list := h.want(200, h.do("GET", "/api/v1/tokens", "", bearer)).Body.String()
	if !strings.Contains(list, created.ID) || strings.Contains(list, created.Secret) {
		t.Errorf("token list = %s", list)
	}
	h.want(401, h.do("GET", "/api/v1/settings", "", withBearer("yamusi_wrong")))

	// A leaked token must not be able to take over.
	h.want(403, h.do("POST", "/api/v1/tokens", `{"name":"More"}`, bearer))
	h.want(403, h.do("DELETE", "/api/v1/tokens/"+created.ID, "", bearer))
	h.want(403, h.do("PUT", "/api/v1/password", `{"current":"`+testPassword+`","new":"another one"}`, bearer))
	h.want(403, h.do("POST", "/api/v1/password/remove", `{"current":"`+testPassword+`"}`, bearer))

	h.want(204, h.do("DELETE", "/api/v1/tokens/"+created.ID, "", withCookie(cookie)))
	h.want(401, h.do("GET", "/api/v1/settings", "", bearer))
	h.want(404, h.do("DELETE", "/api/v1/tokens/"+created.ID, "", withCookie(cookie)))
}

func TestCrossSiteRequestsAreRefused(t *testing.T) {
	h := newHarness(t)
	body := `{"scanEvery":"weekly","onlineArt":true,"radioSearch":false}`
	h.want(403, h.do("PUT", "/api/v1/settings", body, withHeader("Sec-Fetch-Site", "cross-site")))
	h.want(403, h.do("PUT", "/api/v1/settings", body, withHeader("Origin", "https://evil.example")))
	h.want(200, h.do("PUT", "/api/v1/settings", body, withHeader("Sec-Fetch-Site", "same-origin")))
}

func TestSeedPassword(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	saved := func() passwordSetting {
		t.Helper()
		value, err := password.Get(ctx, h.store)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}

	if err := SeedPassword(ctx, h.store, ""); err != nil || saved().Decided {
		t.Fatalf("an empty seed must do nothing: %v", err)
	}
	if err := SeedPassword(ctx, h.store, "short"); err == nil {
		t.Error("a short password was accepted")
	}
	if err := SeedPassword(ctx, h.store, testPassword); err != nil {
		t.Fatal(err)
	}
	if err := bcrypt.CompareHashAndPassword([]byte(saved().Hash), []byte(testPassword)); err != nil {
		t.Errorf("the seeded password doesn't work: %v", err)
	}
	cookie := loginCookieOf(t, h.want(204, h.login()))
	h.want(204, h.do("POST", "/api/v1/password/remove", `{"current":"`+testPassword+`"}`, withCookie(cookie)))
	if err := SeedPassword(ctx, h.store, testPassword); err != nil {
		t.Fatal(err)
	}
	if saved().Hash != "" {
		t.Error("a restart brought back the removed password")
	}
}

func TestPasswordLengthInBytes(t *testing.T) {
	if _, err := hashPassword(strings.Repeat("é", 37), bcrypt.MinCost); err == nil || !strings.Contains(err.Error(), store.ErrInvalid.Error()) {
		t.Errorf("a password over 72 bytes must be refused, got %v", err)
	}
}
