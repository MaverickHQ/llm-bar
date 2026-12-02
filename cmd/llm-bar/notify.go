package main

import (
	"context"
	"flag"
	"fmt"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

var notifyCmd = command{"notify", []string{
	`notify --source <name> --key <k> "<text>"`,
	"Post one signal to a push source of the running serve, through the control socket.",
}, notify}

// notifyTimeout bounds the whole call, so a hook never hangs on a stuck serve.
const notifyTimeout = 5 * time.Second

// notify posts one signal to a push source through the control socket (R2.5,
// D12). It exits 0 when serve took it, 2 on a usage error, and 1 otherwise,
// including when serve isn't running: an agent's hook calls it, and a hook
// that exits 2 can block the agent.
func notify(c *cli, args []string) int {
	fs := flag.NewFlagSet("notify", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	source := fs.String("source", "", "the push source, by the app's name for it")
	key := fs.String("key", "", "the signal's key; a later notify with the same key replaces it")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *source == "" || *key == "" || fs.NArg() != 1 {
		fmt.Fprintln(c.stderr, `usage: llm-bar notify --source <name> --key <k> "<text>"`)
		return 2
	}
	path, err := ctl.Path()
	if err != nil {
		fmt.Fprintf(c.stderr, "llm-bar notify: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), notifyTimeout)
	defer cancel()
	reply, err := ctl.Call(ctx, path, ctl.Request{T: ctl.TypeNotify, Source: *source, Key: *key, Text: fs.Arg(0)})
	switch {
	case err != nil: // ctl.ErrNotRunning among them
		fmt.Fprintf(c.stderr, "llm-bar notify: %v\n", err)
		return 1
	case !reply.OK:
		fmt.Fprintf(c.stderr, "llm-bar notify: %s\n", reply.Error)
		return 1
	}
	return 0
}
