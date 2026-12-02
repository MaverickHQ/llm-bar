package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/internal/secrets"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/llm"
	pollsource "github.com/MaverickHQ/llm-bar/source/poll"
)

// packRegisters are the Register functions of the packs this binary has.
// cmd/llm-bar/packs.go adds them (design D3).
var packRegisters []func(*kit.Registry)

// registry is a registry holding every pack this binary has.
func registry() *kit.Registry {
	r := &kit.Registry{}
	for _, register := range packRegisters {
		register(r)
	}
	return r
}

// checkSynopsis is check's usage, after "llm-bar ".
const checkSynopsis = "check -c <app.toml> [--profile <file>] [--live] [--print-schema]"

// check is lane config's (tasks 7.3–7.7).
var checkCmd = command{"check", []string{
	checkSynopsis,
	"Validate an app: one file:line: field: problem line each, exit 1 if any. --live fetches each poll source once.",
}, runCheck}

// runCheck validates an app (R2.1): it prints each problem as
// file:line: field: problem and exits 1, or exits 0 if there are none.
//
// With a profile, it needs the whole (phase 3's R1.8, design D52): what
// the profile file hasn't set yet, and the TfL key if it isn't set, are
// problems too, each marked missing, though the app's defaults would fill
// them for serve. Without --profile, the owner's file, where setup writes
// it, is the profile if it's there (phase 4's D64); if it isn't, check
// checks the app alone, as before.
func runCheck(c *cli, args []string) int {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	app := fs.String("c", "", "the app's TOML `file`")
	profile := fs.String("profile", "", "the owner's profile `file`, overriding the app's [profile]; ~/.config/llm-bar/<the app's name>.toml if it's there and this isn't given")
	live := fs.Bool("live", false, "fetch each poll source once, and report each one's status, signals and latency")
	printSchema := fs.Bool("print-schema", false, "print the reference of every key an app may set, in Markdown")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *printSchema {
		if err := config.WriteReference(c.stdout); err != nil {
			fmt.Fprintln(c.stderr, "llm-bar check:", err)
			return 1
		}
		return 0
	}
	if *app == "" || fs.NArg() > 0 {
		fmt.Fprintln(c.stderr, "usage: llm-bar "+checkSynopsis)
		return 2
	}
	if *profile == "" {
		*profile = profileToRun(*app) // phase 4's D64: checked as --profile would be
	}
	reg := registry()
	opts := []config.Option{config.WithRegistry(reg)}
	if *profile != "" {
		opts = append(opts, config.WithMissing())
	}
	a, problems := config.Load(*app, *profile, secretsPath(), opts...)
	if *profile != "" {
		problems = append(problems, missingKeys(a, secretsPath())...)
	}
	out := redacting(c.stdout, a.Secrets)
	for _, p := range problems {
		fmt.Fprintln(out, p)
	}
	if len(problems) > 0 {
		return 1
	}
	printAPIBound(out, a)
	printDenied(out, a)
	if *live {
		sourcesOK := checkLive(out, a, reg)
		placesOK := checkPlaces(out, a, reg) // phase 4's R12, D65
		if !probeProviders(out, a) || !sourcesOK || !placesOK {
			return 1
		}
	}
	return 0
}

// missingKeys is TfL's key as a missing problem (D52), at its place in the
// secrets file at path, if a's sources use it and it isn't set: a station
// reads it as to do (D39). A provider's key isn't one: with No AI, or the
// SDK's own credential, a provider needs none in the file, and one that
// does is already a problem (config's providers).
func missingKeys(a config.App, path string) []config.Problem {
	k, err := secrets.Find(a, "tfl")
	if err != nil || k.For == "" {
		return nil
	}
	present, _ := secrets.Present(path) // a file that isn't there holds none
	if k.IsSet(present) {
		return nil
	}
	return []config.Problem{{
		File: path, Field: k.Place.Table + "." + k.Place.Name, Missing: true,
		What: "no TfL key yet, which " + k.For + " use: the TfL key station, or llm-bar key set tfl",
	}}
}

// probeProviders makes one content-free call to each LLM provider the
// app's ops use, with a model one of them calls it with, and prints how
// each went (R8.8, ADR 0007). The call holds nothing of the app: no system
// prompt, no profile, no source's text. It's whether every one answered.
// An op on No AI uses no provider, and with No AI for every op, it says
// the LLM is skipped (phase 3's R7.6, D43). A provider whose terms the
// owner hasn't accepted gets no call either, and it says so (R7.5).
func probeProviders(w io.Writer, a config.App) bool {
	models := map[string]string{} // by provider: the model the first op that uses it calls
	noAI := false
	needsOwner := config.NeedsOwner(a)
	for _, p := range needsOwner { // R7.5: no call, even content-free, before the terms
		fmt.Fprintf(w, "%s needs the owner: its terms aren't in the profile's [llm] accepted, so it isn't called.\n", p)
	}
	for _, op := range a.Ops {
		if op.Provider == config.NoAI {
			noAI = true
			continue
		}
		if slices.Contains(needsOwner, op.Provider) {
			continue
		}
		if _, ok := models[op.Provider]; !ok {
			models[op.Provider], _ = op.Params.String("model")
		}
	}
	if len(models) == 0 {
		if noAI {
			fmt.Fprintln(w, `No AI (the profile's [llm] provider is "none"): the ops use their templates, so no LLM provider is called.`)
		}
		return true
	}
	fmt.Fprintln(w, "Each LLM provider the ops use, called once with nothing of the app:")
	ok := true
	for _, name := range slices.Sorted(maps.Keys(models)) {
		ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
		start := time.Now()
		_, err := providerClient(a.Providers[name]).Do(ctx, llm.Request{
			Op: "probe", Model: models[name], MaxTokens: 16,
			Messages: []llm.Message{{Role: llm.User, Text: "Reply with the word ok."}},
		})
		cancel()
		ms := time.Since(start).Milliseconds()
		if err != nil {
			ok = false
			fmt.Fprintf(w, "  %s  %s  %v  %d ms\n", name, models[name], err, ms)
			continue
		}
		fmt.Fprintf(w, "  %s  %s  ok  %d ms\n", name, models[name], ms)
	}
	return ok
}

// redacting is w, with every secret's value written as [redacted]: what
// check prints from a pack, such as a decode error, can't show a key (R2.10).
// check writes whole lines, so a value is never split across writes.
func redacting(w io.Writer, secrets config.Secrets) io.Writer {
	var pairs []string
	for _, table := range secrets {
		for _, v := range table {
			if v != "" {
				pairs = append(pairs, v, "[redacted]")
			}
		}
	}
	if len(pairs) == 0 {
		return w
	}
	return redactor{w, strings.NewReplacer(pairs...)}
}

type redactor struct {
	w io.Writer
	r *strings.Replacer
}

func (r redactor) Write(p []byte) (int, error) {
	if _, err := r.r.WriteString(r.w, string(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}

// secretsPath is the secrets file, ~/.config/llm-bar/secrets.toml (D14), or
// "" if there's no home directory.
func secretsPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "llm-bar", "secrets.toml")
}

// packOf is the pack of a registered name, "<pack>.<name>".
func packOf(name string) string {
	pack, _, _ := strings.Cut(name, ".")
	return pack
}

// liveTimeout bounds each source's fetch in check --live.
const liveTimeout = 10 * time.Second

// checkLive fetches each poll source once, and prints its HTTP status, the
// signals its pack decodes and the latency in ms (R2.2). It's whether every
// source answered 200 and decoded.
func checkLive(w io.Writer, a config.App, reg *kit.Registry) bool {
	fmt.Fprintln(w, "Each poll source, fetched once:")
	ok := true
	for _, s := range a.Sources {
		def, _ := reg.Source(s.Pack)
		if def.Kind != kit.KindPoll || def.Poll == nil {
			continue
		}
		status, n, ms, err := fetchOnce(def.Poll, s, a.Secrets[packOf(s.Pack)])
		if err != nil {
			ok = false
			fmt.Fprintf(w, "  %s  %s  %d ms\n", s.Name, err, ms)
			continue
		}
		fmt.Fprintf(w, "  %s  %d  %d signals  %d ms\n", s.Name, status, n, ms)
	}
	return ok
}

// fetchOnce makes source s's poll, fetches it once, and decodes a 200. It
// gives the status, the number of signals and the latency in ms; any other
// status is an error.
func fetchOnce(newPoll kit.PollFactory, s config.Source, secrets map[string]string) (status, signals int, ms int64, err error) {
	poll, err := newPoll(s.Params, secrets)
	if err != nil {
		return 0, 0, 0, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
	defer cancel()
	// The source's own fetch: a Fanout's requests, the User-Agent TfL needs
	// (17.2a) and errors without the URL, whose query may hold a key (R2.10).
	start := time.Now()
	sigs, err := pollsource.FetchOnce(ctx, s.Name, poll)
	ms = time.Since(start).Milliseconds()
	if err != nil {
		return 0, 0, ms, errors.New(strings.TrimPrefix(err.Error(), s.Name+": "))
	}
	return http.StatusOK, len(sigs), ms, nil
}

// printAPIBound lists the sources whose text may go to the LLM API, and
// marks the private ones, which are there only because they opt in with
// llm = "allow" (R2.8).
func printAPIBound(w io.Writer, a config.App) {
	fmt.Fprintln(w, "Text that may go to the LLM API, by source:")
	n := 0
	for _, s := range a.Sources {
		if s.LLM != kit.LLMAllow {
			continue
		}
		n++
		if s.Sensitivity == kit.Private {
			fmt.Fprintf(w, "  %s  private, opted in with llm = \"allow\"\n", s.Name)
		} else {
			fmt.Fprintf(w, "  %s\n", s.Name)
		}
	}
	if n == 0 {
		fmt.Fprintln(w, "  (none)")
	}
}

// printDenied notes each pack's processor that takes a source whose text
// may not go to the LLM API (the security review's S2, R2.8): a pack's
// processor may propose an op, and serve runs none on such a source's
// candidates, so its templates word their cards. A core processor (a bare
// name, such as digest) proposes none, and with no op but ask (which only the
// ask verb runs) no candidate's op can run at all. It's a note, not a
// problem.
func printDenied(w io.Writer, a config.App) {
	if !slices.ContainsFunc(a.Ops, func(op config.Op) bool { return op.Name != "ask" }) {
		return
	}
	denied := map[string]bool{}
	for _, s := range a.Sources {
		denied[s.Name] = s.LLM != kit.LLMAllow
	}
	header := false
	for i, p := range a.Processors {
		from, _ := p.Params.String("from")
		if !strings.Contains(p.Use, ".") || !denied[from] {
			continue
		}
		if !header {
			fmt.Fprintln(w, `Processors on a source with llm = "deny": no op is given its text, so their templates word their cards:`)
			header = true
		}
		fmt.Fprintf(w, "  processors[%d]  %s takes %q\n", i, p.Use, from)
	}
}
