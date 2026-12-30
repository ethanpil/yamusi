package check

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
)

type answer int

const (
	// unanswered means that nobody is there.
	unanswered answer = iota
	yes
	no
)

// console asks questions that the end of a context interrupts.
type console struct {
	in    io.Reader
	out   io.Writer
	once  sync.Once
	lines chan string
}

func newConsole(in io.Reader, out io.Writer) *console {
	return &console{in: in, out: out, lines: make(chan string)}
}

// read hands over the input line by line. A read from a terminal can't be interrupted, so this lives
// until the program ends.
func (c *console) read() {
	defer close(c.lines)
	scanner := bufio.NewScanner(c.in)
	for scanner.Scan() {
		c.lines <- scanner.Text()
	}
}

func (c *console) ask(ctx context.Context, question string) (answer, error) {
	c.once.Do(func() { go c.read() })
	for {
		fmt.Fprintf(c.out, "%s [y/n] ", question)
		select {
		case <-ctx.Done():
			fmt.Fprintln(c.out)
			return unanswered, ctx.Err()
		case line, ok := <-c.lines:
			if !ok {
				fmt.Fprintln(c.out)
				return unanswered, nil
			}
			switch strings.ToLower(strings.TrimSpace(line)) {
			case "y", "yes":
				return yes, nil
			case "n", "no":
				return no, nil
			}
		}
	}
}
