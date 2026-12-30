package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"strings"

	"github.com/ethanpil/yamusi/internal/musiccast/check"
)

// checkReceivers tests real receivers at the person's home.
func checkReceivers(ctx context.Context, e env, args []string) error {
	options := check.Options{Version: version, In: e.stdin, Out: e.stdout, Log: slog.New(slog.DiscardHandler)}
	flags := flag.NewFlagSet("yamusi check", flag.ContinueOnError)
	flags.Func("host", "Receiver `address`. Repeat it for more. Searches the network if not given", func(v string) error {
		for host := range strings.SplitSeq(v, ",") {
			if host = strings.TrimSpace(host); host != "" {
				options.Hosts = append(options.Hosts, host)
			}
		}
		return nil
	})
	flags.StringVar(&options.File, "file", "", "Music `file` to play instead of beeps, at least a minute long")
	flags.StringVar(&options.Listen, "listen", check.DefaultListen, "`Address` that receivers fetch music from, as [host]:port")
	flags.IntVar(&options.EventPort, "event-port", check.DefaultEventPort, "UDP `port` for receiver events")
	flags.IntVar(&options.Volume, "volume", check.DefaultVolume, fmt.Sprintf("Volume in `percent`, up to %d", check.MaxVolume))
	flags.BoolVar(&options.Yes, "yes", false, "Run without questions, and skip what somebody must hear")
	flags.BoolVar(&options.Verbose, "verbose", false, "Show names, addresses, device IDs, and whole errors. Don't publish that report")
	if err := parseFlags(e, flags, args); err != nil {
		return err
	}
	switch {
	case flags.NArg() > 0:
		return usageError{fmt.Errorf("check doesn't take the argument %q. Name receivers with --host", flags.Arg(0))}
	case options.Volume < 1 || options.Volume > check.MaxVolume:
		return usageError{fmt.Errorf("--volume must be from 1 to %d", check.MaxVolume)}
	case options.EventPort < 1 || options.EventPort > 65535:
		return usageError{fmt.Errorf("--event-port must be from 1 to 65535")}
	}
	if options.Verbose {
		options.Log = slog.New(slog.NewTextHandler(e.stderr, &slog.HandlerOptions{Level: slog.LevelDebug}))
	}
	return check.Run(ctx, options)
}
