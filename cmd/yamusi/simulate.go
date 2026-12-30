package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/ethanpil/yamusi/internal/musiccast/sim"
)

// simulatedPort is the port of the first fake receiver. The others follow.
const simulatedPort = 8481

var simulatedModels = []string{sim.RXA6A, sim.RXS602}

// simulate runs fake receivers until ctx ends.
func simulate(ctx context.Context, e env, args []string) error {
	receivers, err := startSimulation(e, args)
	if err != nil {
		return err
	}
	defer func() {
		for _, r := range receivers {
			r.Close()
		}
	}()
	addresses := make([]string, len(receivers))
	for i, r := range receivers {
		addresses[i] = r.Addr()
		fmt.Fprintf(e.stdout, "%-8s %s\n", strings.ToUpper(simulatedModels[i]), r.Addr())
	}
	fmt.Fprintf(e.stdout, "\nYAMUSI_RECEIVERS=%s\n\nPress Ctrl+C to stop.\n", strings.Join(addresses, ","))
	<-ctx.Done()
	return nil
}

func startSimulation(e env, args []string) ([]*sim.Receiver, error) {
	var options sim.Options
	flags := flag.NewFlagSet("yamusi simulate", flag.ContinueOnError)
	addr := flags.String("addr", "127.0.0.1", "IP `address` of the receivers. If it starts with 127, the second one uses the next address on Linux")
	port := flags.Uint("port", simulatedPort, "`Port` of the first receiver. The second uses the next one")
	flags.Float64Var(&options.Speed, "speed", 1, "How many `times` faster music and sleep timers run")
	flags.DurationVar(&options.PowerOnDelay, "power-on-delay", 2*time.Second, "`Time` that zones need to turn on")
	flags.DurationVar(&options.StartDelay, "start-delay", time.Second, "`Time` that music needs to start")
	flags.DurationVar(&options.BuildDelay, "link-delay", 3*time.Second, "`Time` that linking takes")
	flags.DurationVar(&options.Quirks.Delay, "answer-delay", 0, "`Time` before every answer")
	flags.BoolVar(&options.Quirks.DropEvents, "drop-events", false, "Lose all events")
	flags.BoolVar(&options.Quirks.RefusePause, "refuse-pause", false, "Refuse to pause music from yamusi")
	flags.BoolVar(&options.Quirks.RestartOnResume, "restart-on-resume", false, "Start music from yamusi again after a pause")
	flags.BoolVar(&options.Quirks.IgnoreSeek, "ignore-seek", false, "Accept to seek, but go on at the same place")
	flags.IntVar(&options.Quirks.DropNext, "drop-next", 0, "Stop instead of playing the next song, this many `times`. -1 means always")
	flags.IntVar(&options.Quirks.FailLinks, "fail-links", 0, "Fail to link this many `times`. -1 means always")
	flags.IntVar(&options.Quirks.IgnorePlay, "ignore-play", 0, "Accept a song but play nothing, this many `times`. -1 means always")
	flags.IntVar(&options.Quirks.HideLeader, "hide-leader", 0, "Say \"none\" instead of the role of a leader, this many `times`. -1 means always")
	flags.BoolVar(&options.Quirks.UnlinkOnInputChange, "unlink-on-input", false, "End a link when the leader changes its input")
	if err := parseFlags(e, flags, args); err != nil {
		return nil, err
	}
	ip, err := netip.ParseAddr(*addr)
	last := *port + uint(len(simulatedModels)) - 1
	switch {
	case flags.NArg() > 0:
		return nil, usageError{fmt.Errorf("simulate doesn't take the argument %q", flags.Arg(0))}
	case err != nil || !ip.Is4() || ip.IsUnspecified():
		return nil, usageError{errors.New("--addr must be an IPv4 address of this computer, such as 127.0.0.1")}
	case *port == 0 || last > 65535:
		return nil, usageError{errors.New("--port must be from 1 to 65534")}
	case !(options.Speed > 0) || options.Speed > 1000:
		return nil, usageError{errors.New("--speed must be more than 0 and at most 1000")}
	case min(options.PowerOnDelay, options.StartDelay, options.BuildDelay, options.Quirks.Delay) < 0:
		return nil, usageError{errors.New("a delay can't be negative")}
	}
	var receivers []*sim.Receiver
	for i, model := range simulatedModels {
		options.Fixture = model
		options.Addr = net.JoinHostPort(ip.String(), strconv.FormatUint(uint64(*port)+uint64(i), 10))
		if ip.IsLoopback() && runtime.GOOS == "linux" {
			ip = ip.Next() // Linked receivers need different addresses, and Linux has all of 127.0.0.0/8.
		}
		r, err := sim.New(options)
		if err != nil {
			for _, running := range receivers {
				running.Close()
			}
			return nil, err
		}
		receivers = append(receivers, r)
	}
	return receivers, nil
}
