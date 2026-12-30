package upnp

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

const (
	requestTimeout = 5 * time.Second

	// maxAnswer is far above a description or an answer, which are a few kilobytes.
	maxAnswer = 256 << 10
)

func newHTTPClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			// No proxy, whatever the environment says: receivers are on the local network.
			Proxy: nil,
			// Receivers close kept connections without notice, which would fail the next request.
			DisableKeepAlives: true,
		},
		// Receivers never redirect. A redirect could lead yamusi to any other server.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// send makes a request and returns the status and the body of the answer.
func send(client *http.Client, req *http.Request) (status int, body []byte, err error) {
	res, err := client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", yxc.ErrUnreachable, err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err = io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err != nil {
		return 0, nil, fmt.Errorf("%w: %w", yxc.ErrUnreachable, err)
	}
	if len(body) > maxAnswer {
		return 0, nil, fmt.Errorf("%w: more than %d bytes", yxc.ErrBadAnswer, maxAnswer)
	}
	return res.StatusCode, body, nil
}

var errNoXML = errors.New("no XML")

// cleanXML repairs what makes Go's parser refuse a document: names that were cut in the middle of a
// character, and control characters.
func cleanXML(data []byte) ([]byte, error) {
	data = bytes.Map(validInXML, bytes.ToValidUTF8(data, []byte("\uFFFD")))
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errNoXML
	}
	return data, nil
}

// validInXML replaces characters that XML 1.0 can't hold with spaces.
func validInXML(r rune) rune {
	switch {
	case r == '\t', r == '\n', r == '\r':
		return r
	case r < ' ', r == 0xFFFE, r == 0xFFFF:
		return ' '
	default:
		return r
	}
}

// anyCharset accepts whatever encoding a document claims, because cleanXML already made it UTF-8.
func anyCharset(_ string, input io.Reader) (io.Reader, error) { return input, nil }

// escaper uses only the five names that XML defines. Go's own escaping writes numbers, such as
// &#34;, and it is unknown whether every receiver reads those.
var escaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

// escape makes a text safe inside an element or a quoted attribute.
func escape(s string) string {
	return escaper.Replace(strings.Map(validInXML, strings.ToValidUTF8(s, "\uFFFD")))
}
