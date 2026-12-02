package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

// ask is lane e2e's (task 14.6).
var askCmd = command{"ask", []string{
	`ask "<question>"`,
	"Ask the running serve a question; the answer goes to the pager and to stdout.",
}, runAsk}

// askTimeout bounds the whole question: the model's turns and up to four
// tool calls (R7.1).
const askTimeout = 60 * time.Second

// runAsk asks the running serve a question through the control socket
// (R7.1, R11.5, D12), and prints the answer's lines. It exits 0 with an
// answer, 2 on a usage error or when serve isn't running, and 1 otherwise.
func runAsk(c *cli, args []string) int {
	fs := flag.NewFlagSet("ask", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 || fs.Arg(0) == "" {
		fmt.Fprintln(c.stderr, `usage: llm-bar ask "<question>"`)
		return 2
	}
	path, err := ctl.Path()
	if err != nil {
		fmt.Fprintf(c.stderr, "llm-bar ask: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), askTimeout)
	defer cancel()
	reply, err := ctl.Call(ctx, path, ctl.Request{T: ctl.TypeAsk, Question: fs.Arg(0)})
	switch {
	case errors.Is(err, ctl.ErrNotRunning): // decision 21
		fmt.Fprintln(c.stderr, err)
		return 2
	case err != nil:
		fmt.Fprintf(c.stderr, "llm-bar ask: %v\n", err)
		return 1
	case !reply.OK:
		fmt.Fprintf(c.stderr, "llm-bar ask: %s\n", reply.Error)
		return 1
	}
	for _, line := range reply.Lines {
		fmt.Fprintln(c.stdout, line)
	}
	return 0
}
