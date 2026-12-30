// Package api is yamusi's HTTP interface: the JSON API with its login, the stream of live
// updates, and the handler that ties them to the web app and the media routes.
//
// It is thin. Routes validate, call a package that does the work, and return the result.
package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"

	"github.com/ethanpil/yamusi/internal/store"
)

// BasePath starts the path of every API route.
const BasePath = "/api/v1"

// documentVersion is the version of the API and not of the program, so that the committed OpenAPI
// document changes only when the API does.
const documentVersion = "1"

// maxBody limits requests that don't set a limit of their own.
const maxBody = 1 << 20

// Feature registers one feature's routes, with paths relative to BasePath. A feature is a
// constructor's result, such as Playlists(service), and is passed in Options.Features:
//
//	func Playlists(p *playlist.Service) Feature {
//		return func(api huma.API) {
//			huma.Register(api, huma.Operation{OperationID: "list-playlists", ...}, handler)
//		}
//	}
//
// The registration must not touch the service, because Document runs it with nil services.
//
// Everything a feature registers needs a login. Handlers return ordinary errors: a
// *model.Conflict becomes HTTP 409, store.ErrNotFound 404, store.ErrInvalid 422, and anything
// unexpected is logged and hidden behind HTTP 500. For another status, return a huma error.
//
// Bodies are limited to 1 MiB. Uploads must set MaxBodyBytes and BodyReadTimeout themselves.
type Feature func(api huma.API)

// Options are what the handler needs.
type Options struct {
	Store *store.Store
	Log   *slog.Logger
	// Hub sends live updates. The caller runs it.
	Hub *Hub
	// Version is the program's version, for display.
	Version string
	// Web serves everything that no other route does.
	Web http.Handler
	// Media serves /media/ without a login, so it must check signatures itself. It may be nil.
	Media    http.Handler
	Features []Feature
	// AllowedHosts are more host names to answer to while no password is set, in lower case.
	AllowedHosts []string
	// TrustedProxies are the reverse proxies whose X-Forwarded-For header is believed.
	TrustedProxies []netip.Prefix

	// now and hashCost are changed only by tests, which can't wait.
	now      func() time.Time
	hashCost int
}

// New returns the handler for everything yamusi serves over HTTP.
func New(o Options) (http.Handler, error) {
	if o.now == nil {
		o.now = time.Now
	}
	if o.hashCost == 0 {
		o.hashCost = passwordCost
	}
	auth := newAuth(o)

	routes := http.NewServeMux()
	document, err := register(routes, auth, o)
	if err != nil {
		return nil, err
	}
	routes.HandleFunc("GET "+BasePath+"/openapi.json", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/openapi+json")
		_, _ = w.Write(document) // A failed write means that the client left.
	})
	routes.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		writeProblem(w, http.StatusNotFound, "Yamusi doesn't know this request. Reload the page.")
	})

	// Go recognizes cross-site requests by headers that only browsers send. Checking every
	// request, and not only those with a cookie, also protects households without a password.
	crossOrigin := http.NewCrossOriginProtection()
	crossOrigin.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeProblem(w, http.StatusForbidden, "Yamusi blocked a request from another website. Open yamusi directly.")
	}))

	root := http.NewServeMux()
	// The login check wraps the whole tree, so a new route can't be left unprotected by mistake.
	root.Handle("/api/", crossOrigin.Handler(auth.protect(routes)))
	if o.Media != nil {
		root.Handle("/media/", o.Media)
	}
	root.Handle("/", o.Web)
	return observe(o.Log, root), nil
}

// Document returns the OpenAPI document of the API with these features, as indented JSON. The
// features' services may be nil.
func Document(features ...Feature) ([]byte, error) {
	o := Options{Features: features}
	document, err := register(http.NewServeMux(), &auth{}, o)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := json.Indent(&out, document, "", "  "); err != nil {
		return nil, fmt.Errorf("format the OpenAPI document: %w", err)
	}
	out.WriteByte('\n')
	return out.Bytes(), nil
}

// register adds every route to mux and returns the OpenAPI document that describes them.
func register(mux *http.ServeMux, auth *auth, o Options) ([]byte, error) {
	config := huma.DefaultConfig("Yamusi", documentVersion)
	// The document is served from memory instead, and the documentation pages load scripts from
	// other servers.
	config.OpenAPIPath, config.DocsPath, config.SchemasPath = "", "", ""
	// The only hook adds a $schema field to every response.
	config.CreateHooks = nil

	api := huma.NewGroup(humago.New(mux, config), BasePath)
	api.UseSimpleModifier(func(op *huma.Operation) {
		// Huma's own limit doesn't cover multipart forms.
		if op.MaxBodyBytes == 0 {
			op.MaxBodyBytes = maxBody
		}
	})

	features := []Feature{
		healthRoutes(o.Store),
		sessionRoutes(auth, o.Version),
		passwordRoutes(auth),
		tokenRoutes(o.Store, o.Hub),
		settingsRoutes(o.Store, o.Hub),
		liveRoutes(o.Hub, auth),
	}
	for _, feature := range append(features, o.Features...) {
		feature(api)
	}
	document, err := json.Marshal(api.OpenAPI())
	if err != nil {
		return nil, fmt.Errorf("write the OpenAPI document: %w", err)
	}
	return document, nil
}
