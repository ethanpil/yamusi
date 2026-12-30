package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/ethanpil/yamusi/internal/store"
)

const (
	// loginTTL is how long an unused login lasts. Using it extends it.
	loginTTL = 90 * 24 * time.Hour
	// renewAfter keeps logins from being written to disk on every request.
	renewAfter = 24 * time.Hour

	// passwordCost makes a guess take a fraction of a second, even on a Raspberry Pi.
	passwordCost      = 11
	minPasswordLength = 8
	// maxPasswordBytes is the most bcrypt looks at.
	maxPasswordBytes = 72
)

// Cookies are shared by all ports of a host, and browsers don't let an HTTP page replace a cookie
// that was set over HTTPS. Two names keep both of yamusi's addresses usable. The __Host- prefix
// makes browsers insist on HTTPS and on this exact host.
const (
	plainCookie  = "yamusi_login"
	secureCookie = "__Host-yamusi_login"
)

// passwordSetting is the saved admin password.
type passwordSetting struct {
	// Hash is empty when there is no password.
	Hash string `json:"hash"`
	// Decided is true once a password was set or removed. From then on, the one from the
	// environment is ignored.
	Decided bool `json:"decided"`
}

var password = store.Setting[passwordSetting]{Key: "auth.password"}

// SeedPassword sets the admin password from the configuration on first start. Afterward, what
// people chose in yamusi wins, so a restart can't bring back an old password.
func SeedPassword(ctx context.Context, s *store.Store, seed string) error {
	if seed == "" {
		return nil
	}
	current, err := password.Get(ctx, s)
	if err != nil || current.Decided {
		return err
	}
	hash, err := hashPassword(seed, passwordCost)
	if err != nil {
		return fmt.Errorf("set the admin password: %w", err)
	}
	return password.Set(ctx, s, passwordSetting{Hash: hash, Decided: true})
}

// ResetPassword is for people who forgot the admin password. It sets the one from the configuration, or removes the
// password if there is none, and signs every browser out. A running server notices this at the next request.
func ResetPassword(ctx context.Context, s *store.Store, seed string) error {
	hash := ""
	if seed != "" {
		var err error
		if hash, err = hashPassword(seed, passwordCost); err != nil {
			return fmt.Errorf("reset the admin password: %w", err)
		}
	}
	return password.UpdateAndSignOut(ctx, s, func(value *passwordSetting) error {
		*value = passwordSetting{Hash: hash, Decided: true}
		return nil
	})
}

func hashPassword(plain string, cost int) (string, error) {
	if len([]rune(plain)) < minPasswordLength {
		return "", fmt.Errorf("%w: password must be at least %d characters", store.ErrInvalid, minPasswordLength)
	}
	if len(plain) > maxPasswordBytes {
		// The limit is in bytes, and an accented letter takes several, so a number would mislead.
		return "", fmt.Errorf("%w: choose a shorter password", store.ErrInvalid)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(plain), cost)
	if err != nil {
		return "", fmt.Errorf("hash the password: %w", err)
	}
	return string(hash), nil
}

// access is how a request was let in.
type access int

const (
	accessNone access = iota
	// accessOpen means that no password is set, so everyone on the network may do everything.
	accessOpen
	accessLogin
	accessToken
)

// credentials are what a request presents.
type credentials struct {
	bearer string
	login  string
}

// caller describes who sent a request.
type caller struct {
	credentials
	access access
	// client is the address to limit password guesses by.
	client string
	// secure is true if the browser used HTTPS.
	secure bool
	// hostKnown is false if another website may have sent the request. See the function.
	hostKnown bool
}

type callerKey struct{}

// callerOf returns the caller that protect put in the context.
func callerOf(ctx context.Context) caller {
	c, _ := ctx.Value(callerKey{}).(caller)
	return c
}

// auth decides who may use the API.
type auth struct {
	store   *store.Store
	now     func() time.Time
	cost    int
	guesses *limiter
	hosts   []string
	proxies []netip.Prefix
	// refused is the host name that was refused last. The web app asks again every few seconds, which
	// must not fill the log.
	refused atomic.Value
}

func newAuth(o Options) *auth {
	return &auth{
		store: o.Store, now: o.now, cost: o.hashCost, guesses: newLimiter(o.now),
		hosts: o.AllowedHosts, proxies: o.TrustedProxies,
	}
}

// publicPaths work without a login.
var publicPaths = map[string]bool{
	BasePath + "/health":  true,
	BasePath + "/session": true,
	BasePath + "/login":   true,
}

// protect lets requests through that carry a valid login or API token, and everything if no
// password is set and the request can't come from another website.
func (a *auth) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		c := caller{
			client: clientOf(r, a.proxies), secure: isSecure(r), hostKnown: hostKnown(r.Host, a.hosts),
		}
		c.credentials = readCredentials(r, c.secure)

		var login store.Login
		var err error
		c.access, login, err = a.check(r.Context(), c.credentials)
		if err != nil {
			if r.Context().Err() == nil { // Otherwise, the client left, which is no problem.
				logFrom(r.Context()).Error("can't check the login", "error", err)
			}
			writeProblem(w, http.StatusInternalServerError, internalProblem)
			return
		}
		// The health check reveals nothing, and monitors may use any name.
		if c.access == accessOpen && !c.hostKnown && r.URL.Path != HealthPath {
			if a.refused.Swap(r.Host) != r.Host {
				logFrom(r.Context()).Warn("refused a host name that isn't in YAMUSI_ALLOWED_HOSTS", "host", r.Host)
			}
			writeProblem(w, http.StatusForbidden, unknownHostProblem)
			return
		}
		if c.access == accessNone && !publicPaths[r.URL.Path] {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeProblem(w, http.StatusUnauthorized, "Sign in to yamusi first.")
			return
		}
		if c.access == accessLogin {
			a.renew(w, r, c, login)
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), callerKey{}, c)))
	})
}

// check finds out what the credentials give access to.
func (a *auth) check(ctx context.Context, cred credentials) (access, store.Login, error) {
	saved, err := password.Get(ctx, a.store)
	if err != nil {
		return accessNone, store.Login{}, err
	}
	granted := accessNone
	var login store.Login
	switch {
	case saved.Hash == "":
		return accessOpen, store.Login{}, nil
	case cred.bearer != "":
		granted = accessToken
		_, err = a.store.CheckAPIToken(ctx, cred.bearer)
	case cred.login != "":
		granted = accessLogin
		login, err = a.store.CheckLogin(ctx, cred.login)
	}
	if errors.Is(err, store.ErrNotFound) {
		return accessNone, store.Login{}, nil
	}
	if err != nil {
		return accessNone, store.Login{}, err
	}
	return granted, login, nil
}

// stillValid reports whether a long-lived request may go on, for example after the password was
// changed. A database error doesn't end it, because the next check comes soon.
func (a *auth) stillValid(ctx context.Context) bool {
	c := callerOf(ctx)
	granted, _, err := a.check(ctx, c.credentials)
	if err != nil {
		return true
	}
	return granted != accessNone && (granted != accessOpen || c.hostKnown)
}

// renew extends a login that is being used. A failure only means that it isn't extended yet.
func (a *auth) renew(w http.ResponseWriter, r *http.Request, c caller, login store.Login) {
	if login.ExpiresAt.Sub(a.now()) > loginTTL-renewAfter {
		return
	}
	if err := a.store.RenewLogin(r.Context(), c.login, loginTTL); err != nil {
		logFrom(r.Context()).Warn("can't extend the login", "error", err)
		return
	}
	http.SetCookie(w, loginCookie(c.login, c.secure))
}

// guess compares a password with a hash, and slows down whoever keeps getting it wrong. The
// returned error is ready to send, except that the caller must handle ok being false.
func (a *auth) guess(ctx context.Context, hash, plain string) (ok bool, err error) {
	client := callerOf(ctx).client
	if wait := a.guesses.try(client); wait > 0 {
		return false, tooManyGuesses(wait)
	}
	err = bcrypt.CompareHashAndPassword([]byte(hash), []byte(plain))
	if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
		logFrom(ctx).Warn("wrong password", "client", client)
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check the password: %w", err)
	}
	a.guesses.forgive(client)
	return true, nil
}

// signIn creates a login and returns its cookie.
func (a *auth) signIn(ctx context.Context) (http.Cookie, error) {
	token, _, err := a.store.CreateLogin(ctx, loginTTL)
	if err != nil {
		return http.Cookie{}, err
	}
	return *loginCookie(token, callerOf(ctx).secure), nil
}

func readCredentials(r *http.Request, secure bool) credentials {
	var cred credentials
	if scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " "); ok && strings.EqualFold(scheme, "Bearer") {
		cred.bearer = strings.TrimSpace(token)
	}
	if cookie, err := r.Cookie(cookieName(secure)); err == nil {
		cred.login = cookie.Value
	}
	return cred
}

// isSecure also believes X-Forwarded-Proto, from anyone, so that HTTPS works behind a proxy that
// isn't in TrustedProxies. A client that lies only gets a cookie that it can't use, so nothing but
// the choice of cookie may depend on this.
func isSecure(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func cookieName(secure bool) string {
	if secure {
		return secureCookie
	}
	return plainCookie
}

func loginCookie(token string, secure bool) *http.Cookie {
	return &http.Cookie{
		Name:     cookieName(secure),
		Value:    token,
		Path:     "/",
		MaxAge:   int(loginTTL / time.Second),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
	}
}

// expiredCookie makes the browser forget its login.
func expiredCookie(secure bool) http.Cookie {
	cookie := loginCookie("", secure)
	cookie.MaxAge = -1
	return *cookie
}
