package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/llm"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
	"github.com/MaverickHQ/llm-bar/llm/ledger"
	"github.com/MaverickHQ/llm-bar/llm/ops/ask"
)

// A builtApp is an app made ready for the pipeline: what serve and replay
// share, so that a replay runs the app as serve ran it (R4.7).
type builtApp struct {
	a   config.App
	reg *kit.Registry
	pa  pipeline.App
	llm llm.Client
	led *ledger.Ledger
	// ask answers the control socket's ask, nil if the app has none.
	ask *ask.Op
	// sources are the ops' own, such as brief's schedule.
	sources []kit.Source
	// log is the app's log, on stderr with the secrets redacted.
	log *slog.Logger
}

// buildApp loads the app at appPath with the profile and secrets files,
// and makes its pipeline, ledger and ops, against the fake LLM's scripts or
// else the API. It prints the app's problems to stderr, and gives stderr
// redacting the secrets (D14), for everything else to print to.
func buildApp(stderr io.Writer, appPath, profile, secrets string, scripts []string, clk appClock, caps func() protocol.Caps) (*builtApp, io.Writer, error) {
	return loadApp(stderr, appPath, profile, secrets, clk, caps, func(a config.App, pa pipeline.App) (llm.Client, *ledger.Ledger, error) {
		c, err := llmClient(scripts)
		if err != nil {
			return nil, nil, err
		}
		led, err := newLedger(a, pa, clk)
		return c, led, err
	})
}

// rebuildApp is buildApp for a reload (phase 2's R12.9): the app and the
// profile loaded again, with old's LLM client and ledger, so the day's
// spend, the budget and the ops' hourly counts carry on. A changed [budget]
// or [prices] applies from serve's next start. The ops' providers' clients
// are made again, from the app as it now is (R8.8).
func rebuildApp(stderr io.Writer, appPath, profile, secrets string, clk appClock, caps func() protocol.Caps, old *builtApp) (*builtApp, io.Writer, error) {
	return loadApp(stderr, appPath, profile, secrets, clk, caps, func(config.App, pipeline.App) (llm.Client, *ledger.Ledger, error) {
		return old.llm, old.led, nil
	})
}

// A problemsError is an app that check refuses: its problems, each as check
// prints it.
type problemsError []string

func (e problemsError) Error() string { return fmt.Sprintf("the app has %d problems", len(e)) }

// loadApp is buildApp, with llmOf giving the LLM client and the ledger.
func loadApp(stderr io.Writer, appPath, profile, secrets string, clk appClock, caps func() protocol.Caps, llmOf func(config.App, pipeline.App) (llm.Client, *ledger.Ledger, error)) (*builtApp, io.Writer, error) {
	reg := registry()
	a, problems := config.Load(appPath, profile, secrets, config.WithRegistry(reg))
	errOut := redacting(stderr, a.Secrets)
	if len(problems) > 0 {
		var e problemsError
		for _, p := range problems {
			fmt.Fprintln(errOut, p)
			var line strings.Builder
			fmt.Fprint(redacting(&line, a.Secrets), p)
			e = append(e, line.String())
		}
		return nil, errOut, e
	}
	b, err := assembleApp(a, reg, slog.New(slog.NewTextHandler(errOut, nil)), clk, caps, llmOf)
	return b, errOut, err
}

// assembleApp makes a, loaded and checked with reg, ready for the pipeline:
// its processors and policy, the LLM client and the ledger llmOf gives, and
// its ops. log is the app's log.
func assembleApp(a config.App, reg *kit.Registry, log *slog.Logger, clk appClock, caps func() protocol.Caps, llmOf func(config.App, pipeline.App) (llm.Client, *ledger.Ledger, error)) (*builtApp, error) {
	pa, err := pipelineApp(a, reg)
	if err != nil {
		return nil, err
	}
	b := &builtApp{a: a, reg: reg, log: log}
	if b.llm, b.led, err = llmOf(a, pa); err != nil {
		return nil, err
	}
	reg.AddTemplate(answerKind, answerTemplate{})
	if b.sources, b.ask, err = addOps(&pa, a, reg, b.llm, b.led, clk, caps, b.log); err != nil {
		return nil, err
	}
	b.pa = pa
	return b, nil
}

// A recording's files, in its directory (R11.1): the events, and what
// replay needs to run the app as serve did: the app, the profile if there
// was one, and the fake LLM's scripts, one per turn.
const (
	recordEvents  = "events.jsonl"
	recordApp     = "app.toml"
	recordProfile = "profile.toml"
)

// recordScript is the recording's copy of the fake LLM's script for turn i.
func recordScript(i int) string { return fmt.Sprintf("llm-%d.jsonl", i) }

// newOrEmptyDir is nil if dir doesn't exist or is an empty directory, the
// only places a recording may go (F28): one that holds anything, an earlier
// recording or the owner's files, is never chmodded or truncated.
func newOrEmptyDir(dir string) error {
	f, err := os.Open(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.IsDir() {
		return fmt.Errorf("%s isn't a directory; give a new or empty directory", dir)
	}
	if names, _ := f.Readdirnames(1); len(names) > 0 {
		return fmt.Errorf("%s isn't empty; give a new or empty directory", dir)
	}
	return nil
}

// startRecording makes the recording directory dir, mode 0700 (R11.6),
// copies the app and the scripts into it, and gives the file the events go
// to.
//
// Without private (--record-private), the recording holds nothing private
// beyond what R11.6 redacts (F13): the owner's profile isn't copied, so
// replay runs on the app's own [profile]; and a private source's signals
// are redacted by redactedRecording. With it, the profile is copied too.
func startRecording(dir, appPath, profile string, scripts []string, a config.App, private bool) (io.WriteCloser, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	copies := map[string]string{appPath: recordApp}
	if profile != "" && private {
		copies[profile] = recordProfile
	}
	for i, s := range scripts {
		copies[s] = recordScript(i)
	}
	for from, to := range copies {
		b, err := os.ReadFile(from)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, to), b, 0o600); err != nil {
			return nil, err
		}
	}
	f, err := os.OpenFile(filepath.Join(dir, recordEvents), os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600) // never an earlier recording (F28)
	if err != nil {
		return nil, err
	}
	if private { // --record-private: every text as it is
		return f, nil
	}
	r := redactedRecording{f, map[string]bool{}}
	for _, s := range a.Sources {
		if s.Sensitivity == kit.Private {
			r.private[s.Name] = true
		}
	}
	return r, nil
}

// redactedRecording writes a recording with each private source's signals
// redacted (R11.6, F13): those the app marks private, and those whose pack
// does. Their text and every fact are [redacted], and their keys are opaque
// but stable, so a replay still dedupes them as serve did. The pipeline
// writes one event a line, in one Write.
type redactedRecording struct {
	io.WriteCloser
	private map[string]bool // by the app's name for the source
}

const redacted = "[redacted]"

func (r redactedRecording) Write(p []byte) (int, error) {
	var rec map[string]json.RawMessage
	if err := json.Unmarshal(p, &rec); err != nil {
		return 0, fmt.Errorf("recording: %w", err)
	}
	raw, ok := rec["signal"]
	if !ok {
		return r.WriteCloser.Write(p)
	}
	var sig kit.Signal
	if err := json.Unmarshal(raw, &sig); err != nil {
		return 0, fmt.Errorf("recording: %w", err)
	}
	if !(r.private[sig.Source] || sig.Sensitivity == kit.Private) {
		return r.WriteCloser.Write(p)
	}
	if sig.Text != "" {
		sig.Text = redacted
	}
	if sig.Key != "" {
		sum := sha256.Sum256([]byte(sig.Key))
		sig.Key = "redacted:" + hex.EncodeToString(sum[:8])
	}
	for k := range sig.Facts {
		sig.Facts[k] = redacted
	}
	var err error
	if rec["signal"], err = json.Marshal(sig); err != nil {
		return 0, fmt.Errorf("recording: %w", err)
	}
	line, err := json.Marshal(rec)
	if err != nil {
		return 0, fmt.Errorf("recording: %w", err)
	}
	if _, err := r.WriteCloser.Write(append(line, '\n')); err != nil {
		return 0, err
	}
	return len(p), nil
}
