package media

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
)

// proxy is an HTTP proxy for FFmpeg alone. FFmpeg opens the many addresses inside an HLS playlist by
// itself, and through the proxy the same address check applies to them as to every station. It listens
// only on this machine and needs a password.
//
// FFmpeg speaks plain HTTP to the proxy even for https addresses, and the proxy encrypts. Were FFmpeg
// to do that itself, it would have to be allowed its httpproxy protocol, and it opens httpproxy://
// addresses from playlists too: straight to any server, past the check.
type proxy struct {
	upstream *upstream
	server   *http.Server
	address  string
	password string

	mu sync.Mutex
	// runs has the trail of each run of FFmpeg, by the user name that it has here.
	runs map[string]*trail
}

func newProxy(ctx context.Context, u *upstream, log *slog.Logger) (*proxy, error) {
	listener, err := new(net.ListenConfig).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("prepare for HLS stations: %w", err)
	}
	p := &proxy{upstream: u, address: listener.Addr().String(), password: rand.Text(), runs: map[string]*trail{}}
	p.server = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: dialTimeout,
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
	go func() {
		if err := p.server.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
			log.Error("HLS stations don't work anymore", "error", err)
		}
	}()
	return p, nil
}

func (p *proxy) close() error { return p.server.Close() }

// begin returns the environment that makes one run of FFmpeg use the proxy. All its requests follow one trail, because a
// server on the internet that answers one of them can choose the addresses of the others. The caller must call end after
// the run.
func (p *proxy) begin(foreign bool) (env []string, end func()) {
	user := rand.Text()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.runs[user] = newTrail(foreign)
	u := url.URL{Scheme: "http", User: url.UserPassword(user, p.password), Host: p.address}
	return []string{"http_proxy=" + u.String()}, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.runs, user)
	}
}

func (p *proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	way, ok := p.authorized(r)
	if !ok {
		w.Header().Set("Proxy-Authenticate", `Basic realm="yamusi"`)
		w.WriteHeader(http.StatusProxyAuthRequired)
		return
	}
	p.forward(w, r.WithContext(withTrail(r.Context(), way)))
}

// authorized returns the trail of the run that sent a request.
func (p *proxy) authorized(r *http.Request) (*trail, bool) {
	// The header has the same form as Authorization, which net/http can read.
	probe := http.Request{Header: http.Header{"Authorization": r.Header["Proxy-Authorization"]}}
	user, password, ok := probe.BasicAuth()
	if !ok || subtle.ConstantTimeCompare([]byte(password), []byte(p.password)) != 1 {
		return nil, false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	way, ok := p.runs[user]
	return way, ok
}

// secureHost goes before the name of a host that must be reached over https.
const secureHost = "yamusi-https."

// maxHLSPlaylist is enough for a playlist that goes back a whole day.
const maxHLSPlaylist = 4 << 20

// Where https addresses are in playlists: alone on a line, or in a URI attribute. The second group is a
// user and password. FFmpeg refuses any address that this misses. Addresses without a scheme take over the one of the playlist.
var (
	secureAddress  = regexp.MustCompile(`(?im)^([ \t]*|#.*?URI="?)https://([^/@\s"]*@)?`)
	inheritAddress = regexp.MustCompile(`(?im)^([ \t]*|#.*?URI="?)//([^/@\s"]*@)?`)
)

// plainAddress returns the address under which FFmpeg asks the proxy for a http or https address.
func plainAddress(address string) string {
	return secureAddress.ReplaceAllString(address, "${1}http://${2}"+secureHost)
}

// plainPlaylist does the same for the addresses in a playlist.
func plainPlaylist(text []byte, secure bool) []byte {
	text = secureAddress.ReplaceAll(text, []byte("${1}http://${2}"+secureHost))
	if secure {
		text = inheritAddress.ReplaceAll(text, []byte("${1}http://${2}"+secureHost))
	}
	return text
}

// forward passes on a request.
func (p *proxy) forward(w http.ResponseWriter, r *http.Request) {
	if err := checkURL(r.URL); err != nil {
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	host, secure := strings.CutPrefix(r.URL.Host, secureHost)
	if secure {
		out.URL.Scheme = "https"
	}
	out.URL.Host, out.Host = host, host
	for name := range out.Header {
		if strings.HasPrefix(name, "Proxy-") || name == "Connection" {
			out.Header.Del(name)
		}
	}
	// FFmpeg follows redirects itself, and comes back here for them.
	response, err := p.upstream.client.Transport.RoundTrip(out)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer func() { _ = response.Body.Close() }()
	if err := answer(w, response, secure); err != nil {
		// FFmpeg must not take half of a segment for a whole one.
		panic(http.ErrAbortHandler)
	}
}

// answer passes on a response.
func answer(w http.ResponseWriter, response *http.Response, secure bool) error {
	h := w.Header()
	maps.Copy(h, response.Header)
	if location := h.Get("Location"); location != "" {
		h.Set("Location", string(plainPlaylist([]byte(location), secure)))
	}
	body := bufio.NewReader(response.Body)
	// An error shows up again when the body is read.
	if head, _ := body.Peek(len("#EXTM3U")); string(head) != "#EXTM3U" {
		w.WriteHeader(response.StatusCode)
		_, err := io.Copy(w, body)
		return err
	}
	text, err := io.ReadAll(io.LimitReader(body, maxHLSPlaylist))
	if err != nil {
		return err
	}
	// The playlist is sent whole and with another length, even if FFmpeg asked for a range.
	for _, name := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
		h.Del(name)
	}
	_, err = w.Write(plainPlaylist(text, secure))
	return err
}
