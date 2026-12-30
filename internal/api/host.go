package api

import (
	"net"
	"net/netip"
	"slices"
	"strings"
)

const unknownHostProblem = "Yamusi doesn't know this address. Open its IP address instead, or set YAMUSI_ALLOWED_HOSTS."

// localSuffixes end names that only a home network or a private network can give out.
var localSuffixes = []string{
	".local", ".lan", ".home", ".home.arpa", ".internal", ".localdomain", ".ts.net",
}

// hostKnown reports whether a request's Host names this server in a way that another website can't
// arrange. A website can make its own name lead to an address in this network, and then counts as
// the same site to the browser. That is called DNS rebinding. Its requests still carry its name.
//
// It matters only while no password is set. With one, the browser keeps the login cookie from the
// other name.
func hostKnown(hostPort string, allowed []string) bool {
	host := hostPort
	if h, _, err := net.SplitHostPort(hostPort); err == nil {
		host = h
	}
	host = strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if host == "" {
		return false
	}
	return !strings.Contains(host, ".") || slices.Contains(allowed, host) ||
		slices.ContainsFunc(localSuffixes, func(suffix string) bool { return strings.HasSuffix(host, suffix) })
}
