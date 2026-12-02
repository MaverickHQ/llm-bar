package provision

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/link/devices"
)

// holdWrites is a port whose writes wait for release, after closing
// writing: the prov_set is on its way, and not out yet.
type holdWrites struct {
	port
	writing, release chan struct{}
}

func (h holdWrites) Write(b []byte) (int, error) {
	close(h.writing)
	<-h.release
	return h.port.Write(b)
}

// TestWithdrawOnlyBeforeTheSet (S3-3; phase 4's code review, C17): the setup
// page's cancel asked Sent, then closed the pairing, in two steps, so a BOOT
// hold between them sent the prov_set, and the cancel said the bar kept
// nothing while the bar was paired. Withdraw is the one step: before Set
// sends the prov_set, it ends the pairing, and no prov_set goes after; once
// Set has started sending, it reports false at once, changes nothing, and the
// pairing runs to the bar's ok, with devices.toml given the bar.
func TestWithdrawOnlyBeforeTheSet(t *testing.T) {
	t.Run("before the set", func(t *testing.T) {
		peer, tty := openPeer(t)
		_, got := device{hello: "to-tool/valid/prov_hello.txt", result: "to-tool/valid/prov_result-ok.txt"}.playAll(t, peer)
		hostKey, path := bridge(t)
		var out bytes.Buffer
		o := options(t, tty, hostKey, path, &out)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		p, err := Offer(ctx, o)
		if err != nil {
			t.Fatalf("Offer: %v\n%s", err, out.String())
		}
		if !p.Withdraw() {
			t.Fatal("Withdraw before the set: false; want the pairing ended")
		}
		if err := p.Set(ctx, o.Networks); err == nil {
			t.Error("Set after Withdraw: nil; want it refused")
		}
		if bytes.Contains(got.all(), []byte(`"prov_set"`)) {
			t.Error("a prov_set reached the bar after Withdraw ended the pairing")
		}
	})

	t.Run("once the set is out", func(t *testing.T) {
		peer, tty := openPeer(t)
		device{hello: "to-tool/valid/prov_hello.txt", result: "to-tool/valid/prov_result-ok.txt"}.play(t, peer)
		hostKey, path := bridge(t)
		var out bytes.Buffer
		o := options(t, tty, hostKey, path, &out)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		p, err := Offer(ctx, o)
		if err != nil {
			t.Fatalf("Offer: %v\n%s", err, out.String())
		}
		if err := p.Confirmed(ctx); err != nil {
			t.Fatalf("Confirmed: %v", err)
		}
		h := holdWrites{p.port, make(chan struct{}), make(chan struct{})}
		p.port = h
		done := make(chan error, 1)
		go func() { done <- p.Set(ctx, o.Networks) }()
		<-h.writing
		withdrew := make(chan bool, 1)
		go func() { withdrew <- p.Withdraw() }()
		select {
		case w := <-withdrew:
			if w {
				t.Error("Withdraw once the prov_set was on its way: true; want false, the pairing left to run to the bar's answer")
			}
		case <-time.After(3 * time.Second):
			t.Error("Withdraw once the prov_set was on its way waited; want false at once")
		}
		close(h.release)
		if err := <-done; err != nil {
			t.Fatalf("Set: %v; want the bar's ok", err)
		}
		if devs, err := devices.Load(path); err != nil || len(devs) != 1 {
			t.Errorf("devices.toml holds %d devices (%v); want the bar", len(devs), err)
		}
	})
}

// TestListenPort (C14): the port a bar is told to dial, from the app's
// server.listen: 2278 when it's unset, serve's default; else its port, which
// must be one a bar can dial.
func TestListenPort(t *testing.T) {
	for listen, want := range map[string]int{"": 2278, "0.0.0.0:2278": 2278, "0.0.0.0:2299": 2299, "127.0.0.1:1": 1, "[::]:65535": 65535} {
		if got, err := ListenPort(listen); err != nil || got != want {
			t.Errorf("ListenPort(%q) = %d, %v; want %d", listen, got, err, want)
		}
	}
	for _, listen := range []string{"2278", "0.0.0.0:0", "0.0.0.0:65536", "0.0.0.0:ssh", "0.0.0.0:"} {
		if got, err := ListenPort(listen); err == nil {
			t.Errorf("ListenPort(%q) = %d; want it refused", listen, got)
		}
	}
}
