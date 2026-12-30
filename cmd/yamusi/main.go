// Command yamusi is a MusicCast server and controller.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
)

// version is set by the linker. See the Makefile.
var version = "dev"

// Exit codes.
const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2
)

// env is what a command may use of its surroundings. Tests replace it.
type env struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	lookupEnv      func(string) (string, bool)
}

// command is one subcommand. To add one, write its run function and list it in commands.
type command struct {
	name    string
	summary string
	// hidden commands are for building yamusi, and are left out of the help.
	hidden bool
	// run returns a usageError for wrong arguments and flag.ErrHelp after printing help.
	run func(ctx context.Context, e env, args []string) error
}

func commands() []command {
	return []command{
		{name: "serve", summary: "Run the server (default)", run: serve},
		{name: "check", summary: "Test your receivers and print a report", run: checkReceivers},
		{name: "simulate", summary: "Run fake receivers to try yamusi with", run: simulate},
		{name: "reset-password", summary: "Remove a forgotten admin password", run: resetPassword},
		{name: "healthcheck", summary: "Ask the running server whether it works", run: healthcheck},
		{name: "version", summary: "Print the version", run: printVersion},
		{name: "openapi", summary: "Write the OpenAPI document", hidden: true, run: writeOpenAPI},
	}
}

// usageError is a mistake on the command line or in the configuration.
type usageError struct{ error }

func (e usageError) Unwrap() error { return e.error }

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	// After the first signal, a second one ends yamusi at once.
	context.AfterFunc(ctx, stop)
	os.Exit(run(ctx, env{os.Stdin, os.Stdout, os.Stderr, os.LookupEnv}, os.Args[1:]))
}

// run picks the command, runs it, and returns the exit code.
func run(ctx context.Context, e env, args []string) int {
	name := "serve"
	if len(args) > 0 {
		switch first := args[0]; {
		case first == "help" || first == "-h" || first == "-help" || first == "--help":
			printHelp(e.stdout)
			return exitOK
		case !strings.HasPrefix(first, "-"):
			name, args = first, args[1:]
		}
	}
	for _, c := range commands() {
		if c.name == name {
			return exitCode(e, c.run(ctx, e, args))
		}
	}
	fmt.Fprintf(e.stderr, "yamusi: unknown command %q. Run \"yamusi help\" for a list.\n", name)
	return exitUsage
}

func exitCode(e env, err error) int {
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	fmt.Fprintf(e.stderr, "yamusi: %v\n", err)
	if _, ok := errors.AsType[usageError](err); ok {
		return exitUsage
	}
	return exitFailed
}

func printHelp(w io.Writer) {
	fmt.Fprint(w, "Usage: yamusi [command] [flags]\n\nCommands:\n")
	for _, c := range commands() {
		if !c.hidden {
			fmt.Fprintf(w, "  %-15s %s\n", c.name, c.summary)
		}
	}
	fmt.Fprint(w, "\nRun \"yamusi <command> -h\" for its flags and environment variables.\n")
}

func printVersion(_ context.Context, e env, args []string) error {
	if len(args) > 0 {
		return usageError{errors.New("version takes no arguments")}
	}
	_, err := fmt.Fprintf(e.stdout, "yamusi %s (%s, %s/%s)\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
	return err
}
