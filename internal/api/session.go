package api

import (
	"context"
	"math"
	"net/http"
	"strconv"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/ethanpil/yamusi/internal/model"
	"github.com/ethanpil/yamusi/internal/store"
)

// Session tells the web app what to show first.
type Session struct {
	PasswordSet   bool   `json:"passwordSet" doc:"True when an admin password protects yamusi"`
	Authenticated bool   `json:"authenticated" doc:"True when this client may use the API"`
	Version       string `json:"version"`
}

// LoginInput is the body of a login.
type LoginInput struct {
	Password string `json:"password" maxLength:"1000"`
}

// PasswordInput sets or changes the admin password.
type PasswordInput struct {
	Current string `json:"current,omitempty" maxLength:"1000" doc:"Required if a password is set"`
	New     string `json:"new" minLength:"8" maxLength:"72"`
}

// PasswordRemoval removes the admin password.
type PasswordRemoval struct {
	Current string `json:"current" maxLength:"1000"`
}

// cookieOutput answers without a body, and sets or removes the login cookie.
type cookieOutput struct {
	SetCookie http.Cookie `header:"Set-Cookie"`
}

type sessionOutput struct{ Body Session }

func sessionRoutes(a *auth, version string) Feature {
	return func(api huma.API) {
		huma.Register(api, huma.Operation{
			OperationID: "get-session", Method: http.MethodGet, Path: "/session",
			Summary: "Check whether a login is needed", Tags: []string{"Access"},
		}, func(ctx context.Context, _ *struct{}) (*sessionOutput, error) {
			granted := callerOf(ctx).access
			saved, err := password.Get(ctx, a.store)
			if err != nil {
				return nil, err
			}
			return &sessionOutput{Session{
				PasswordSet:   saved.Hash != "",
				Authenticated: granted != accessNone,
				Version:       version,
			}}, nil
		})

		huma.Register(api, huma.Operation{
			OperationID: "login", Method: http.MethodPost, Path: "/login",
			Summary: "Sign a browser in", Tags: []string{"Access"},
		}, func(ctx context.Context, in *struct{ Body LoginInput }) (*cookieOutput, error) {
			return a.login(ctx, in.Body.Password)
		})

		huma.Register(api, huma.Operation{
			OperationID: "logout", Method: http.MethodPost, Path: "/logout",
			Summary: "Sign this browser out", Tags: []string{"Access"},
		}, func(ctx context.Context, _ *struct{}) (*cookieOutput, error) {
			c := callerOf(ctx)
			if err := a.store.DeleteLogin(ctx, c.login); err != nil {
				return nil, err
			}
			return &cookieOutput{expiredCookie(c.secure)}, nil
		})
	}
}

func passwordRoutes(a *auth) Feature {
	return func(api huma.API) {
		huma.Register(api, huma.Operation{
			OperationID: "set-password", Method: http.MethodPut, Path: "/password",
			Summary:     "Set or change the admin password",
			Description: "Signs out every other browser. API tokens keep working.",
			Tags:        []string{"Access"},
		}, func(ctx context.Context, in *struct{ Body PasswordInput }) (*cookieOutput, error) {
			hash, err := hashPassword(in.Body.New, a.cost)
			if err != nil {
				return nil, err
			}
			if err := a.replacePassword(ctx, in.Body.Current, hash); err != nil {
				return nil, err
			}
			// This also gives a login to a browser that had none, because no password was set.
			cookie, err := a.signIn(ctx)
			if err != nil {
				return nil, err
			}
			return &cookieOutput{cookie}, nil
		})

		huma.Register(api, huma.Operation{
			OperationID: "remove-password", Method: http.MethodPost, Path: "/password/remove",
			Summary: "Remove the admin password, so that everyone on the network has access",
			Tags:    []string{"Access"},
		}, func(ctx context.Context, in *struct{ Body PasswordRemoval }) (*cookieOutput, error) {
			if err := a.replacePassword(ctx, in.Body.Current, ""); err != nil {
				return nil, err
			}
			return &cookieOutput{expiredCookie(callerOf(ctx).secure)}, nil
		})
	}
}

func (a *auth) login(ctx context.Context, plain string) (*cookieOutput, error) {
	saved, err := password.Get(ctx, a.store)
	if err != nil {
		return nil, err
	}
	if saved.Hash == "" {
		return nil, huma.Error400BadRequest("No password is set. Reload the page.")
	}
	ok, err := a.guess(ctx, saved.Hash, plain)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, huma.Error401Unauthorized("Wrong password. Try again.")
	}
	cookie, err := a.signIn(ctx)
	if err != nil {
		return nil, err
	}
	// If the password changed since it was read, the sign-out that comes with the change may have
	// missed this login.
	now, err := password.Get(ctx, a.store)
	if err != nil {
		return nil, err
	}
	if now.Hash != saved.Hash {
		if err := a.store.DeleteLogin(ctx, cookie.Value); err != nil {
			return nil, err
		}
		return nil, huma.Error401Unauthorized("The password changed. Sign in with the new one.")
	}
	return &cookieOutput{cookie}, nil
}

// replacePassword saves a new hash, or none, and signs out every browser.
func (a *auth) replacePassword(ctx context.Context, current, hash string) error {
	if err := requirePerson(ctx); err != nil {
		return err
	}
	saved, err := password.Get(ctx, a.store)
	if err != nil {
		return err
	}
	if saved.Hash != "" {
		ok, err := a.guess(ctx, saved.Hash, current)
		if err != nil {
			return err
		}
		if !ok {
			// Not 401, which would tell the web app that the login ended.
			return huma.Error403Forbidden("Wrong current password. Try again.")
		}
	}
	_, err = password.Update(ctx, a.store, func(value *passwordSetting) error {
		if value.Hash != saved.Hash {
			return huma.Error409Conflict("The password changed on another device. Reload and try again.")
		}
		*value = passwordSetting{Hash: hash, Decided: true}
		return nil
	})
	if err != nil {
		return err
	}
	return a.store.DeleteOtherLogins(ctx, "")
}

// requirePerson refuses API tokens, so that a leaked one can't lock people out or make more.
func requirePerson(ctx context.Context) error {
	if callerOf(ctx).access == accessToken {
		return huma.Error403Forbidden("API tokens can't change passwords or tokens. Sign in instead.")
	}
	return nil
}

func tooManyGuesses(wait time.Duration) error {
	seconds := int(math.Ceil(wait.Seconds()))
	header := http.Header{"Retry-After": {strconv.Itoa(seconds)}}
	return huma.ErrorWithHeaders(huma.Error429TooManyRequests(
		"Too many wrong passwords. Wait a moment, then try again."), header)
}

// NewToken is an API token with the secret that is shown only once.
type NewToken struct {
	store.APIToken
	Secret string `json:"secret" doc:"Send it as 'Authorization: Bearer <secret>'. It can't be shown again"`
}

type tokenListOutput struct {
	Body struct {
		Items []store.APIToken `json:"items"`
	}
}

type newTokenOutput struct{ Body NewToken }

type newTokenInput struct {
	Body struct {
		Name string `json:"name" minLength:"1" maxLength:"60" doc:"What the token is for"`
	}
}

func tokenRoutes(s *store.Store, hub *Hub) Feature {
	return func(api huma.API) {
		huma.Register(api, huma.Operation{
			OperationID: "list-tokens", Method: http.MethodGet, Path: "/tokens",
			Summary: "List API tokens", Tags: []string{"Access"},
		}, func(ctx context.Context, _ *struct{}) (*tokenListOutput, error) {
			tokens, err := s.APITokens(ctx)
			if err != nil {
				return nil, err
			}
			out := &tokenListOutput{}
			out.Body.Items = tokens
			return out, nil
		})

		huma.Register(api, huma.Operation{
			OperationID: "create-token", Method: http.MethodPost, Path: "/tokens",
			Summary: "Create an API token for another app", Tags: []string{"Access"},
			DefaultStatus: http.StatusCreated,
		}, func(ctx context.Context, in *newTokenInput) (*newTokenOutput, error) {
			if err := requirePerson(ctx); err != nil {
				return nil, err
			}
			secret, token, err := s.CreateAPIToken(ctx, in.Body.Name)
			if err != nil {
				return nil, err
			}
			hub.Changed(model.TopicTokens)
			return &newTokenOutput{NewToken{APIToken: token, Secret: secret}}, nil
		})

		huma.Register(api, huma.Operation{
			OperationID: "delete-token", Method: http.MethodDelete, Path: "/tokens/{id}",
			Summary: "Revoke an API token", Tags: []string{"Access"},
		}, func(ctx context.Context, in *struct {
			ID string `path:"id"`
		}) (*struct{}, error) {
			if err := requirePerson(ctx); err != nil {
				return nil, err
			}
			if err := s.DeleteAPIToken(ctx, in.ID); err != nil {
				return nil, err
			}
			hub.Changed(model.TopicTokens)
			return nil, nil
		})
	}
}
