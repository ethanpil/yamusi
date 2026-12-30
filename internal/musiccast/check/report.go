package check

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/ethanpil/yamusi/internal/musiccast/upnp"
	"github.com/ethanpil/yamusi/internal/musiccast/yxc"
)

type outcome string

const (
	passed  outcome = "pass"
	failed  outcome = "fail"
	skipped outcome = "skipped"
)

// word is the outcome for programs.
func (o outcome) word() string {
	return map[outcome]string{passed: "passed", failed: "failed", skipped: "skipped"}[o]
}

type result struct {
	// subject is the receiver, or the receivers.
	subject string
	name    string
	outcome outcome
	detail  string
}

type report struct {
	version   string
	receivers []string
	results   []result
	// untested counts the receivers that were left out.
	untested int
}

func (r *report) count(o outcome) int {
	n := 0
	for _, result := range r.results {
		if result.outcome == o {
			n++
		}
	}
	return n
}

func (r *report) write(w io.Writer) {
	fmt.Fprintf(w, "--- yamusi check, version %s ---\n", r.version)
	for _, receiver := range r.receivers {
		fmt.Fprintf(w, "%s\n", receiver)
	}
	for _, subject := range r.subjects() {
		fmt.Fprintf(w, "\n%s\n", subject)
		for _, result := range r.results {
			if result.subject == subject {
				result.write(w)
			}
		}
	}
	fmt.Fprintf(w, "\n%d passed, %d failed, %d skipped\n", r.count(passed), r.count(failed), r.count(skipped))
}

// subjects returns the headings in the order in which they first came up.
func (r *report) subjects() []string {
	var out []string
	for _, result := range r.results {
		if !slices.Contains(out, result.subject) {
			out = append(out, result.subject)
		}
	}
	return out
}

func (r result) write(w io.Writer) {
	fmt.Fprintf(w, "  %-8s %s", r.outcome, r.name)
	if r.detail != "" {
		fmt.Fprintf(w, ": %s", r.detail)
	}
	fmt.Fprintln(w)
}

// problem is something that went wrong, in words that are safe to publish. The cause isn't: errors of
// the network hold addresses.
type problem struct {
	text  string
	cause error
}

func (p problem) Error() string {
	if p.cause == nil {
		return p.text
	}
	return p.text + ": " + p.cause.Error()
}

func (p problem) Unwrap() error { return p.cause }

// during says what was tried when err happened.
func during(text string, err error) error {
	if err == nil {
		return nil
	}
	return problem{text, err}
}

// skipError says why a test can't run.
type skipError string

func (e skipError) Error() string { return string(e) }

// explain describes an error. Without Verbose, it leaves out whatever could identify the home.
func (c *checker) explain(err error) string {
	if c.options.Verbose {
		return err.Error()
	}
	switch err := err.(type) { //nolint:errorlint // It goes through the chain itself, one step at a time.
	case problem:
		if err.cause == nil {
			return err.text
		}
		return err.text + ": " + c.explain(err.cause)
	case skipError:
		return err.Error()
	}
	if code := yxc.ErrorCode(err); code != 0 {
		return (&yxc.CodeError{Code: code}).Error()
	}
	if code := upnp.ErrorCode(err); code != 0 {
		return (&upnp.ActionError{Code: code}).Error()
	}
	for _, known := range []error{yxc.ErrUnreachable, yxc.ErrBadAnswer, upnp.ErrNoTransport, errTooLong} {
		if errors.Is(err, known) {
			return known.Error()
		}
	}
	return "unexpected problem. " + cmp.Or(c.words.Details, commandWords.Details)
}
