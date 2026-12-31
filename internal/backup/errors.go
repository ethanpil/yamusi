package backup

import (
	"fmt"
	"time"

	"github.com/ethanpil/yamusi/internal/store"
)

// Damaged returns the error for a file that yamusi can't have written like this. The detail is for the log.
func Damaged(detail string) error {
	return &damagedError{detail}
}

// CheckTimes returns an error for times that yamusi can't have written. JSON has no years after 9999, so with such a time,
// there could be no other backup and no restore anymore.
func CheckTimes(times ...time.Time) error {
	for _, t := range times {
		if year := t.UTC().Year(); year < 1970 || year > 9999 {
			return Damaged("wrong time")
		}
	}
	return nil
}

type damagedError struct{ detail string }

func (e *damagedError) Error() string {
	return fmt.Sprintf("%v: this backup is damaged. Choose another file", store.ErrInvalid)
}

func (e *damagedError) Unwrap() error { return store.ErrInvalid }
