package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func load(t *testing.T, args []string, env map[string]string) (*Config, error) {
	t.Helper()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return Load(fs, args, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
}

func mustLoad(t *testing.T, args []string, env map[string]string) *Config {
	t.Helper()
	c, err := load(t, args, env)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func abs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestDefaults(t *testing.T) {
	got := mustLoad(t, nil, nil)
	want := &Config{
		DataDir: abs(t, "data"), HTTPAddr: ":8480", EventPort: 41100, Discovery: true,
		FFmpeg: "ffmpeg", FFprobe: "ffprobe", LogLevel: slog.LevelInfo, LogFormat: "text",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
}

func TestPrecedence(t *testing.T) {
	env := map[string]string{"YAMUSI_HTTP_ADDR": ":1000", "YAMUSI_EVENT_PORT": "2000", "YAMUSI_LOG_LEVEL": "", "YAMUSI_DISCOVERY": "true"}
	c := mustLoad(t, []string{"--http-addr", ":3000", "--discovery=false"}, env)
	if c.HTTPAddr != ":3000" {
		t.Errorf("a flag must win over its variable, got %s", c.HTTPAddr)
	}
	if c.Discovery {
		t.Error("--discovery=false must win over YAMUSI_DISCOVERY=true")
	}
	if c.EventPort != 2000 {
		t.Errorf("a variable must win over the default, got %d", c.EventPort)
	}
	if c.LogLevel != slog.LevelInfo {
		t.Error("an empty variable must count as not set")
	}
	if c := mustLoad(t, []string{"--discovery"}, map[string]string{"YAMUSI_DISCOVERY": "off"}); !c.Discovery {
		t.Error("a bare --discovery must turn it on")
	}
}

func TestLists(t *testing.T) {
	sep := string(os.PathListSeparator)
	c := mustLoad(t, nil, map[string]string{
		"YAMUSI_MUSIC_DIRS": strings.Join([]string{"/music", "", "/music/", "rel dir"}, sep),
		"YAMUSI_RECEIVERS":  " 192.0.2.20, den.local ,,192.0.2.20,127.0.0.1:8081,2001:db8::1,[2001:db8::1]:80",
	})
	if want := []string{abs(t, "/music"), abs(t, "rel dir")}; !reflect.DeepEqual(c.MusicDirs, want) {
		t.Errorf("music dirs = %q, want %q", c.MusicDirs, want)
	}
	want := []string{"192.0.2.20", "den.local", "127.0.0.1:8081", "2001:db8::1", "[2001:db8::1]:80"}
	if !reflect.DeepEqual(c.Receivers, want) {
		t.Errorf("receivers = %q, want %q", c.Receivers, want)
	}
}

func TestHostsAndProxies(t *testing.T) {
	c := mustLoad(t, []string{"--trusted-proxies", "192.0.2.5, 198.51.100.9/28,::ffff:192.0.2.6,2001:db8::1"},
		map[string]string{"YAMUSI_ALLOWED_HOSTS": "Music.Example.com, music.example.com.,,nas.example"})
	if want := []string{"music.example.com", "nas.example"}; !reflect.DeepEqual(c.AllowedHosts, want) {
		t.Errorf("allowed hosts = %q, want %q", c.AllowedHosts, want)
	}
	want := "[192.0.2.5/32 198.51.100.0/28 192.0.2.6/32 2001:db8::1/128]"
	if got := fmt.Sprint(c.TrustedProxies); got != want {
		t.Errorf("trusted proxies = %s, want %s", got, want)
	}
}

func TestRejects(t *testing.T) {
	tests := []struct {
		env, value, want string
	}{
		{"YAMUSI_HTTP_ADDR", "8480", `use a form like ":8480"`},
		{"YAMUSI_HTTP_ADDR", ":99999", "invalid port"},
		{"YAMUSI_HTTPS_ADDR", "nope", "isn't an address"},
		{"YAMUSI_EVENT_PORT", "0", "1 to 65535"},
		{"YAMUSI_EVENT_PORT", "x", "1 to 65535"},
		{"YAMUSI_MEDIA_URL", "192.0.2.10:8480", "isn't a URL"},
		{"YAMUSI_MEDIA_URL", "https://music.example", "must start with http://"},
		{"YAMUSI_MEDIA_URL", "http://0.0.0.0:8480", "can't connect"},
		{"YAMUSI_MEDIA_URL", "http://host/?a=b", "only a host"},
		{"YAMUSI_RECEIVERS", "http://192.0.2.20", "isn't a receiver address"},
		{"YAMUSI_RECEIVERS", "192.0.2.20 192.0.2.21", "isn't a receiver address"},
		{"YAMUSI_RECEIVERS", "192.0.2.20:0", "isn't a receiver address"},
		{"YAMUSI_ALLOWED_HOSTS", "https://music.example.com", "isn't a host name"},
		{"YAMUSI_ALLOWED_HOSTS", "music.example.com:8480", "without a port"},
		{"YAMUSI_ALLOWED_HOSTS", "*.example.com", "isn't a host name"},
		{"YAMUSI_TRUSTED_PROXIES", "proxy.lan", "isn't an IP address"},
		{"YAMUSI_TRUSTED_PROXIES", "192.0.2.0/33", "isn't an IP address"},
		{"YAMUSI_TRUSTED_PROXIES", "0.0.0.0/0", "trusts every address"},
		{"YAMUSI_DISCOVERY", "maybe", "true or false"},
		{"YAMUSI_LOG_LEVEL", "loud", "use debug, info, warn, or error"},
		{"YAMUSI_LOG_FORMAT", "xml", "use text or json"},
		{"YAMUSI_ADMIN_PASSWORD_FILE", "/does/not/exist", "read the admin password"},
	}
	for _, tt := range tests {
		t.Run(tt.env+"="+tt.value, func(t *testing.T) {
			_, err := load(t, nil, map[string]string{tt.env: tt.value})
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), tt.env) {
				t.Errorf("got %v, want a mention of %s and %q", err, tt.env, tt.want)
			}
		})
	}
}

func TestReportsEveryProblemAndItsSource(t *testing.T) {
	_, err := load(t, []string{"--event-port", "x"}, map[string]string{"YAMUSI_LOG_FORMAT": "xml"})
	if err == nil || !strings.Contains(err.Error(), "--event-port") || !strings.Contains(err.Error(), "YAMUSI_LOG_FORMAT") {
		t.Errorf("got %v", err)
	}
}

func TestHTTPSCombinations(t *testing.T) {
	addr, cert, key := "YAMUSI_HTTPS_ADDR", "YAMUSI_TLS_CERT", "YAMUSI_TLS_KEY"
	tests := []struct {
		name string
		env  map[string]string
		want string
	}{
		{"complete", map[string]string{addr: ":8443", cert: "c", key: "k"}, ""},
		{"no files", map[string]string{addr: ":8443"}, "without a certificate"},
		{"no key", map[string]string{addr: ":8443", cert: "c"}, "both"},
		{"no cert", map[string]string{key: "k"}, "both"},
		{"no address", map[string]string{cert: "c", key: "k"}, "HTTPS is off"},
		{"same port", map[string]string{addr: ":8480", cert: "c", key: "k"}, "can't share"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, err := load(t, nil, tt.env)
			if tt.want == "" {
				if err != nil || !c.HTTPS() {
					t.Fatalf("got %v, %v", c, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("got %v, want %q", err, tt.want)
			}
		})
	}
}

func TestMediaURLDropsTrailingSlash(t *testing.T) {
	c := mustLoad(t, []string{"--media-url", "http://192.0.2.10:8480/"}, nil)
	if c.MediaURL != "http://192.0.2.10:8480" {
		t.Errorf("got %q", c.MediaURL)
	}
}

func TestAdminPassword(t *testing.T) {
	file := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(file, []byte(" from file \r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c := mustLoad(t, nil, map[string]string{"YAMUSI_ADMIN_PASSWORD_FILE": file}); string(c.AdminPassword) != " from file " {
		t.Errorf("only the line ending must go, got %q", string(c.AdminPassword))
	}
	if c := mustLoad(t, nil, map[string]string{"YAMUSI_ADMIN_PASSWORD": " spaced "}); string(c.AdminPassword) != " spaced " {
		t.Errorf("got %q", string(c.AdminPassword))
	}
	_, err := load(t, nil, map[string]string{"YAMUSI_ADMIN_PASSWORD": "hunter2", "YAMUSI_ADMIN_PASSWORD_FILE": file})
	if err == nil || !strings.Contains(err.Error(), "not both") || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("got %v", err)
	}
	if err := os.WriteFile(file, []byte("\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := load(t, nil, map[string]string{"YAMUSI_ADMIN_PASSWORD_FILE": file}); err == nil {
		t.Error("an empty password file must be refused, or the server would start open")
	}
}

func TestConfigNeverPrintsPassword(t *testing.T) {
	c := mustLoad(t, nil, map[string]string{"YAMUSI_ADMIN_PASSWORD": "hunter2"})
	var logs bytes.Buffer
	for _, format := range []string{LogText, LogJSON} {
		c.LogFormat = format
		c.NewLogger(&logs).Info("config", "cfg", c, "value", *c, "password", c.AdminPassword)
	}
	b, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	all := logs.String() + string(b) + fmt.Sprintf("%v %+v %#v %s %q", c, c, c, c.AdminPassword, c.AdminPassword)
	if strings.Contains(all, "hunter2") {
		t.Errorf("the password leaked: %s", all)
	}
}

func TestLoggerLevel(t *testing.T) {
	c := mustLoad(t, []string{"--log-level", "warn", "--log-format", "json"}, nil)
	var out bytes.Buffer
	log := c.NewLogger(&out)
	log.Info("quiet")
	log.Warn("heard")
	if s := out.String(); strings.Contains(s, "quiet") || !strings.HasPrefix(s, "{") || !strings.Contains(s, "heard") {
		t.Errorf("got %s", s)
	}
}

func TestCallerKeepsItsOwnFlagsAndArguments(t *testing.T) {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	verbose := fs.Bool("verbose", false, "")
	_, err := Load(fs, []string{"--verbose", "--log-level", "debug", "192.0.2.20"}, os.LookupEnv)
	if err != nil || !*verbose || fs.Arg(0) != "192.0.2.20" {
		t.Errorf("err %v, verbose %v, args %q", err, *verbose, fs.Args())
	}
}

func TestHelpCoversEveryOption(t *testing.T) {
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	var help bytes.Buffer
	fs.SetOutput(&help)
	if _, err := Load(fs, []string{"-h"}, os.LookupEnv); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("got %v", err)
	}
	seen := map[string]bool{}
	for _, o := range Options() {
		if !strings.HasPrefix(o.Env, "YAMUSI_") || o.Description == "" || seen[o.Env] {
			t.Errorf("bad or repeated option %+v", o)
		}
		seen[o.Env] = true
		if o.Flag != "" && (!strings.Contains(help.String(), "-"+o.Flag) || !strings.Contains(help.String(), o.Env)) {
			t.Errorf("help lacks %+v", o)
		}
	}
}
