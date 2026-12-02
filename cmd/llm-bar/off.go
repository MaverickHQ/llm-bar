package main

import (
	"flag"
	"fmt"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

// off is lane sessions' (phase 2's task 4.2).
var offCmd = command{"off", []string{
	"off",
	"End the running session: sources stop polling and the bar shows the off card.",
}, runOff}

// runOff ends the running serve's session, if one is running (phase 2's
// R1.2). It exits 0 when no session runs any more; 2 on a usage error, when
// serve refuses or when it isn't running; and 1 otherwise.
func runOff(c *cli, args []string) int {
	fs := flag.NewFlagSet("off", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(c.stderr, "usage: llm-bar off")
		return 2
	}
	return sessionCall(c, "off", ctl.Request{T: ctl.TypeOff})
}
