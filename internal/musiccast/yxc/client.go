// Package yxc talks to MusicCast receivers through Yamaha Extended Control, their HTTP API.
//
// The paths, parameters, and fields come from Yamaha's YXC API specifications, revision 2.00. The
// few that those leave out, and where they come from, are noted next to the code.
package yxc

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	basePath = "/YamahaExtendedControl/v1/"

	// appName has to start with "MusicCast/", or receivers send no events.
	appName = "MusicCast/1.0"

	defaultTimeout = 5 * time.Second
	// slowFactor stretches the timeout for requests that make the receiver wait for other devices
	// or for the internet.
	slowFactor = 3
	// listFactor is for menus. The specification says that reading one can take 30 seconds, during
	// which the receiver does nothing else.
	listFactor = 7

	// maxAnswer is far above the largest known answer, a capability report of about 20 kB.
	maxAnswer = 1 << 20
)

// Client sends requests to one receiver. It sends one at a time, because receivers misbehave under
// parallel requests. So share one Client per receiver. It is safe for concurrent use.
type Client struct {
	base      string
	http      *http.Client
	timeout   time.Duration
	eventPort int
	// turn holds one token while a request runs. Unlike a mutex, waiting for it can be canceled.
	turn chan struct{}
}

// Option changes how a Client works.
type Option func(*Client)

// WithTimeout sets how long one request may take, not counting the wait for its turn. The default
// is 5 seconds.
func WithTimeout(d time.Duration) Option {
	return func(c *Client) { c.timeout = d }
}

// WithEventPort asks the receiver to send events to this UDP port. Receivers forget a subscriber
// after 10 minutes, and every request renews it.
func WithEventPort(port int) Option {
	return func(c *Client) { c.eventPort = port }
}

// WithTransport replaces the HTTP transport.
func WithTransport(t http.RoundTripper) Option {
	return func(c *Client) { c.http.Transport = t }
}

// New returns a client for the receiver at host, an address or name with an optional port.
func New(host string, options ...Option) *Client {
	c := &Client{
		base: "http://" + bracketIPv6(host),
		http: &http.Client{
			Transport: newTransport(),
			// Receivers never redirect. Something else would be answering.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		timeout: defaultTimeout,
		turn:    make(chan struct{}, 1),
	}
	for _, option := range options {
		option(c)
	}
	return c
}

func bracketIPv6(host string) string {
	if ip := net.ParseIP(host); ip != nil && ip.To4() == nil {
		return "[" + host + "]"
	}
	return host
}

func newTransport() *http.Transport {
	return &http.Transport{
		// No proxy, whatever the environment says: receivers are on the local network.
		Proxy: nil,
		// Go repeats a GET when a kept connection turns out to be closed. Here a GET can be a toggle
		// or a volume step, which must not run twice.
		DisableKeepAlives: true,
	}
}

// request is one call to a receiver.
type request struct {
	// endpoint is the path below the base, such as main/getStatus.
	endpoint string
	query    string
	// body makes the request a POST with JSON.
	body any
	// patience multiplies the timeout. 0 means 1.
	patience int
}

// get calls an endpoint and reads its answer into out.
func (c *Client) get(ctx context.Context, endpoint, query string, out any) error {
	return c.call(ctx, request{endpoint: endpoint, query: query}, out)
}

// set calls an endpoint whose answer holds nothing but success or failure.
func (c *Client) set(ctx context.Context, endpoint, query string) error {
	return c.get(ctx, endpoint, query, nil)
}

func (c *Client) call(ctx context.Context, r request, out any) error {
	answer, err := c.fetch(ctx, r)
	if err != nil {
		return fmt.Errorf("%s: %w", r.endpoint, err)
	}
	if err := decodeAnswer(answer, out); err != nil {
		return fmt.Errorf("%s: %w", r.endpoint, err)
	}
	return nil
}

// fetch waits for its turn and returns the body of the answer.
func (c *Client) fetch(ctx context.Context, r request) ([]byte, error) {
	select {
	case c.turn <- struct{}{}:
		defer func() { <-c.turn }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	limited, cancel := context.WithTimeout(ctx, c.timeout*time.Duration(max(r.patience, 1)))
	defer cancel()
	answer, err := c.send(limited, r)
	if err != nil && ctx.Err() != nil {
		// The caller gave up. That says nothing about the receiver.
		return nil, ctx.Err()
	}
	return answer, err
}

func (c *Client) send(ctx context.Context, r request) ([]byte, error) {
	req, err := c.newRequest(ctx, r)
	if err != nil {
		return nil, err
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%w: HTTP status %s", ErrBadAnswer, res.Status)
	}
	answer, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	if len(answer) > maxAnswer {
		return nil, fmt.Errorf("%w: more than %d bytes", ErrBadAnswer, maxAnswer)
	}
	return answer, nil
}

func (c *Client) newRequest(ctx context.Context, r request) (*http.Request, error) {
	address := c.base + basePath + r.endpoint
	if r.query != "" {
		address += "?" + r.query
	}
	method, body := http.MethodGet, []byte(nil)
	if r.body != nil {
		var err error
		if body, err = json.Marshal(r.body); err != nil {
			return nil, fmt.Errorf("write the request: %w", err)
		}
		method = http.MethodPost
	}
	req, err := http.NewRequestWithContext(ctx, method, address, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("write the request: %w", err)
	}
	if r.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.eventPort != 0 {
		// The specification spells them like this, and it is unknown whether receivers accept Go's
		// canonical spelling.
		req.Header["X-AppName"] = []string{appName}
		req.Header["X-AppPort"] = []string{strconv.Itoa(c.eventPort)}
	}
	return req, nil
}

// ArtURL turns an album art address from an answer into a full one. Receivers report paths on
// themselves, but full addresses for some services. It returns "" when there is no art.
func (c *Client) ArtURL(ref string) string {
	if ref == "" {
		return ""
	}
	base, err := url.Parse(c.base + "/")
	if err != nil {
		return ""
	}
	full, err := base.Parse(ref)
	if err != nil || (full.Scheme != "http" && full.Scheme != "https") {
		return ""
	}
	return full.String()
}

// params writes a query from names and values, in the order of the specification. It leaves out
// empty values, which stand for optional parameters that aren't set.
func params(pairs ...string) string {
	var b strings.Builder
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] == "" {
			continue
		}
		if b.Len() > 0 {
			b.WriteByte('&')
		}
		b.WriteString(pairs[i] + "=" + url.QueryEscape(pairs[i+1]))
	}
	return b.String()
}

func enable(on bool) string { return params("enable", strconv.FormatBool(on)) }

func number(name string, n int) string { return params(name, strconv.Itoa(n)) }
