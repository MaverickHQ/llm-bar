package ctl

import (
	"bufio"
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestStrayByteIsNoHangUp (the phase 4 code review's C8): a client that
// sends a byte after its request's line, and then waits, hasn't hung up.
// Only the end of the connection (EOF, or a reset) closes HungUp.
func TestStrayByteIsNoHangUp(t *testing.T) {
	dir, err := os.MkdirTemp("", "ctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "ctl.sock")
	s, err := Listen(path, map[string]Handler{
		"wait": func(ctx context.Context, _ Request) Reply {
			select {
			case <-HungUp(ctx):
				return Reply{Error: "hung up"}
			case <-time.After(time.Second):
				return Reply{OK: true}
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-served })

	conn, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte(`{"t":"wait"}` + "\n")); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // the server has read the line
	if _, err := conn.Write([]byte(" ")); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("reading the reply: %v", err)
	}
	if want := `{"ok":true}` + "\n"; line != want {
		t.Errorf("a client that sent a stray byte and waited got %q; want %q: a stray byte isn't a hang-up", line, want)
	}
}
