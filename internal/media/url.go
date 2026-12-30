package media

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"regexp"
	"strings"

	"github.com/ethanpil/yamusi/internal/store"
)

// Addresses look like /media/<signature>/<kind>/<id>/<tag>/<rendition>.<extension>. The signature
// covers everything after it, so a receiver, or anyone who sees one address, can't make another.
//
// They don't expire: a queue can last for days, and receivers keep an address for as long as they
// like. A new secret makes all of them useless at once.
const pathPrefix = "/media/"

const (
	secretSize = 32
	// signatureSize is 128 bits, which can't be guessed. Shorter addresses are safer with receivers.
	signatureSize = 16
	// noTag stands for an empty tag, because an empty part would make a double slash.
	noTag = "-"
)

var secretSetting = store.Setting[string]{Key: "media.secret"}

// LoadSecret returns the key that signs addresses. It creates one on the first start, and keeps it,
// so that receivers can go on playing while yamusi restarts.
func LoadSecret(ctx context.Context, db *store.Store) ([]byte, error) {
	text, err := secretSetting.Update(ctx, db, func(value *string) error {
		if *value == "" {
			key := make([]byte, secretSize)
			_, _ = rand.Read(key) // It never fails.
			*value = base64.RawStdEncoding.EncodeToString(key)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("load the key for media addresses: %w", err)
	}
	key, err := base64.RawStdEncoding.DecodeString(text)
	if err != nil {
		return nil, errors.New("load the key for media addresses: the saved key is damaged")
	}
	return key, nil
}

// target is what an address points to.
type target struct {
	kind string
	id   string
	tag  string
	// rendition says how it is sent.
	rendition rendition
}

// safePart matches IDs and tags that no receiver or proxy will rewrite. It excludes a leading dot, and
// so "..".
var safePart = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]{0,127}$`)

// address returns the full address of a target for one receiver.
func (s *Server) address(ctx context.Context, receiverHost string, t target) (string, error) {
	if t.tag == "" {
		t.tag = noTag
	}
	if !safePart.MatchString(t.id) || !safePart.MatchString(t.tag) {
		return "", fmt.Errorf("make a media address: %q or %q can't be part of one", t.id, t.tag)
	}
	base, err := s.baseURL(ctx, receiverHost)
	if err != nil {
		return "", err
	}
	rest := strings.Join([]string{t.kind, t.id, t.tag, t.rendition.String()}, "/")
	return localURL(base, pathPrefix+s.sign(rest)+"/"+rest), nil
}

func (s *Server) sign(rest string) string {
	mac := hmac.New(sha256.New, s.options.Secret)
	mac.Write([]byte(rest))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil)[:signatureSize])
}

// verify reads a path. ok is false if this server didn't sign it.
func (s *Server) verify(path string) (t target, ok bool) {
	path, ok = strings.CutPrefix(path, pathPrefix)
	if !ok {
		return target{}, false
	}
	signature, rest, _ := strings.Cut(path, "/")
	if !hmac.Equal([]byte(signature), []byte(s.sign(rest))) {
		return target{}, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 4 {
		return target{}, false
	}
	t = target{kind: parts[0], id: parts[1], tag: parts[2]}
	if t.tag == noTag {
		t.tag = ""
	}
	t.rendition, ok = parseRendition(parts[3])
	return t, ok
}

// baseURL returns the start of the addresses for one receiver, without a trailing slash.
func (s *Server) baseURL(ctx context.Context, receiverHost string) (string, error) {
	if s.options.MediaURL != "" {
		return strings.TrimRight(s.options.MediaURL, "/"), nil
	}
	host, port, err := net.SplitHostPort(*s.httpAddr.Load())
	if err != nil {
		return "", fmt.Errorf("find this server's address: %w", err)
	}
	if listen, err := netip.ParseAddr(host); host == "" || err == nil && listen.IsUnspecified() {
		if host, err = routeTo(ctx, receiverHost); err != nil {
			return "", fmt.Errorf("find the address that %s can reach this server at. Set YAMUSI_MEDIA_URL if it can't be found: %w",
				receiverHost, err)
		}
	}
	return "http://" + net.JoinHostPort(host, port), nil
}

// routeTo returns this machine's address on the way to a host. Connecting a UDP socket only looks up
// the route and sends nothing. The port doesn't matter.
func routeTo(ctx context.Context, host string) (string, error) {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	// Receivers prefer IPv4, and a local IPv6 address needs a zone, which means nothing to others.
	conn, err := new(net.Dialer).DialContext(ctx, "udp4", net.JoinHostPort(host, "80"))
	if err != nil {
		var errV6 error
		if conn, errV6 = new(net.Dialer).DialContext(ctx, "udp6", net.JoinHostPort(host, "80")); errV6 != nil {
			return "", err
		}
	}
	defer func() { _ = conn.Close() }() // Nothing was sent.
	return conn.LocalAddr().(*net.UDPAddr).IP.String(), nil
}
