package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// replay is lane e2e's (task 14.8).
var replayCmd = command{"replay", []string{
	"replay <dir> [--clock <RFC3339>]",
	"Replay a recording made by serve --record, with the fake LLM, and write its card stream.",
}, runReplay}

// recorded is one line of a recording's events: an event, and the clock's
// time when serve fed it (core/pipeline's Record).
type recorded struct {
	At time.Time `json:"at"`
	pipeline.Event
}

// runReplay feeds a recording's events, in order, to the app the recording
// holds, as serve built it, with the fake LLM's recorded scripts, on a clock
// that reads each event's recorded time. It writes the card stream to
// stdout, one protocol line per card or clear, so that two replays of one
// recording write the same bytes (R4.7, R11.1). --clock is what the clock
// reads before the first event.
//
// A recording made without the fake LLM has no scripts: its ops fall back
// to their templates, the same way each time. An event the pipeline can't
// take is reported on stderr and skipped, as serve does.
func runReplay(c *cli, args []string) int {
	fset := flag.NewFlagSet("replay", flag.ContinueOnError)
	fset.SetOutput(c.stderr)
	clockAt := fset.String("clock", "", "what the clock reads before the first event, an RFC 3339 `time`")
	var dir string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		dir, args = args[0], args[1:]
	}
	if err := fset.Parse(args); err != nil {
		return 2
	}
	if dir == "" && fset.NArg() == 1 {
		dir = fset.Arg(0)
	} else if fset.NArg() > 0 {
		dir = ""
	}
	if dir == "" {
		fmt.Fprintln(c.stderr, "usage: llm-bar replay <dir> [--clock <RFC3339>]")
		return 2
	}
	var start time.Time
	if *clockAt != "" {
		var err error
		if start, err = time.Parse(time.RFC3339, *clockAt); err != nil {
			fmt.Fprintf(c.stderr, "llm-bar replay: --clock: %v\n", err)
			return 2
		}
	}
	if err := replay(c, dir, &replayClock{at: start}); err != nil {
		fmt.Fprintf(c.stderr, "llm-bar replay: %v\n", err)
		return 1
	}
	return 0
}

// A replayClock is replay's time: fixed, it reads what it was last set to,
// each recorded event's time in turn.
type replayClock struct{ at time.Time }

func (c *replayClock) Now() time.Time { return c.at }

// After is the real timer. No source runs in a replay, so nothing waits on
// it: it's here because brief's schedule source is built with the app.
func (c *replayClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

func replay(c *cli, dir string, clk *replayClock) error {
	profile := filepath.Join(dir, recordProfile)
	if _, err := os.Stat(profile); errors.Is(err, fs.ErrNotExist) {
		profile = ""
	}
	var scripts []string
	for i := 0; ; i++ {
		s := filepath.Join(dir, recordScript(i))
		if _, err := os.Stat(s); err != nil {
			break
		}
		scripts = append(scripts, s)
	}
	if len(scripts) == 0 {
		scripts = []string{noLLM} // never the real API (lane e2e's bug 2)
	}
	b, errOut, err := buildApp(c.stderr, filepath.Join(dir, recordApp), profile, "", scripts, clk, func() protocol.Caps { return protocol.Caps{} })
	if err != nil {
		return err
	}
	p, err := pipeline.New(b.pa, clk)
	if err != nil {
		return err
	}
	f, err := os.Open(filepath.Join(dir, recordEvents))
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for n := 1; sc.Scan(); n++ {
		var rec recorded
		if err := pipeline.UnmarshalRecord(sc.Bytes(), &rec); err != nil {
			return fmt.Errorf("%s:%d: %w", recordEvents, n, err)
		}
		pipeline.SourceTypes(&rec.Event) // the sources' own types, not JSON's (17.4j)
		clk.at = rec.At
		outs, err := p.Feed(context.Background(), rec.Event)
		if err != nil {
			fmt.Fprintf(errOut, "llm-bar replay: %s:%d: %v\n", recordEvents, n, err)
		}
		if err := pipeline.WriteStream(c.stdout, outs); err != nil {
			return err
		}
	}
	return sc.Err()
}
