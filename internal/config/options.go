package config

import (
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// Option describes one setting for help text and documentation.
type Option struct {
	// Flag is the flag name without dashes. It is empty for settings that have no flag.
	Flag string
	// Env is the environment variable.
	Env string
	// Default is the value used when neither is given. It is empty when there is none.
	Default     string
	Description string
}

// option pairs an Option with the code that checks and stores its value.
type option struct {
	Option
	boolean bool
	// verbatim keeps surrounding spaces, which can be part of a password.
	verbatim bool
	set      func(c *Config, value string) error
}

// Options lists every setting. Tests compare the documentation with it.
func Options() []Option {
	out := make([]Option, len(options))
	for i, o := range options {
		out[i] = o.Option
	}
	return out
}

// options is the single source for flags, variables, defaults, and help. Later entries may read
// what earlier ones stored in the Config.
var options = []option{
	{
		Option: Option{"data-dir", "YAMUSI_DATA_DIR", "./data", "Directory for the database, caches, and recordings"},
		set:    setDataDir,
	},
	{
		Option: Option{"http-addr", "YAMUSI_HTTP_ADDR", ":8480", "Address for the web app, the API, and media, as [host]:port"},
		set: func(c *Config, v string) error {
			c.HTTPAddr = v
			return checkListenAddr(v)
		},
	},
	{
		Option: Option{"https-addr", "YAMUSI_HTTPS_ADDR", "", "Another address, only for HTTPS, as [host]:port"},
		set: func(c *Config, v string) error {
			c.HTTPSAddr = v
			if v == "" {
				return nil
			}
			return checkListenAddr(v)
		},
	},
	{
		Option: Option{"tls-cert", "YAMUSI_TLS_CERT", "", "PEM certificate file for HTTPS. A renewed file is picked up without a restart. Yamusi makes its own if empty"},
		set:    func(c *Config, v string) error { c.TLSCert = v; return nil },
	},
	{
		Option: Option{"tls-key", "YAMUSI_TLS_KEY", "", "PEM private key file for HTTPS"},
		set:    func(c *Config, v string) error { c.TLSKey = v; return nil },
	},
	{
		Option: Option{"media-url", "YAMUSI_MEDIA_URL", "", "Base URL receivers fetch media from, such as http://192.0.2.10:8480. Found automatically if empty"},
		set:    setMediaURL,
	},
	{
		Option: Option{"event-port", "YAMUSI_EVENT_PORT", "41100", "UDP port for receiver events"},
		set:    setEventPort,
	},
	{
		Option: Option{"music-dirs", "YAMUSI_MUSIC_DIRS", "", "Music folders to add on first start, separated by '" + string(os.PathListSeparator) + "'"},
		set:    setMusicDirs,
	},
	{
		Option: Option{"receivers", "YAMUSI_RECEIVERS", "", "Receiver addresses to add at start, separated by commas"},
		set:    setReceivers,
	},
	{
		Option:  Option{"discovery", "YAMUSI_DISCOVERY", "true", "Search the network for receivers"},
		boolean: true,
		set:     setDiscovery,
	},
	{
		Option: Option{"ffmpeg", "YAMUSI_FFMPEG", "ffmpeg", "FFmpeg program name or path"},
		set:    func(c *Config, v string) error { c.FFmpeg = v; return required(v) },
	},
	{
		Option: Option{"ffprobe", "YAMUSI_FFPROBE", "ffprobe", "FFprobe program name or path"},
		set:    func(c *Config, v string) error { c.FFprobe = v; return required(v) },
	},
	{
		Option: Option{"log-level", "YAMUSI_LOG_LEVEL", "info", "Least severe messages to log: debug, info, warn, or error"},
		set:    setLogLevel,
	},
	{
		Option: Option{"log-format", "YAMUSI_LOG_FORMAT", LogText, "Log format: text or json"},
		set:    setLogFormat,
	},
	{
		// No flag: other users of the machine can read command lines.
		Option:   Option{"", "YAMUSI_ADMIN_PASSWORD", "", "Admin password to set on first start"},
		verbatim: true,
		set:      func(c *Config, v string) error { c.AdminPassword = Secret(v); return nil },
	},
	{
		Option: Option{"admin-password-file", "YAMUSI_ADMIN_PASSWORD_FILE", "", "File that holds the admin password, such as a Docker secret. Use instead of YAMUSI_ADMIN_PASSWORD"},
		set:    setAdminPasswordFile,
	},
	{
		Option: Option{"allowed-hosts", "YAMUSI_ALLOWED_HOSTS", "", "More host names to answer to while no password is set, such as music.example.com, separated by commas"},
		set:    setAllowedHosts,
	},
	{
		Option: Option{"trusted-proxies", "YAMUSI_TRUSTED_PROXIES", "", "IP addresses or ranges of reverse proxies that report the client's address in X-Forwarded-For, separated by commas"},
		set:    setTrustedProxies,
	},
}

// register adds the option's flag to fs. The flag only records its text, so that flags and
// variables go through the same checks later.
func (o option) register(fs *flag.FlagSet, values map[string]string) {
	if o.Flag == "" {
		return
	}
	usage := fmt.Sprintf("%s\n(%s", o.Description, o.Env)
	if o.Default != "" {
		usage += ", default " + o.Default
	}
	usage += ")"
	record := func(v string) error {
		values[o.Flag] = v
		return nil
	}
	if o.boolean {
		fs.BoolFunc(o.Flag, usage, record)
		return
	}
	fs.Func(o.Flag, usage, record)
}

// resolve picks the value to use, and names where it came from for error messages.
func (o option) resolve(flags map[string]string, lookupEnv func(string) (string, bool)) (value, source string) {
	if v, ok := flags[o.Flag]; ok && o.Flag != "" {
		return strings.TrimSpace(v), "--" + o.Flag
	}
	if v, ok := lookupEnv(o.Env); ok && v != "" {
		if o.verbatim {
			return v, o.Env
		}
		return strings.TrimSpace(v), o.Env
	}
	return o.Default, o.Env
}

func required(v string) error {
	if v == "" {
		return errors.New("can't be empty")
	}
	return nil
}

func setDataDir(c *Config, v string) error {
	if err := required(v); err != nil {
		return err
	}
	abs, err := filepath.Abs(v)
	if err != nil {
		return fmt.Errorf("find the full path of %q: %w", v, err)
	}
	c.DataDir = abs
	return nil
}

func checkListenAddr(v string) error {
	_, port, err := net.SplitHostPort(v)
	if err != nil {
		return fmt.Errorf(`%q isn't an address: use a form like ":8480" or "192.0.2.10:8480"`, v)
	}
	// Port 0 is allowed. It asks the system for a free port, which tests rely on.
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return fmt.Errorf("%q has an invalid port: use a number from 1 to 65535", v)
	}
	return nil
}

func setMediaURL(c *Config, v string) error {
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return fmt.Errorf("%q isn't a URL: use a form like http://192.0.2.10:8480", v)
	}
	if u.Scheme != "http" {
		return fmt.Errorf("%q must start with http://, because receivers can't be relied on to fetch HTTPS", v)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("must hold only a host, a port, and an optional path")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && ip.IsUnspecified() {
		return fmt.Errorf("receivers can't connect to %s: use this server's address on your network", ip)
	}
	c.MediaURL = strings.TrimRight(v, "/")
	return nil
}

func setEventPort(c *Config, v string) error {
	n, err := strconv.ParseUint(v, 10, 16)
	if err != nil || n == 0 {
		return fmt.Errorf("%q isn't a port: use a number from 1 to 65535", v)
	}
	c.EventPort = int(n)
	return nil
}

func setMusicDirs(c *Config, v string) error {
	var dirs []string
	for _, d := range tidyList(filepath.SplitList(v)) {
		abs, err := filepath.Abs(d)
		if err != nil {
			return fmt.Errorf("find the full path of %q: %w", d, err)
		}
		dirs = append(dirs, abs)
	}
	c.MusicDirs = tidyList(dirs)
	return nil
}

func setReceivers(c *Config, v string) error {
	hosts := tidyList(strings.Split(v, ","))
	for _, h := range hosts {
		if !validReceiverHost(h) {
			return fmt.Errorf("%q isn't a receiver address: use an IP address or host name, such as 192.0.2.20", h)
		}
	}
	c.Receivers = hosts
	return nil
}

// validReceiverHost accepts a host name or IP address with an optional port. Real receivers use
// port 80, but simulated ones don't.
func validReceiverHost(h string) bool {
	if net.ParseIP(h) != nil {
		return true
	}
	if host, port, err := net.SplitHostPort(h); err == nil {
		if n, err := strconv.ParseUint(port, 10, 16); err != nil || n == 0 {
			return false
		}
		if net.ParseIP(host) != nil {
			return true
		}
		h = host
	}
	return validHostName(h)
}

func validHostName(h string) bool {
	return h != "" && !strings.ContainsFunc(h, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' ||
			r == '.' || r == '-' || r == '_')
	})
}

func setAllowedHosts(c *Config, v string) error {
	var hosts []string
	for _, h := range tidyList(strings.Split(v, ",")) {
		name := strings.TrimSuffix(strings.ToLower(h), ".")
		if net.ParseIP(name) == nil && !validHostName(name) {
			return fmt.Errorf("%q isn't a host name: use a form like music.example.com, without a port", h)
		}
		hosts = append(hosts, name)
	}
	c.AllowedHosts = tidyList(hosts)
	return nil
}

func setTrustedProxies(c *Config, v string) error {
	for _, p := range tidyList(strings.Split(v, ",")) {
		network, err := parseNetwork(p)
		if err != nil {
			return fmt.Errorf("%q isn't an IP address or range: use a form like 192.0.2.5 or 192.0.2.0/28", p)
		}
		if network.Bits() == 0 {
			return fmt.Errorf("%q trusts every address: list only your reverse proxies", p)
		}
		c.TrustedProxies = append(c.TrustedProxies, network)
	}
	return nil
}

// parseNetwork reads an IP range, or an address as a range of one.
func parseNetwork(v string) (netip.Prefix, error) {
	if strings.Contains(v, "/") {
		network, err := netip.ParsePrefix(v)
		if err == nil && network.Addr().Is4In6() {
			err = errors.New("an IPv4 range in IPv6 form")
		}
		return network.Masked(), err
	}
	addr, err := netip.ParseAddr(v)
	if err != nil {
		return netip.Prefix{}, err
	}
	addr = addr.Unmap().WithZone("")
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

func setDiscovery(c *Config, v string) error {
	switch strings.ToLower(v) {
	case "1", "t", "true", "yes", "on":
		c.Discovery = true
	case "0", "f", "false", "no", "off":
		c.Discovery = false
	default:
		return fmt.Errorf("%q isn't true or false", v)
	}
	return nil
}

func setLogLevel(c *Config, v string) error {
	levels := map[string]slog.Level{
		"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError,
	}
	level, ok := levels[strings.ToLower(v)]
	if !ok {
		return fmt.Errorf("%q isn't a log level: use debug, info, warn, or error", v)
	}
	c.LogLevel = level
	return nil
}

func setLogFormat(c *Config, v string) error {
	v = strings.ToLower(v)
	if !slices.Contains([]string{LogText, LogJSON}, v) {
		return fmt.Errorf("%q isn't a log format: use text or json", v)
	}
	c.LogFormat = v
	return nil
}

func setAdminPasswordFile(c *Config, path string) error {
	if path == "" {
		return nil
	}
	if c.AdminPassword != "" {
		return errors.New("the admin password is set twice: use YAMUSI_ADMIN_PASSWORD or the file, not both")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read the admin password: %w", err)
	}
	// Editors and "echo" add a line ending that isn't part of the password.
	password := strings.TrimRight(string(b), "\r\n")
	if password == "" {
		return fmt.Errorf("%s is empty: write the admin password in it", path)
	}
	c.AdminPassword = Secret(password)
	return nil
}
