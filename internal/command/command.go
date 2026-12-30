// Package command starts external programs. Everything that yamusi starts goes through it, because
// a program normally inherits all environment variables, and yamusi's can include the password.
package command

import (
	"context"
	"os"
	"os/exec"
	"strings"
)

// New is like exec.CommandContext, but the program doesn't see yamusi's own variables. To give it
// more variables, append them to Env.
func New(ctx context.Context, program string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = cleanEnvironment(os.Environ())
	return cmd
}

// cleanEnvironment removes yamusi's own variables, which can hold the password, and the proxy
// variables, which would send FFmpeg somewhere else than the rest of the program.
func cleanEnvironment(all []string) []string {
	out := []string{} // Never nil, which would mean the whole environment.
	for _, variable := range all {
		name, _, _ := strings.Cut(variable, "=")
		name = strings.ToUpper(name)
		if strings.HasPrefix(name, "YAMUSI_") || strings.HasSuffix(name, "_PROXY") {
			continue
		}
		out = append(out, variable)
	}
	return out
}
