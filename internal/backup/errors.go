package backup

import (
	"fmt"

	"github.com/ethanpil/yamusi/internal/store"
)

// Damaged returns the error for a file that yamusi can't have written like this. The detail is for the log.
func Damaged(detail string) error {
	return &damagedError{detail}
}

type damagedError struct{ detail string }

func (e *damagedError) Error() string {
	return fmt.Sprintf("%v: this backup is damaged. Choose another file", store.ErrInvalid)
}

func (e *damagedError) Unwrap() error { return store.ErrInvalid }
