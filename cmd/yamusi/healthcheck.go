package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"time"

	"github.com/ethanpil/yamusi/internal/api"
)

const healthTimeout = 4 * time.Second

// healthcheck asks the server on this machine whether it works. It reads the same configuration
// as serve, so containers need no extra settings and no curl.
func healthcheck(ctx context.Context, e env, args []string) error {
	cfg, err := loadConfig("healthcheck", e, args)
	if err != nil {
		return err
	}
	address, err := localAddress(cfg.HTTPAddr)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+address+api.HealthPath, nil)
	if err != nil {
		return err
	}
	// A transport of its own ignores proxy settings, which are not meant for this machine.
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	response, err := client.Do(request)
	if err != nil {
		return fmt.Errorf("reach yamusi: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("yamusi isn't healthy: it answered %s", response.Status)
	}
	_, err = fmt.Fprintln(e.stdout, "ok")
	return err
}

// localAddress turns a listen address into one to connect to.
func localAddress(listen string) (string, error) {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return "", fmt.Errorf("read the HTTP address: %w", err)
	}
	addr, err := netip.ParseAddr(host)
	switch {
	case host == "" || (err == nil && addr.IsUnspecified() && addr.Is4()):
		host = "127.0.0.1"
	case err == nil && addr.IsUnspecified():
		host = "::1"
	}
	return net.JoinHostPort(host, port), nil
}
