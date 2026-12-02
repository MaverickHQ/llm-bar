package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

// demo is lane demo's (phase 3, design §Lanes, D54): the paired bar on a
// made-up morning, through the running serve (R15).
var demoCmd = command{"demo", []string{
	"demo [--tour] [--end]",
	"Show the paired bar a made-up morning, through the running serve: no network, no TfL, no LLM spend. --tour steps through the screens until a tap; --end gives the bar back.",
}, runDemo}

// demoTimeout bounds demo's calls to serve, which builds the demo morning
// from the app's example before it answers, and may first finish an op: a
// brief may take 20 s (briefTimeout). If demo gives up, or is interrupted,
// first, serve doesn't start the demo (ctl.HungUp).
const demoTimeout = 30 * time.Second

// demoWatch is how often a running demo asks serve whether the demo still
// has the bar: it ends by itself after 10 minutes with no tap, or on
// another terminal's --end.
const demoWatch = 500 * time.Millisecond

// runDemo asks the running serve to put the demo morning on the bar
// (R15.1), with --tour its tour first (R15.2), then waits, as the owner
// watches it, until the demo ends: on Ctrl-C, which ends it, or when serve
// says it has ended (R15.3). --end ends it. It exits 0 then, 1 if serve
// won't show the demo or isn't running (R15.4), and 2 on a usage error.
func runDemo(c *cli, args []string) int {
	fs := flag.NewFlagSet("demo", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	tour := fs.Bool("tour", false, "step through the screens until a tap")
	end := fs.Bool("end", false, "end the demo, and give the bar back to the app")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 || *tour && *end {
		fmt.Fprintln(c.stderr, "usage: llm-bar demo [--tour] [--end]")
		return 2
	}
	path, err := ctl.Path()
	if err != nil {
		fmt.Fprintf(c.stderr, "llm-bar demo: %v\n", err)
		return 1
	}
	if *end {
		if err := demoCall(context.Background(), path, ctl.Request{T: ctl.TypeDemo, Demo: ctl.DemoEnd}); err != nil {
			fmt.Fprintf(c.stderr, "llm-bar demo: %v\n", err)
			return 1
		}
		fmt.Fprintln(c.stdout, "The demo has ended: the bar is the app's again.")
		return 0
	}
	// Ctrl-C, a kill, or the terminal closing (its hang-up) ends the demo;
	// otherwise it would keep the bar until 10 minutes with no tap.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := demoCall(ctx, path, ctl.Request{T: ctl.TypeDemo, Demo: ctl.DemoStart, Tour: *tour}); err != nil {
		switch {
		case ctx.Err() != nil:
			fmt.Fprintln(c.stderr, "llm-bar demo: stopped before serve showed the demo; the bar is the app's")
		case errors.Is(err, context.DeadlineExceeded):
			fmt.Fprintf(c.stderr, "llm-bar demo: llm-bar serve didn't show the demo within %v, so it won't; the bar is the app's. Try llm-bar demo again\n", demoTimeout)
		default:
			fmt.Fprintf(c.stderr, "llm-bar demo: %v\n", err)
		}
		return 1
	}
	if *tour {
		fmt.Fprintln(c.stdout, "The bar tours the demo morning's screens until a tap hands it over: nothing leaves this Mac, and nothing is spent. Ctrl-C ends the demo.")
	} else {
		fmt.Fprintln(c.stdout, "The bar shows the demo morning: nothing leaves this Mac, and nothing is spent. Ctrl-C ends the demo.")
	}
	switch demoWait(ctx, path) {
	case demoEnded:
		fmt.Fprintln(c.stdout, "The demo has ended: the bar is the app's again.")
		return 0
	case serveStopped:
		fmt.Fprintln(c.stdout, "llm-bar serve has stopped, and the demo with it.")
		return 0
	}
	// Ctrl-C: the demo ends, unless it has already.
	if err := demoCall(context.Background(), path, ctl.Request{T: ctl.TypeDemo, Demo: ctl.DemoEnd}); err != nil && !errors.Is(err, ctl.ErrNotRunning) {
		fmt.Fprintf(c.stderr, "llm-bar demo: %v\n", err)
	}
	fmt.Fprintln(c.stdout, "The demo has ended: the bar is the app's again.")
	return 0
}

// errNoServe is demo's error when serve isn't running: it says how to start
// it (R15.4).
var errNoServe = fmt.Errorf("%w: start it with llm-bar serve, or turn on run at login on the setup page (llm-bar setup), then llm-bar demo again", ctl.ErrNotRunning)

// demoCall sends req, a demo request, to the running serve, and is why it
// wasn't done, if it wasn't.
func demoCall(ctx context.Context, path string, req ctl.Request) error {
	ctx, cancel := context.WithTimeout(ctx, demoTimeout)
	defer cancel()
	reply, err := ctl.Call(ctx, path, req)
	switch {
	case errors.Is(err, ctl.ErrNotRunning):
		return errNoServe
	case err != nil:
		return err
	case !reply.OK:
		return errors.New(reply.Error)
	}
	return nil
}

// How a demo's wait ended: interrupted (Ctrl-C), the demo ended in serve,
// or serve stopped.
const (
	interrupted = iota
	demoEnded
	serveStopped
)

// demoWait waits until ctx ends, or serve says the demo no longer has the
// bar, or stops, and says which.
func demoWait(ctx context.Context, path string) int {
	t := time.NewTicker(demoWatch)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return interrupted
		case <-t.C:
		}
		reply, err := ctl.Call(ctx, path, ctl.Request{T: ctl.TypeStatus})
		switch {
		case ctx.Err() != nil:
			return interrupted
		case errors.Is(err, ctl.ErrNotRunning):
			return serveStopped
		case err == nil && reply.Status != nil && !reply.Status.Demo:
			return demoEnded
		}
	}
}
