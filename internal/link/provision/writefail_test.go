package provision

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/link/devices"
)

// failWrites is a port whose writes fail while its reads go on: the bar's
// side neither fails nor says a word.
type failWrites struct{ port }

func (failWrites) Write([]byte) (int, error) { return 0, errors.New("write: input/output error") }

// TestPortWriteToAStuckBarTimesOut (S3-3; 11.1's review, finding 3): a
// write to a bar that doesn't drain its USB input ends with an error within
// portWriteWithin, rather than holding the pairing (pair_again every 2 s, or
// the prov_set) and its port for ever. The pty's peer, the bar's side, is
// never read.
func TestPortWriteToAStuckBarTimesOut(t *testing.T) {
	was := portWriteWithin
	portWriteWithin = 200 * time.Millisecond
	defer func() { portWriteWithin = was }()
	_, tty := openPeer(t)
	p, err := OpenPort(tty)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	chunk := bytes.Repeat([]byte("x"), 1024)
	done := make(chan error, 1)
	go func() {
		for {
			if _, err := p.Write(chunk); err != nil {
				done <- err
				return
			}
		}
	}()
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrDeadlineExceeded) {
			t.Errorf("a write to a port nobody reads: %v; want its deadline exceeded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a write to a port nobody reads didn't end within 5 s")
	}
}

// TestSetBoundsAFailedWrite (S3-3; lane pair's review, finding 5): when the
// prov_set's write fails, the pairing still ends within ResultTimeout. Set
// moved the pairing to setting before it wrote, and Close waits for the
// pairing's end once it's setting, so without that bound a port whose writes
// fail, and whose reads neither fail nor bring a line, would hold Set, and
// the page's one pairing, for ever. Set answers the write's error, and
// devices.toml is as it was. On a fake clock.
func TestSetBoundsAFailedWrite(t *testing.T) {
	peer, tty := openPeer(t)
	device{hello: "to-tool/valid/prov_hello.txt"}.play(t, peer)
	hostKey, path := bridge(t)
	var out bytes.Buffer
	o := options(t, tty, hostKey, path, &out)
	clock := newClock()
	o.After, o.Now = clock.After, clock.Now
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	p, err := Offer(ctx, o)
	if err != nil {
		t.Fatalf("Offer: %v\n%s", err, out.String())
	}
	if err := p.Confirmed(ctx); err != nil {
		t.Fatalf("Confirmed: %v", err)
	}
	p.port = failWrites{p.port}
	done := make(chan error, 1)
	go func() { done <- p.Set(ctx, o.Networks) }()

	// Wait for watch to start ResultTimeout's wait, then let it run out. The
	// waits come in order: HelloTimeout, ConfirmedTimeout (40 s, as
	// ResultTimeout), SetWithin at BOOT, then ResultTimeout.
	for afterBoot, started := false, false; !started; {
		select {
		case d := <-clock.waits:
			started = afterBoot && d == ResultTimeout
			afterBoot = afterBoot || d == SetWithin
		case err := <-done:
			t.Fatalf("Set returned %v before its pairing ended", err)
		case <-time.After(3 * time.Second):
			t.Fatal("the failed write started no ResultTimeout: nothing bounds the pairing, and Set waits for ever")
		}
	}
	clock.advance(ResultTimeout)
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "input/output error") || !strings.Contains(err.Error(), "devices.toml is unchanged") {
			t.Errorf("Set after a failed write: %v; want the write's error, devices.toml unchanged", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Set didn't return once ResultTimeout ran out")
	}
	if devs, err := devices.Load(path); err != nil || len(devs) != 0 {
		t.Errorf("devices.toml holds %d devices (%v); want none", len(devs), err)
	}
}
