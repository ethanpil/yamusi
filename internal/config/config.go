// Package config reads yamusi's settings from flags and YAMUSI_* environment variables.
//
// It holds only what must be known before the server starts. Everything people change while it
// runs lives in the database instead.
package config

import (
	"encoding"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/netip"
	"strings"
)

// Config is the validated startup configuration.
type Config struct {
	// DataDir holds the database, caches, and recordings. It is absolute.
	DataDir string
	// HTTPAddr always serves plain HTTP, because receivers fetch media without HTTPS.
	HTTPAddr string
	// HTTPSAddr is empty when HTTPS is off. When set, TLSCert and TLSKey are set too.
	HTTPSAddr string
	TLSCert   string
	TLSKey    string
	// MediaURL is the base address receivers fetch media from, without a trailing slash. When it
	// is empty, the server uses the local address that routes to each receiver.
	MediaURL string
	// EventPort is the UDP port receivers send events to.
	EventPort int
	// MusicDirs seeds the library on first start. The paths are absolute, and might not exist
	// yet: a network share can be mounted later.
	MusicDirs []string
	// Receivers are hosts, with an optional port, to add at start.
	Receivers []string
	Discovery bool
	// FFmpeg and FFprobe are program names to look up in PATH, or paths.
	FFmpeg    string
	FFprobe   string
	LogLevel  slog.Level
	LogFormat string
	// AdminPassword seeds the admin password. It is empty when none was given.
	AdminPassword Secret
	// AllowedHosts are more host names that yamusi answers to while no password is set, in lower
	// case and without a final dot.
	AllowedHosts []string
	// TrustedProxies are the reverse proxies whose X-Forwarded-For header is believed.
	TrustedProxies []netip.Prefix
}

// Log formats.
const (
	LogText = "text"
	LogJSON = "json"
)

// Secret is a string that hides itself when printed, logged, or encoded, so that logging a
// Config can't leak it. Convert it to a string to use it.
type Secret string

var _ encoding.TextMarshaler = Secret("")

// String returns a placeholder, or nothing if the secret is empty.
func (s Secret) String() string {
	if s == "" {
		return ""
	}
	return "[hidden]"
}

// GoString hides the secret from the %#v verb.
func (s Secret) GoString() string { return fmt.Sprintf("%q", s.String()) }

// MarshalText hides the secret from encoders and structured logs.
func (s Secret) MarshalText() ([]byte, error) { return []byte(s.String()), nil }

// HTTPS reports whether HTTPS is configured.
func (c *Config) HTTPS() bool { return c.HTTPSAddr != "" }

// NewLogger returns a logger that writes to w with the configured level and format.
func (c *Config) NewLogger(w io.Writer) *slog.Logger {
	opts := &slog.HandlerOptions{Level: c.LogLevel}
	if c.LogFormat == LogJSON {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

// Load registers yamusi's flags on fs, parses args, and returns the validated configuration. A
// flag wins over its environment variable, which wins over the default. An empty environment
// variable counts as not set, because that is what an unfilled line in a Compose file produces.
//
// The caller creates fs, so a command can register flags of its own first and read leftover
// arguments from it afterward. lookupEnv is normally os.LookupEnv. The error lists every problem
// at once, or is flag.ErrHelp when help was asked for.
func Load(fs *flag.FlagSet, args []string, lookupEnv func(string) (string, bool)) (*Config, error) {
	fromFlags := map[string]string{}
	for _, o := range options {
		o.register(fs, fromFlags)
	}
	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	cfg := &Config{}
	var problems []error
	for _, o := range options {
		value, source := o.resolve(fromFlags, lookupEnv)
		if err := o.set(cfg, value); err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", source, err))
		}
	}
	// Checks across options only make sense, and only read well, once each option is sound.
	if len(problems) == 0 {
		problems = cfg.checkTogether()
	}
	if len(problems) > 0 {
		return nil, errors.Join(problems...)
	}
	return cfg, nil
}

// checkTogether finds options that are fine alone but not in combination.
func (c *Config) checkTogether() []error {
	var problems []error
	hasCert, hasKey := c.TLSCert != "", c.TLSKey != ""
	if hasCert != hasKey {
		problems = append(problems, errors.New(
			"HTTPS needs both a certificate and a key: set YAMUSI_TLS_CERT and YAMUSI_TLS_KEY together"))
	}
	if c.HTTPS() && !hasCert && !hasKey {
		problems = append(problems, errors.New(
			"YAMUSI_HTTPS_ADDR is set without a certificate: also set YAMUSI_TLS_CERT and YAMUSI_TLS_KEY"))
	}
	if hasCert && hasKey && !c.HTTPS() {
		problems = append(problems, errors.New(
			`a certificate is set, but HTTPS is off: also set YAMUSI_HTTPS_ADDR, such as ":8443"`))
	}
	if c.HTTPS() && c.HTTPSAddr == c.HTTPAddr && !strings.HasSuffix(c.HTTPAddr, ":0") {
		problems = append(problems, fmt.Errorf(
			"HTTP and HTTPS can't share the address %q: give YAMUSI_HTTPS_ADDR another port", c.HTTPAddr))
	}
	return problems
}

// tidyList trims every entry, dropping blanks and repeats.
func tidyList(parts []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}
