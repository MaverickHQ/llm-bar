package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/source/push"
)

// shortHome makes a temp HOME short enough for a Unix socket under it
// (macOS's limit is 104 bytes; design §Test strategy), and sets it for the
// test and the processes it runs.
func shortHome(t *testing.T) string {
	t.Helper()
	home, err := os.MkdirTemp("", "lb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	return home
}

// ctlSock is D12's control socket under home.
func ctlSock(home string) string {
	return filepath.Join(home, ".local", "state", "llm-bar", "ctl.sock")
}

// arrival is a signal and when it was emitted.
type arrival struct {
	sig kit.Signal
	at  time.Time
}

// serveAgents serves the control socket under home, the way serve does, with
// one push source named agents behind notify. It gives the source's signals.
func serveAgents(t *testing.T, home string) <-chan arrival {
	t.Helper()
	agents := push.New(push.Config{Name: "agents", Kind: "agents.notify", Sensitivity: kit.Private})
	srv, err := ctl.Listen(ctlSock(home), map[string]ctl.Handler{ctl.TypeNotify: push.Notify(agents)})
	if err != nil {
		t.Fatalf("ctl.Listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ctx) }()
	got := make(chan arrival, 8)
	go agents.Run(ctx, func(s kit.Signal) { got <- arrival{s, time.Now()} })
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return got
}

// TestNotifyArrivesWithinOneSecond (S1-1, R2.5): `llm-bar notify --source
// agents --key k "done"`, run as a process, becomes one signal of the push
// source agents within 1 s of the process starting, and notify exits 0.
func TestNotifyArrivesWithinOneSecond(t *testing.T) {
	home := shortHome(t)
	got := serveAgents(t, home)

	begin := time.Now()
	stdout, stderr, code := llmBar(t, "notify", "--source", "agents", "--key", "k", "done")
	if code != 0 || stderr != "" {
		t.Errorf("notify: exit %d, stdout %q, stderr %q; want exit 0 and no stderr", code, stdout, stderr)
	}
	select {
	case a := <-got:
		if d := a.at.Sub(begin); d > time.Second {
			t.Errorf("the signal came %v after notify started; want within 1 s", d)
		}
		s := a.sig
		if s.Source != "agents" || s.Kind != "agents.notify" || s.Key != "agents:k" || s.Text != "done" || s.Sensitivity != kit.Private {
			t.Errorf("the signal is source %q, kind %q, key %q, text %q, %s; want agents, agents.notify, agents:k, done, private",
				s.Source, s.Kind, s.Key, s.Text, s.Sensitivity)
		}
		if s.At.IsZero() {
			t.Error("the signal has no At")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no signal within 5 s of notify starting; want one within 1 s")
	}
	select {
	case a := <-got:
		t.Errorf("a second signal arrived: %+v", a.sig)
	case <-time.After(100 * time.Millisecond):
	}
}
