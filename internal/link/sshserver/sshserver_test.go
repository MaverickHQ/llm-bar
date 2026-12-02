package sshserver

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/link/clock"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
)

func signer(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// TestServeStopsAStalledHandshake: a connection still in its handshake when
// ctx ends is closed, so Serve, which waits for every connection, returns
// promptly (the owner's decision, 2026-10-27, open-items O-47).
func TestServeStopsAStalledHandshake(t *testing.T) {
	s := &Server{
		HostKey: signer(t),
		Devices: func() []devices.Device { return nil },
		Handle:  func(context.Context, devices.Device, io.ReadWriter) {},
		Clock:   clock.Real{},
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx, l) }()
	stalled, err := net.Dial("tcp", l.Addr().String()) // it never sends its version line
	if err != nil {
		t.Fatal(err)
	}
	defer stalled.Close()
	time.Sleep(100 * time.Millisecond) // accepted, and in its handshake
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve hadn't returned 1 s after ctx ended, with a handshake stalled")
	}
}

// TestServeWaitsForSessions checks that Serve returns only once every
// session's Handle has: a session still running when ctx ends keeps Serve
// from returning until it ends (lane e2e's finding 5; the owner's decision,
// 2026-10-27, open-items O-34). serve's own shutdown bound stays its own.
func TestServeWaitsForSessions(t *testing.T) {
	host, dev := signer(t), signer(t)
	started, release := make(chan struct{}), make(chan struct{})
	s := &Server{
		HostKey: host,
		Devices: func() []devices.Device { return []devices.Device{{Name: "pager-01", PublicKey: dev.PublicKey()}} },
		Handle: func(context.Context, devices.Device, io.ReadWriter) {
			close(started)
			<-release // a session slow to end, whatever ctx says
		},
		Clock: clock.Real{},
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx, l) }()

	d, err := devsim.Dial(l.Addr().String(), dev, host.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the session never started")
	}
	cancel()
	select {
	case err := <-served:
		close(release)
		t.Fatalf("Serve returned (%v) while a session was still running", err)
	case <-time.After(300 * time.Millisecond):
	}
	close(release)
	select {
	case err := <-served:
		if err != nil {
			t.Errorf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve didn't return once the session had ended")
	}
}
