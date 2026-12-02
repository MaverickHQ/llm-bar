package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"text/tabwriter"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

// status is lane e2e's (task 14.7).
var statusCmd = command{"status", []string{
	"status [--json]",
	"Show the running serve's sources, LLM budget state, devices and spend.",
}, runStatus}

// statusTimeout bounds the call: status is answered from serve's memory.
const statusTimeout = 5 * time.Second

// runStatus prints the running serve's health (R2.6, R8.4, N5, design
// §Operations): as JSON with --json, or else as tables. It exits 0 with a
// report, 2 on a usage error or when serve isn't running, and 1 otherwise.
func runStatus(c *cli, args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	asJSON := fs.Bool("json", false, "print the report as one JSON object")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintln(c.stderr, "usage: llm-bar status [--json]")
		return 2
	}
	path, err := ctl.Path()
	if err != nil {
		fmt.Fprintf(c.stderr, "llm-bar status: %v\n", err)
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), statusTimeout)
	defer cancel()
	reply, err := ctl.Call(ctx, path, ctl.Request{T: ctl.TypeStatus})
	switch {
	case errors.Is(err, ctl.ErrNotRunning):
		fmt.Fprintln(c.stderr, err)
		return 2
	case err != nil:
		fmt.Fprintf(c.stderr, "llm-bar status: %v\n", err)
		return 1
	case !reply.OK || reply.Status == nil:
		fmt.Fprintf(c.stderr, "llm-bar status: %s\n", reply.Error)
		return 1
	}
	st := reply.Status
	if *asJSON {
		b, err := json.Marshal(st)
		if err != nil {
			fmt.Fprintf(c.stderr, "llm-bar status: %v\n", err)
			return 1
		}
		fmt.Fprintln(c.stdout, string(b))
		return 0
	}
	w := tabwriter.NewWriter(c.stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "SOURCE\tOK\tAGE\tLAST SUCCESS\tERROR")
	for _, s := range st.Sources {
		last := "never"
		if !s.LastSuccess.IsZero() {
			last = s.LastSuccess.Format(time.RFC3339)
		}
		ok := fmt.Sprint(s.OK)
		if s.Stale {
			ok = "stale" // its last success is over twice its interval old (R2.6)
		}
		fmt.Fprintf(w, "%s\t%s\t%ds\t%s\t%s\n", s.Name, ok, s.AgeS, last, s.Error)
	}
	fmt.Fprintf(w, "\nLLM\t%s\n", st.LLM)
	if st.SnoozedUntil != nil {
		fmt.Fprintf(w, "\nsnoozed until %s\n", st.SnoozedUntil.Format("15:04")) // no tones till then (R4.9)
	}
	fmt.Fprint(w, "\nDEVICE\tCONNECTED\n")
	for _, d := range st.Devices {
		fmt.Fprintf(w, "%s\t%v\n", d.Name, d.Connected)
	}
	fmt.Fprintln(w, "\nOP\tCALLS\tIN\tOUT\tUSD")
	for _, s := range st.Spend {
		fmt.Fprintf(w, "%s\t%d\t%d\t%d\t%.3f\n", s.Op, s.Calls, s.InputTokens, s.OutputTokens, s.USD)
	}
	switch s := st.Session; {
	case s == nil:
	case s.On && s.Started != nil && s.Ends != nil:
		fmt.Fprintf(w, "\nSESSION\ton, %s to %s\n", s.Started.Format(time.RFC3339), s.Ends.Format(time.RFC3339))
	default:
		fmt.Fprintln(w, "\nSESSION\toff")
	}
	switch r := st.Reload; {
	case r == nil:
	case r.OK:
		fmt.Fprintf(w, "\nRELOAD\tapplied at %s\n", r.At.Format(time.RFC3339))
	default:
		fmt.Fprintf(w, "\nRELOAD\trefused at %s; the running config stays\n", r.At.Format(time.RFC3339))
		for _, p := range r.Problems {
			fmt.Fprintf(w, "\t%s\n", p)
		}
	}
	if err := w.Flush(); err != nil {
		return 1
	}
	return 0
}
