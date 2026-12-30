package main

import (
	"errors"
	"flag"
	"fmt"

	"github.com/ethanpil/yamusi/internal/config"
)

// loadConfig reads the configuration for a command that takes no arguments besides flags.
func loadConfig(name string, e env, args []string) (*config.Config, error) {
	flags := flag.NewFlagSet("yamusi "+name, flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	cfg, err := config.Load(flags, args, e.lookupEnv)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return nil, err
	case err != nil:
		return nil, usageError{fmt.Errorf("check the configuration:\n%w", err)}
	case flags.NArg() > 0:
		return nil, usageError{fmt.Errorf("%s doesn't take the argument %q", name, flags.Arg(0))}
	}
	return cfg, nil
}

// parseFlags reads the flags of a command that doesn't use the server's configuration.
func parseFlags(e env, flags *flag.FlagSet, args []string) error {
	flags.SetOutput(e.stderr)
	switch err := flags.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		return err
	case err != nil:
		return usageError{err}
	default:
		return nil
	}
}
