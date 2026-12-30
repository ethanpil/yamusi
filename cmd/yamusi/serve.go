package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/ethanpil/yamusi/internal/config"
)

// shutdownTimeout is how long running requests get to finish. It must stay below the 10 seconds
// that Docker waits before it kills a container.
const shutdownTimeout = 7 * time.Second

// serve runs the server until ctx ends.
func serve(ctx context.Context, e env, args []string) (err error) {
	cfg, err := loadConfig("serve", e, args)
	if err != nil {
		return err
	}
	log := cfg.NewLogger(e.stderr)
	log.Info("starting yamusi", "version", version, "data", cfg.DataDir)

	a, err := newApp(ctx, cfg, log)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, a.close()) }()

	listeners, err := listen(cfg, log)
	if err != nil {
		return err
	}
	return runServer(ctx, a, listeners, log)
}

// listen opens the HTTP address and, if configured, the HTTPS address.
func listen(cfg *config.Config, log *slog.Logger) ([]net.Listener, error) {
	var certs *config.CertReloader
	if cfg.HTTPS() {
		var err error
		if certs, err = config.NewCertReloader(cfg.TLSCert, cfg.TLSKey, log); err != nil {
			return nil, err
		}
	}
	plain, err := net.Listen("tcp", cfg.HTTPAddr) //nolint:noctx // Opening a local port doesn't wait.
	if err != nil {
		return nil, fmt.Errorf("open the HTTP address: %w", err)
	}
	log.Info("listening", "url", "http://"+plain.Addr().String())
	if certs == nil {
		return []net.Listener{plain}, nil
	}
	secure, err := net.Listen("tcp", cfg.HTTPSAddr) //nolint:noctx // Opening a local port doesn't wait.
	if err != nil {
		return nil, errors.Join(fmt.Errorf("open the HTTPS address: %w", err), plain.Close())
	}
	log.Info("listening", "url", "https://"+secure.Addr().String())
	tlsConfig := certs.TLSConfig()
	tlsConfig.NextProtos = []string{"h2", "http/1.1"}
	return []net.Listener{plain, tls.NewListener(secure, tlsConfig)}, nil
}

// runServer serves on all listeners until ctx ends or one of them fails, then shuts down in order:
// background jobs first, which also ends the live update streams, then open requests.
func runServer(ctx context.Context, a *app, listeners []net.Listener, log *slog.Logger) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	// The system may have chosen the port.
	a.media.SetHTTPAddr(listeners[0].Addr().String())
	wait := a.start(ctx)

	server := newHTTPServer(a.handler, log)
	failures := make(chan error, len(listeners))
	for _, l := range listeners {
		go func() { failures <- server.Serve(l) }()
	}

	var failure error
	select {
	case <-ctx.Done():
		log.Info("stopping")
	case err := <-failures:
		failure = fmt.Errorf("serve HTTP: %w", err)
	}
	stop()

	// ctx has ended already, so the time to finish needs a context of its own.
	grace, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := server.Shutdown(grace); err != nil {
		// Normal when a receiver is still fetching music.
		log.Debug("closing connections that are still busy", "error", err)
		_ = server.Close() // The listeners are closed already, and nothing else can fail usefully.
	}
	wait()
	return failure
}

// newHTTPServer limits how long clients may take to send headers or stay idle. It has no overall
// read or write timeout, because live updates and music streams run for hours. The API limits
// request bodies itself.
func newHTTPServer(handler http.Handler, log *slog.Logger) *http.Server {
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    64 << 10,
		// Mostly browsers that reject a self-signed certificate.
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelDebug),
	}
}
