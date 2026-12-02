package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

// on is lane sessions' (phase 2's task 4.2).
var onCmd = command{"on", []string{
	"on [--for <duration>]",
	"Start a session, of the app's session.default unless --for says; never longer than session.max.",
}, runOn}

// sessionTimeout bounds on's and off's calls: serve answers from memory.
const sessionTimeout = 5 * time.Second

// runOn starts a session in the running serve (phase 2's R1.2). It exits 0
// when the session has started; 2 on a usage error, when serve refuses the
// session (such as one longer than session.max) or when serve isn't
// running; and 1 otherwise.
func runOn(c *cli, args []string) int {
	fs := flag.NewFlagSet("on", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	length := fs.String("for", "", "the session's `duration`, such as 90m; the app's session.default if not given")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(c.stderr, "usage: llm-bar on [--for <duration>]")
		return 2
	}
	if *length != "" {
		if d, err := time.ParseDuration(*length); err != nil || d <= 0 {
			fmt.Fprintf(c.stderr, "llm-bar on: --for: want a duration such as 90m, got %q\n", *length)
			return 2
		}
	}
	return sessionCall(c, "on", ctl.Request{T: ctl.TypeOn, For: *length})
}

// sessionCall sends req, on's or off's, to the running serve, and gives the
// command's exit code: 0 if serve did it, 2 if it refused or isn't running,
// and 1 otherwise.
func sessionCall(c *cli, name string, req ctl.Request) int {
	path, err := ctl.Path()
	if err != nil {
		fmt.Fprintf(c.stderr, "llm-bar %s: %v\n", name, err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), sessionTimeout)
	defer cancel()
	reply, err := ctl.Call(ctx, path, req)
	switch {
	case errors.Is(err, ctl.ErrNotRunning):
		fmt.Fprintln(c.stderr, err)
		return 2
	case err != nil:
		fmt.Fprintf(c.stderr, "llm-bar %s: %v\n", name, err)
		return 1
	case !reply.OK:
		fmt.Fprintf(c.stderr, "llm-bar %s: %s\n", name, reply.Error)
		return 2
	}
	return 0
}
