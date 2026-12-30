package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/ethanpil/yamusi/internal/api"
)

// writeOpenAPI writes the document that the web app's types are generated from, to a file or to
// the standard output.
func writeOpenAPI(_ context.Context, e env, args []string) error {
	if len(args) > 1 {
		return usageError{errors.New("openapi takes one file name at most")}
	}
	document, err := api.Document(services{}.features()...)
	if err != nil {
		return err
	}
	if len(args) == 0 {
		_, err = e.stdout.Write(document)
		return err
	}
	if err := os.WriteFile(args[0], document, 0o644); err != nil {
		return fmt.Errorf("save the OpenAPI document: %w", err)
	}
	return nil
}
