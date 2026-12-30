package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/ethanpil/yamusi/internal/api"
	"github.com/ethanpil/yamusi/internal/store"
)

const resetHelp = `Usage: yamusi reset-password [flags]

Removes the admin password if you forgot it, and signs out all browsers. If
YAMUSI_ADMIN_PASSWORD is set, that becomes the password instead. API tokens
stay valid. The server can keep running.

Run this as the user that runs the server, and with the same settings. In
Docker: docker exec yamusi yamusi reset-password

The flags and environment variables are those of the server. Only the data
directory and the admin password matter here:

`

// resetPassword lets someone in who forgot the password. Whoever can write to the data directory can do that anyway.
func resetPassword(ctx context.Context, e env, args []string) error {
	cfg, err := loadConfigWithHelp("reset-password", resetHelp, e, args)
	if err != nil {
		return err
	}
	path := filepath.Join(cfg.DataDir, store.FileName)
	// Otherwise, store.Open would make an empty database at a wrong place.
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("there is no yamusi database in %s. Set --data-dir to the server's", cfg.DataDir)
	} else if err != nil {
		return fmt.Errorf("find the database: %w", err)
	}
	db, err := store.Open(ctx, path, store.WithLog(slog.New(slog.NewTextHandler(e.stderr, nil))))
	if err != nil {
		return err
	}
	if err := errors.Join(api.ResetPassword(ctx, db, string(cfg.AdminPassword)), db.Close()); err != nil {
		return err
	}
	text := "The password is removed, and all browsers are signed out.\n" +
		"Now everyone on your network can use yamusi. Set a new password in the settings.\n"
	if cfg.AdminPassword != "" {
		text = "The password is now the one in YAMUSI_ADMIN_PASSWORD. All browsers are signed out.\n"
	}
	_, err = fmt.Fprint(e.stdout, text+"API tokens stay valid. Delete those that you don't know.\n")
	return err
}
