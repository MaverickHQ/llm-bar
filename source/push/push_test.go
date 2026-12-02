package push_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/source/push"
)

// shortHome makes a temp HOME short enough for a Unix socket under it
// (macOS's limit is 104 bytes; design §Test strategy).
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

// stateDir is D12's directory for the control socket under home.
func stateDir(home string) string { return filepath.Join(home, ".local", "state", "llm-bar") }

// serve serves the control socket at sock, with src behind notify, until the
// test ends. It gives src's signals.
func serve(t *testing.T, sock string, src *push.Source) <-chan kit.Signal {
	t.Helper()
	srv, err := ctl.Listen(sock, map[string]ctl.Handler{ctl.TypeNotify: push.Notify(src)})
	if err != nil {
		t.Fatalf("ctl.Listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ctx) }()
	got := make(chan kit.Signal, 8)
	go src.Run(ctx, func(s kit.Signal) { got <- s })
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return got
}

func agents() *push.Source {
	return push.New(push.Config{Name: "agents", Kind: "agents.notify", Sensitivity: kit.Private})
}

// call sends req to the socket, failing the test if it can't.
func call(t *testing.T, sock string, req ctl.Request) ctl.Reply {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	reply, err := ctl.Call(ctx, sock, req)
	if err != nil {
		t.Fatalf("ctl.Call: %v", err)
	}
	return reply
}

// TestSocketDirIs0700 (S1-2, D12, threat notes): the control socket's
// directory is mode 0700 once serve listens, whether serve made it or found
// it already there with mode 0755; and a notify through the socket still
// becomes a signal.
func TestSocketDirIs0700(t *testing.T) {
	for _, tc := range []struct {
		name     string
		existing os.FileMode // 0: the directory isn't there yet
	}{
		{"made by serve", 0},
		{"there already at 0755", 0o755},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := stateDir(shortHome(t))
			if tc.existing != 0 {
				if err := os.MkdirAll(dir, tc.existing); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(dir, tc.existing); err != nil {
					t.Fatal(err)
				}
			}
			sock := filepath.Join(dir, "ctl.sock")
			got := serve(t, sock, agents())

			fi, err := os.Stat(dir)
			if err != nil {
				t.Fatal(err)
			}
			if perm := fi.Mode().Perm(); perm != 0o700 {
				t.Errorf("the socket's directory is mode %#o; want 0700", perm)
			}
			if r := call(t, sock, ctl.Request{T: ctl.TypeNotify, Source: "agents", Key: "k", Text: "done"}); !r.OK {
				t.Fatalf("notify: %+v; want ok", r)
			}
			select {
			case s := <-got:
				if s.Key != "agents:k" || s.Text != "done" {
					t.Errorf("the signal is %q %q; want agents:k done", s.Key, s.Text)
				}
			case <-time.After(time.Second):
				t.Error("no signal within 1 s of the notify")
			}
		})
	}
}

// TestCtlRejectsUnknownRequest (S1-2, D12): over the real socket, a request
// of an unknown type, one with no type, and a line that isn't JSON each get
// a reply with ok false and an error, and emit nothing; the socket goes on
// serving, so a notify after them still becomes a signal.
func TestCtlRejectsUnknownRequest(t *testing.T) {
	sock := filepath.Join(stateDir(shortHome(t)), "ctl.sock")
	got := serve(t, sock, agents())

	for _, line := range []string{
		`{"t":"frobnicate","source":"agents","key":"k","text":"done"}`,
		`{"source":"agents","key":"k","text":"done"}`,
		`notify agents k done`,
	} {
		conn, err := net.Dial("unix", sock)
		if err != nil {
			t.Fatal(err)
		}
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Write([]byte(line + "\n")); err != nil {
			t.Fatal(err)
		}
		reply, err := bufio.NewReader(conn).ReadString('\n')
		conn.Close()
		var r ctl.Reply
		if err != nil || json.Unmarshal([]byte(reply), &r) != nil || r.OK || r.Error == "" {
			t.Errorf("%s: the reply is %q (%v); want one line with ok false and an error", line, reply, err)
		}
	}
	select {
	case s := <-got:
		t.Errorf("a rejected request emitted %+v", s)
	case <-time.After(100 * time.Millisecond):
	}

	if r := call(t, sock, ctl.Request{T: ctl.TypeNotify, Source: "agents", Key: "k", Text: "done"}); !r.OK {
		t.Fatalf("a notify after the rejected requests: %+v; want ok", r)
	}
	select {
	case <-got:
	case <-time.After(time.Second):
		t.Error("no signal within 1 s of a notify after the rejected requests")
	}
}
