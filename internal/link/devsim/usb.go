package devsim

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/creack/pty"

	"github.com/MaverickHQ/llm-bar/internal/link/provision"
)

// The bar's USB side, for pairing (seam S3-3; phase 3's 4.1): a USB is a
// simulated bar at the far side of a pty, which `llm-bar provision --port`
// and the setup page's POST /api/pair open as the bar's serial port. It was
// cmd/llm-bar's ptyDevice (phase 1's 17.0g), moved here so the page's tests
// and provision's share it.
//
// It pairs in two steps, as the firmware does
// (internal/link/testdata/provisioning/README.md, phase 1's 17.0g): its
// prov_hello says waiting until a prov_offer comes, then confirming; only
// after Boot (the owner's 1 s BOOT hold) does it say confirmed, and only then
// does it take a prov_set, with the offer's host key, and answer ok. Anything
// else it answers invalid. Every line it writes is a fixture's.

// The USB side's pairing states, as its prov_hello says them.
const (
	usbWaiting = iota
	usbConfirming
	usbConfirmed
)

// helloEvery is how often the USB side says its prov_hello.
const helloEvery = 20 * time.Millisecond

// BootWait is how long the bar waits for BOOT or PWR on an offer it shows,
// then ends the offer with prov_result timeout and waits for another
// (testdata/provisioning/README.md §Timing).
const BootWait = 30 * time.Second

// USBOptions are how a USB side starts.
type USBOptions struct {
	// AutoBoot holds BOOT as soon as an offer comes: for provision --yes,
	// which asks nothing on the Mac.
	AutoBoot bool
	// Paired starts it paired (phase 1's 17.4g): it says no prov_hello and
	// ignores every line until a pair_again. Its owner then holds BOOT on
	// PAIR AGAIN? at once, and it restarts unpaired, pairing, with the
	// fixture bar's key.
	Paired bool
	// After is the bar's clock for its BootWait; nil for the real one.
	// Tests fake it to run the 30 s out at once.
	After func(time.Duration) <-chan time.Time
	// OneStep is a bar on older firmware, which pairs in one step: it answers
	// every prov_offer invalid, as it does any line it can't read.
	OneStep bool
	// HoldOK, if set, holds the bar's ok to the prov_set it took until it's
	// closed, as a bar slow to save its settings: for tests of the time
	// between the networks going and the bar's answer.
	HoldOK <-chan struct{}
}

// A USB is the bar's USB serial port, simulated on a pty.
type USB struct {
	// Port is the bar's serial port, the pty's terminal: what provision's
	// --port and POST /api/pair's port take.
	Port string

	peer, tty *os.File
	raw       *provision.Port
	stop      chan struct{}
	closeOnce sync.Once
	offers    chan *provision.HostOffer // each valid offer it got
	sets      chan *provision.Set       // the prov_set it took

	kick     chan struct{} // Boot's nudge to say the confirmed hello now
	autoBoot bool
	after    func(time.Duration) <-chan time.Time
	holdOK   <-chan struct{}
	oneStep  bool

	timeout, busy, cancelled []byte // its prov_result lines

	mu     sync.Mutex
	paired bool // paired: no prov_hello, until a pair_again and the owner's hold restart it unpaired
	set    bool // it took a prov_set and answered ok: it restarts, and says no more prov_hello
	booted bool // BOOT was held: the offer shown is, or the next one will be, confirmed
	state  int
	offer  int      // counts the offers shown, so an old offer's BootWait ends nothing
	got    [][]byte // every line the Mac sent, in order
}

// OpenUSB opens a pty and starts the bar on its far side. Close stops it.
func OpenUSB(o USBOptions) (*USB, error) {
	dir, err := ProvisioningFixtures()
	if err != nil {
		return nil, err
	}
	line := func(file string) ([]byte, error) { return os.ReadFile(filepath.Join(dir, "to-tool", "valid", file)) }
	var hellos [3][]byte
	var ok, invalid, timeout, busy, cancelled []byte
	for _, f := range []struct {
		to   *[]byte
		file string
	}{
		{&hellos[usbWaiting], "prov_hello.txt"},
		{&hellos[usbConfirming], "prov_hello-confirming.txt"},
		{&hellos[usbConfirmed], "prov_hello-confirmed.txt"},
		{&ok, "prov_result-ok.txt"},
		{&invalid, "prov_result-invalid.txt"},
		{&timeout, "prov_result-timeout.txt"},
		{&busy, "prov_result-busy.txt"},
		{&cancelled, "prov_result-cancelled.txt"},
	} {
		if *f.to, err = line(f.file); err != nil {
			return nil, err
		}
	}

	peer, tty, err := pty.Open()
	if err != nil {
		return nil, err
	}
	raw, err := provision.OpenPort(tty.Name()) // raw, as a serial port is
	if err != nil {
		tty.Close()
		peer.Close()
		return nil, err
	}
	u := &USB{Port: tty.Name(), peer: peer, tty: tty, raw: raw, stop: make(chan struct{}),
		offers: make(chan *provision.HostOffer, 16), sets: make(chan *provision.Set, 1),
		kick: make(chan struct{}, 1), autoBoot: o.AutoBoot, after: o.After, holdOK: o.HoldOK, oneStep: o.OneStep, paired: o.Paired,
		timeout: timeout, busy: busy, cancelled: cancelled}
	if u.after == nil {
		u.after = time.After
	}
	go u.read(ok, invalid)
	go u.hello(hellos)
	return u, nil
}

// read reads the Mac's lines and answers them as the firmware does, by the
// provisioning README's §The device's states: a line that isn't an @P line
// is ignored; waiting, a valid offer is shown and anything else is invalid;
// confirming, a prov_set ends the offer (invalid) and anything else is busy,
// the offer staying; confirmed, a valid offer is busy, the prov_set with the
// offer's host key is taken (ok), and anything else ends the offer (invalid).
func (u *USB) read(ok, invalid []byte) {
	var offer *provision.HostOffer
	sc := bufio.NewScanner(u.peer)
	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		u.mu.Lock()
		u.got = append(u.got, line)
		state, wasPaired := u.state, u.paired
		again := bytes.Contains(line, []byte(`"t":"pair_again"`))
		if again {
			u.paired = false // the owner's 1 s hold on PAIR AGAIN?, and the restart, unpaired
		}
		u.mu.Unlock()
		if wasPaired || again || !bytes.HasPrefix(line, []byte(provision.Prefix)) {
			continue // paired, every other line is ignored; unpaired, so is pair_again; and a line not @P always
		}
		m, err := provision.ParseTool(line)
		newOffer, isOffer := m.(*provision.HostOffer)
		set, isSet := m.(*provision.Set)
		switch {
		case state == usbWaiting && isOffer && err == nil && !u.oneStep:
			offer = newOffer
			u.mu.Lock()
			u.state, u.booted = usbConfirming, false
			u.offer++
			shown := u.offer
			u.mu.Unlock()
			go u.wait(shown, usbConfirming)
			select {
			case u.offers <- newOffer:
			default: // nobody reads them: a test that doesn't ask
			}
			if u.autoBoot {
				u.Boot()
			}
			continue
		case state == usbConfirming && !isSet, state == usbConfirmed && isOffer && err == nil:
			u.peer.Write(u.busy) // the offer shown stays
			continue
		case state == usbConfirmed && isSet && err == nil && set.HostKey == offer.HostKey:
			u.mu.Lock()
			u.set = true
			u.mu.Unlock()
			u.sets <- set
			if u.holdOK != nil {
				select {
				case <-u.holdOK:
				case <-u.stop:
					return
				}
			}
			u.peer.Write(ok)
			return
		}
		u.peer.Write(invalid)
		u.end()
	}
}

// end ends the offer shown: the bar waits for another.
func (u *USB) end() {
	u.mu.Lock()
	u.state, u.booted = usbWaiting, false
	u.mu.Unlock()
}

// wait ends the shown'th offer with prov_result timeout if it's still in
// state after BootWait, as the firmware does: 30 s for BOOT on an offer
// shown, then 30 s for the prov_set after BOOT.
func (u *USB) wait(shown, state int) {
	select {
	case <-u.after(BootWait):
	case <-u.stop:
		return
	}
	u.mu.Lock()
	late := u.offer == shown && u.state == state && !u.set
	u.mu.Unlock()
	if late {
		u.end()
		u.peer.Write(u.timeout)
	}
}

// hello says the USB side's prov_hello every helloEvery, unless it's paired,
// and marks BOOT on the offer shown.
func (u *USB) hello(hellos [3][]byte) {
	for {
		u.mu.Lock()
		if u.booted && u.state == usbConfirming {
			u.state = usbConfirmed
			go u.wait(u.offer, usbConfirmed)
		}
		hello, quiet := hellos[u.state], u.paired || u.set
		u.mu.Unlock()
		if !quiet {
			if _, err := u.peer.Write(hello); err != nil {
				return
			}
		}
		select {
		case <-u.stop:
			return
		case <-u.kick:
		case <-time.After(helloEvery):
		}
	}
}

// Boot is the owner's 1 s BOOT hold on the offer shown, which confirms it.
// With no offer shown, it does nothing, as on the bar.
func (u *USB) Boot() {
	u.mu.Lock()
	if u.state == usbConfirming {
		u.booted = true
	}
	u.mu.Unlock()
	select {
	case u.kick <- struct{}{}:
	default:
	}
}

// Pwr is the owner's press of PWR on the confirm screen: with an offer
// shown, confirmed or not, it ends it with prov_result cancelled.
func (u *USB) Pwr() {
	u.mu.Lock()
	shown := !u.set && (u.state == usbConfirming || u.state == usbConfirmed)
	u.mu.Unlock()
	if shown {
		u.end()
		u.peer.Write(u.cancelled)
	}
}

// Play writes lines to the port as the bar's USB log, each ending in \r\n
// as the bar's do (CONFIG_LIBC_STDOUT_LINE_ENDING_CRLF): for the join
// watch's recorded logs (internal/link/testdata/join/).
func (u *USB) Play(lines ...string) error {
	for _, l := range lines {
		if _, err := u.peer.Write([]byte(l + "\r\n")); err != nil {
			return err
		}
	}
	return nil
}

// Lines are the lines the Mac has sent the bar so far, in order.
func (u *USB) Lines() [][]byte {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.got)
}

// ErrNoLine is an Offer or a Set that didn't come in time.
var ErrNoLine = errors.New("devsim: the bar got no such line in time")

// Offer is the next valid prov_offer the bar got, waiting up to within for
// it.
func (u *USB) Offer(within time.Duration) (*provision.HostOffer, error) {
	o, ok := wait(u.offers, within)
	if !ok {
		return nil, fmt.Errorf("%w: a prov_offer in %v", ErrNoLine, within)
	}
	return o, nil
}

// Set is the prov_set the bar took, waiting up to within for it; 0 doesn't
// wait. It takes one: it answers ok, and reads nothing more.
func (u *USB) Set(within time.Duration) (*provision.Set, error) {
	s, ok := wait(u.sets, within)
	if !ok {
		return nil, fmt.Errorf("%w: a prov_set in %v", ErrNoLine, within)
	}
	return s, nil
}

// wait is the next of c, waiting up to within for it; one there already
// comes first, even with no wait.
func wait[T any](c <-chan T, within time.Duration) (T, bool) {
	select {
	case v := <-c:
		return v, true
	default:
	}
	select {
	case v := <-c:
		return v, true
	case <-time.After(within):
		var zero T
		return zero, false
	}
}

// Close stops the bar and closes the pty.
func (u *USB) Close() error {
	var err error
	u.closeOnce.Do(func() {
		close(u.stop)
		err = errors.Join(u.raw.Close(), u.tty.Close(), u.peer.Close())
	})
	return err
}

// ProvisioningFixtures is the pairing contract's folder,
// internal/link/testdata/provisioning, found from this file's place in the
// source tree: devsim is only for tests, which run in it.
func ProvisioningFixtures() (string, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return "", errors.New("devsim: can't find its source, for the provisioning fixtures")
	}
	dir := filepath.Join(filepath.Dir(file), "..", "testdata", "provisioning")
	if _, err := os.Stat(dir); err != nil {
		return "", fmt.Errorf("devsim: the provisioning fixtures: %w", err)
	}
	return dir, nil
}
