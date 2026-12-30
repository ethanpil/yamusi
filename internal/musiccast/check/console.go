package check

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
)

// Answer is what somebody said about a question.
type Answer int

// Answers.
const (
	// Unanswered means that nobody is there.
	Unanswered Answer = iota
	Yes
	No
)

// console asks questions that the end of a context interrupts.
type console struct {
	out io.Writer

	mu sync.Mutex
	// asking is true while a question waits for a line.
	asking bool
	// lines has room for one line, so that read never waits.
	lines chan string
}

// newConsole starts to read at once. What somebody types before a question isn't an answer to it.
func newConsole(in io.Reader, out io.Writer) *console {
	c := &console{out: out, lines: make(chan string, 1)}
	go c.read(in)
	return c
}

// read hands over the first line after each question. A read from a terminal can't be interrupted, so this
// lives until the program ends.
func (c *console) read(in io.Reader) {
	defer close(c.lines)
	scanner := bufio.NewScanner(in)
	for scanner.Scan() {
		c.mu.Lock()
		if c.asking {
			c.asking = false
			c.lines <- scanner.Text()
		}
		c.mu.Unlock()
	}
}

// open makes the next line count.
func (c *console) open() {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.lines: // It came too late for the last question.
	default:
	}
	c.asking = true
}

func (c *console) ask(ctx context.Context, question string) (Answer, error) {
	for {
		c.open()
		fmt.Fprintf(c.out, "%s [y/n] ", question)
		select {
		case <-ctx.Done():
			fmt.Fprintln(c.out)
			return Unanswered, ctx.Err()
		case line, ok := <-c.lines:
			if !ok {
				fmt.Fprintln(c.out)
				return Unanswered, nil
			}
			switch strings.ToLower(strings.TrimSpace(line)) {
			case "y", "yes":
				return Yes, nil
			case "n", "no":
				return No, nil
			}
		}
	}
}
