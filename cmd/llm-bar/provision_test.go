package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/link/provision"
)

// provFixtures is the provisioning contract, copied with the link
// (internal/link/testdata/provisioning/README.md).
var provFixtures = filepath.Join(linkFixtures, "provisioning")

// llmBarIn runs the CLI as a process like llmBar, with stdin.
func llmBarIn(t *testing.T, stdin string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	cmd.Stdin = strings.NewReader(stdin)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.ExitCode()
	case err != nil:
		t.Fatal(err)
	}
	return out.String(), errOut.String(), code
}

// provLine is a provisioning fixture's line, its newline included.
func provLine(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(provFixtures, file))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// A ptyDevice is a device at the far side of a pty that `provision --port`
// opens: the fake at the serial port (seam S1-1). It's devsim's USB side,
// where it moved from here in phase 3's 4.1: it pairs in two steps, as the
// firmware does (internal/link/testdata/provisioning/README.md, task
// 17.0g).
type ptyDevice struct {
	*devsim.USB
	tty string
}

// newPtyDevice opens the pty and starts the device on its far side.
func newPtyDevice(t *testing.T, autoBoot bool) *ptyDevice {
	t.Helper()
	return newPtyDeviceAs(t, autoBoot, false)
}

// newPairedPtyDevice is a ptyDevice that starts paired (task 17.4g): it
// writes no prov_hello and ignores every line until a pair_again. Its owner
// then holds BOOT on PAIR AGAIN? at once, and it restarts unpaired, in
// pairing mode, with the fixture device's key, a new one.
func newPairedPtyDevice(t *testing.T, autoBoot bool) *ptyDevice {
	t.Helper()
	return newPtyDeviceAs(t, autoBoot, true)
}

func newPtyDeviceAs(t *testing.T, autoBoot, paired bool) *ptyDevice {
	t.Helper()
	u, err := devsim.OpenUSB(devsim.USBOptions{AutoBoot: autoBoot, Paired: paired})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { u.Close() })
	return &ptyDevice{USB: u, tty: u.Port}
}

// lines are the lines provision has sent the device so far.
func (d *ptyDevice) lines() [][]byte { return d.Lines() }

// offer is the offer the device got, waiting up to 10 s for it.
func (d *ptyDevice) offer(t *testing.T) *provision.HostOffer {
	t.Helper()
	o, err := d.Offer(10 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// fakeDevice is a ptyDevice whose owner holds BOOT as soon as the offer
// shows: for `provision --yes`, which asks nothing on the Mac.
func fakeDevice(t *testing.T) *ptyDevice { return newPtyDevice(t, true) }

// provArgs are the arguments and stdin for `provision --yes` of the four
// networks in the fixture prov_set-4-networks (a passphrase, an iPhone
// hotspot, a 64-hex key, an open network), at --host studio-mac.local, with
// no --port or --name; and those networks.
func provArgs(t *testing.T) (args []string, stdin string, nets []provision.Network) {
	t.Helper()
	m, err := provision.ParseTool(bytes.TrimSuffix(provLine(t, "to-device/valid/prov_set-4-networks.txt"), []byte("\n")))
	if err != nil {
		t.Fatal(err)
	}
	nets = m.(*provision.Set).WiFi
	args = []string{"provision", "--yes", "--host", "studio-mac.local", "--wifi-pass-stdin"}
	for _, n := range nets {
		args = append(args, "--wifi-ssid", n.SSID)
		stdin += n.Pass + "\n"
	}
	return args, stdin, nets
}

// TestProvisionOverPty pairs a device over the CLI, against the pty fake
// (R9.8): each --wifi-ssid's password is the stdin line in the same place,
// and no password is ever printed or stored. With no --name the device is
// bar-01 (R9.9), the prov_set has serve's port, 2278 (R9.9), and llm-bar's
// own host key, made on first use in ~/.config/llm-bar, and devices.toml
// gets the fixture device's key.
func TestProvisionOverPty(t *testing.T) {
	args, stdin, nets := provArgs(t)
	noPassword := func(t *testing.T, where, s string) {
		t.Helper()
		for _, n := range nets {
			if n.Pass != "" && strings.Contains(s, n.Pass) {
				t.Errorf("%s holds the password of %q", where, n.SSID)
			}
		}
	}

	home := newHome(t)
	dir := configDirOf(home)
	dev := fakeDevice(t)
	stdout, stderr, code := llmBarIn(t, stdin, append(args, "--port", dev.tty)...)
	noPassword(t, "stdout", stdout)
	noPassword(t, "stderr", stderr)
	if code != 0 {
		t.Fatalf("provision: exit %d, stderr %q", code, stderr)
	}

	pub, err := os.ReadFile(filepath.Join(dir, "host_ed25519.pub"))
	if err != nil {
		t.Fatalf("the host key's public half: %v", err)
	}
	offer := dev.offer(t)
	if offer.Name != "bar-01" || offer.Host != "studio-mac.local" || offer.Port != 2278 || offer.HostKey+"\n" != string(pub) {
		t.Errorf("the prov_offer is for %s at %s:%d with host key %s; want bar-01 at studio-mac.local:2278 with %s", offer.Name, offer.Host, offer.Port, offer.HostKey, pub)
	}
	set := gotSet(t, dev)
	if !slices.Equal(set.WiFi, nets) {
		t.Errorf("the prov_set has %d networks, not the four in order", len(set.WiFi))
	}
	if set.HostKey != offer.HostKey {
		t.Errorf("the prov_set's host key is %s; want the offer's, %s", set.HostKey, offer.HostKey)
	}

	data, err := os.ReadFile(filepath.Join(dir, "devices.toml"))
	if err != nil {
		t.Fatal(err)
	}
	noPassword(t, "devices.toml", string(data))
	// The fixture device's key; its fingerprint is the config fixtures' README's.
	const devFP = "SHA256://a7FlX9Y4t0WSS+W8ANyY4w+5+axSEVbGzNXp6txjY"
	devs, err := devices.Load(filepath.Join(dir, "devices.toml"))
	if err != nil || len(devs) != 1 || devs[0].Name != "bar-01" || devs[0].Fingerprint() != devFP {
		t.Errorf("devices.toml holds %v (%v); want bar-01 with the fixture device's key", devs, err)
	}
	if !strings.Contains(stdout, devFP) {
		t.Error("stdout doesn't give the device's full fingerprint")
	}
	if key, _, _, _, err := ssh.ParseAuthorizedKey(pub); err != nil || !strings.Contains(stdout, ssh.FingerprintSHA256(key)) {
		t.Errorf("stdout doesn't give the host key's full fingerprint (%v)", err)
	}
	// The device pairs on a 1 s BOOT hold (R9.7, lane goldens' note on 15.2): a press cancels.
	if !strings.Contains(stdout, "hold BOOT on it for 1 s") || strings.Contains(stdout, "press BOOT") {
		t.Errorf("stdout tells the owner %q; want it to say to hold BOOT for 1 s", stdout)
	}
	for path, want := range map[string]os.FileMode{
		dir:                                    0o700,
		filepath.Join(dir, "host_ed25519"):     0o600,
		filepath.Join(dir, "host_ed25519.pub"): 0o644,
	} {
		fi, err := os.Stat(path)
		switch {
		case err != nil:
			t.Errorf("%s: %v; want mode %v", path, err, want)
		case fi.Mode().Perm() != want:
			t.Errorf("%s: mode %v; want %v", path, fi.Mode().Perm(), want)
		}
	}

	// A flag can't carry a password, and the refusal doesn't echo it.
	const flagPass = "correct-horse-battery"
	stdout, stderr, code = llmBarIn(t, "", "provision", "--port", dev.tty, "--wifi-ssid", "HomeNet-2G", "--wifi-pass", flagPass)
	if code != 2 {
		t.Errorf("--wifi-pass: exit %d; want 2, an unknown flag", code)
	}
	if strings.Contains(stdout, flagPass) || strings.Contains(stderr, flagPass) {
		t.Errorf("the refusal of --wifi-pass echoes the password:\nstdout %q\nstderr %q", stdout, stderr)
	}
}

// gotSet is the prov_set the fake device got. provision exits 0 only after
// the device's answer, which the fake sends after the prov_set, so it's
// there by then.
func gotSet(t *testing.T, dev *ptyDevice) *provision.Set {
	t.Helper()
	set, err := dev.Set(0)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

// A provRun is `llm-bar provision` running as a process, in a session of
// its own: its controlling terminal, which it opens as /dev/tty to ask the
// owner, is the test's pty, or none. Its stdin is the passwords.
type provRun struct {
	cmd            *exec.Cmd
	stdout, stderr bytes.Buffer // read only after wait
	term           *termLog     // what it wrote on its terminal
	termIn         *os.File     // the owner's side of the terminal: what they type
	done           chan struct{}
	code           int
}

// A termLog is what the owner's terminal shows, as it comes.
type termLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *termLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// startProvision starts `llm-bar provision` with args and stdin. With
// terminal, it has a terminal to ask on; without, it has none.
func startProvision(t *testing.T, terminal bool, stdin string, args ...string) *provRun {
	t.Helper()
	r := &provRun{term: &termLog{}, done: make(chan struct{})}
	r.cmd = exec.Command(os.Args[0], args...)
	r.cmd.Env = append(os.Environ(), runMainEnv+"=1")
	r.cmd.Stdin = strings.NewReader(stdin)
	r.cmd.Stdout, r.cmd.Stderr = &r.stdout, &r.stderr
	r.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} // never the terminal the tests run in
	if terminal {
		owner, tty, err := pty.Open()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { owner.Close(); tty.Close() })
		r.termIn = owner
		r.cmd.ExtraFiles = []*os.File{tty}
		r.cmd.SysProcAttr.Setctty, r.cmd.SysProcAttr.Ctty = true, 3 // the child's fd 3: ExtraFiles[0]
		go func() {
			b := make([]byte, 256)
			for {
				n, err := owner.Read(b)
				r.term.mu.Lock()
				r.term.buf.Write(b[:n])
				r.term.mu.Unlock()
				if err != nil {
					return
				}
			}
		}()
	}
	if err := r.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.cmd.Process.Kill(); <-r.done })
	go func() {
		err := r.cmd.Wait()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			r.code = exit.ExitCode()
		}
		close(r.done)
	}()
	return r
}

// wait waits up to 20 s for provision to exit, and returns its exit code.
func (r *provRun) wait(t *testing.T) int {
	t.Helper()
	select {
	case <-r.done:
		return r.code
	case <-time.After(20 * time.Second):
		t.Fatalf("provision didn't exit in 20 s; stdout %q, terminal %q", r.stdout.String(), r.term.String())
		return 0
	}
}

// waitTerm waits up to 10 s for the owner's terminal to show want.
func (r *provRun) waitTerm(t *testing.T, want string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if strings.Contains(r.term.String(), want) {
			return
		}
		select {
		case <-r.done:
			t.Fatalf("provision exited (%d) before its terminal showed %q: terminal %q, stdout %q, stderr %q",
				r.code, want, r.term.String(), r.stdout.String(), r.stderr.String())
		default:
		}
	}
	t.Fatalf("the terminal never showed %q: it shows %q", want, r.term.String())
}

// TestProvisionAsksBeforePasswords pairs in two steps (task 17.0g, R9.7,
// R9.8; ADR 0014's decision 10): provision sends the device a prov_offer,
// with nothing secret, prints both full fingerprints, and once the device
// confirms them with BOOT, asks on the owner's terminal whether they match
// the device's. Only a yes sends the prov_set, which is the only place the
// password from stdin ever goes. "n" ends it with no prov_set. --yes skips
// only that question: the device still needs BOOT before the prov_set goes.
func TestProvisionAsksBeforePasswords(t *testing.T) {
	const pass = "correct-horse-battery" // prov_set.txt's
	const devFP = "SHA256://a7FlX9Y4t0WSS+W8ANyY4w+5+axSEVbGzNXp6txjY"
	args := []string{"provision", "--host", "studio-mac.local", "--wifi-ssid", "HomeNet-2G", "--wifi-pass-stdin"}
	sentSets := func(dev *ptyDevice) (sets, withPass int) {
		for _, l := range dev.lines() {
			if bytes.Contains(l, []byte(`"t":"prov_set"`)) {
				sets++
			}
			if bytes.Contains(l, []byte(pass)) {
				withPass++
			}
		}
		return sets, withPass
	}
	hostFP := func(t *testing.T, home string) string {
		t.Helper()
		pub, err := os.ReadFile(filepath.Join(configDirOf(home), "host_ed25519.pub"))
		if err != nil {
			t.Fatal(err)
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey(pub)
		if err != nil {
			t.Fatal(err)
		}
		return ssh.FingerprintSHA256(key)
	}

	t.Run("n sends nothing secret", func(t *testing.T) {
		home := newHome(t)
		dev := newPtyDevice(t, false)
		r := startProvision(t, true, pass+"\n", append(args, "--port", dev.tty)...)
		offer := dev.offer(t)
		if offer.HostName == "" || offer.Name != "bar-01" {
			t.Errorf("the offer: %+v", offer)
		}
		dev.Boot()
		r.waitTerm(t, "[y/N]")
		if sets, _ := sentSets(dev); sets != 0 {
			t.Fatalf("a prov_set went before the owner answered")
		}
		r.termIn.Write([]byte("n\n"))
		if code := r.wait(t); code == 0 {
			t.Errorf("provision exited 0 on n")
		}
		if sets, withPass := sentSets(dev); sets != 0 || withPass != 0 {
			t.Errorf("after n the device got %d prov_set and %d lines with the password; want none", sets, withPass)
		}
		out := r.stdout.String()
		if !strings.Contains(out, devFP) || !strings.Contains(out, hostFP(t, home)) {
			t.Errorf("stdout doesn't give both full fingerprints: %q", out)
		}
		if devs, err := devices.Load(filepath.Join(configDirOf(home), "devices.toml")); err != nil || len(devs) != 0 {
			t.Errorf("devices.toml holds %v (%v) after n; want no device", devs, err)
		}
	})

	t.Run("y sends the password only in the prov_set", func(t *testing.T) {
		home := newHome(t)
		dev := newPtyDevice(t, false)
		r := startProvision(t, true, pass+"\n", append(args, "--port", dev.tty)...)
		dev.offer(t)
		dev.Boot()
		r.waitTerm(t, "[y/N]")
		r.termIn.Write([]byte("y\n"))
		if code := r.wait(t); code != 0 {
			t.Fatalf("provision: exit %d, stderr %q", code, r.stderr.String())
		}
		if set := gotSet(t, dev); len(set.WiFi) != 1 || set.WiFi[0].Pass != pass {
			t.Errorf("the prov_set holds %+v; want HomeNet-2G and its password", set.WiFi)
		}
		if sets, withPass := sentSets(dev); sets != 1 || withPass != 1 {
			t.Errorf("the device got %d prov_set and %d lines with the password; want the one prov_set alone", sets, withPass)
		}
		devToml, _ := os.ReadFile(filepath.Join(configDirOf(home), "devices.toml"))
		for where, s := range map[string]string{"stdout": r.stdout.String(), "stderr": r.stderr.String(),
			"the terminal": r.term.String(), "devices.toml": string(devToml)} {
			if strings.Contains(s, pass) {
				t.Errorf("%s holds the password", where)
			}
		}
		if devs, err := devices.Load(filepath.Join(configDirOf(home), "devices.toml")); err != nil || len(devs) != 1 || devs[0].Fingerprint() != devFP {
			t.Errorf("devices.toml holds %v (%v); want the fixture device", devs, err)
		}
	})

	t.Run("--yes still needs BOOT", func(t *testing.T) {
		newHome(t)
		dev := newPtyDevice(t, false)
		r := startProvision(t, false, pass+"\n", append([]string{"provision", "--yes"}, append(args[1:], "--port", dev.tty)...)...)
		dev.offer(t)
		time.Sleep(500 * time.Millisecond) // the device shows the offer, and nobody holds BOOT
		if sets, withPass := sentSets(dev); sets != 0 || withPass != 0 {
			t.Fatalf("with --yes and no BOOT, the device got %d prov_set and %d lines with the password; want none", sets, withPass)
		}
		select {
		case <-r.done:
			t.Fatalf("provision exited (%d) before BOOT: stderr %q", r.code, r.stderr.String())
		default:
		}
		dev.Boot()
		if code := r.wait(t); code != 0 {
			t.Fatalf("provision --yes: exit %d, stderr %q", code, r.stderr.String())
		}
		if sets, withPass := sentSets(dev); sets != 1 || withPass != 1 {
			t.Errorf("the device got %d prov_set and %d lines with the password; want the one prov_set alone", sets, withPass)
		}
	})
}

// TestProvisionKeepsHostKeyTakesFreeName pairs the fixture device twice
// (R9.7–R9.9). With bar-01 already paired to another key, the default name
// is bar-02. The second pairing, with the .pub removed in between, gives the
// device the same host key as the first: the key is never replaced, and the
// .pub is written again from it. Added in the lane's review.
func TestProvisionKeepsHostKeyTakesFreeName(t *testing.T) {
	home := newHome(t)
	dir := configDirOf(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	_, other, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := ssh.NewPublicKey(other.Public())
	if err != nil {
		t.Fatal(err)
	}
	devPath := filepath.Join(dir, "devices.toml")
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(otherKey)))
	if err := devices.Add(devPath, devices.Device{Name: "bar-01", Key: key, PublicKey: otherKey, Added: time.Unix(1793470310, 0)}); err != nil {
		t.Fatal(err)
	}
	args, stdin, _ := provArgs(t)

	dev := fakeDevice(t)
	if _, stderr, code := llmBarIn(t, stdin, append(args, "--port", dev.tty)...); code != 0 {
		t.Fatalf("provision: exit %d, stderr %q", code, stderr)
	}
	first := gotSet(t, dev)
	if name := dev.offer(t).Name; name != "bar-02" {
		t.Errorf("the default name with bar-01 taken is %s; want bar-02", name)
	}
	priv, err := os.ReadFile(filepath.Join(dir, "host_ed25519"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "host_ed25519.pub")); err != nil {
		t.Fatal(err)
	}

	dev = fakeDevice(t)
	if _, stderr, code := llmBarIn(t, stdin, append(args, "--port", dev.tty, "--name", "bar-02")...); code != 0 {
		t.Fatalf("provision again: exit %d, stderr %q", code, stderr)
	}
	if second := gotSet(t, dev); second.HostKey != first.HostKey {
		t.Errorf("the second pairing's host key is %s; want the first's, %s", second.HostKey, first.HostKey)
	}
	if again, err := os.ReadFile(filepath.Join(dir, "host_ed25519")); err != nil || !bytes.Equal(again, priv) {
		t.Errorf("host_ed25519 changed between pairings (%v); want it kept", err)
	}
	if pub, err := os.ReadFile(filepath.Join(dir, "host_ed25519.pub")); err != nil || string(pub) != first.HostKey+"\n" {
		t.Errorf("host_ed25519.pub after it was removed: %q (%v); want the host key, %s", pub, err, first.HostKey)
	}
	devs, err := devices.Load(devPath)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range devs {
		names = append(names, d.Name)
	}
	if !slices.Equal(names, []string{"bar-01", "bar-02"}) {
		t.Errorf("devices.toml holds %q; want bar-01 (the other key) and bar-02", names)
	}
}

// TestProvisionPairAgain (S1-1, R9.8 amended, ADR 0020's decision 6, task
// 17.4g): `provision --pair-again` sends a paired device the pair_again
// request and says to hold BOOT on the bar for 1 s; after the device's
// unpaired restart, with a new key, it pairs in the two steps (R9.7), and
// devices.toml's bar-01 is replaced: the device's new key, the fixture
// device's, where the old one was. With "n" at the fingerprints, bar-01 is
// as it was. The old key is the fixtures' bridge key, used here only as
// another ed25519 key.
func TestProvisionPairAgain(t *testing.T) {
	const pass = "correct-horse-battery"
	const oldKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIITD0UXh5rvWrJ9ECHIk1KDIInpniagO0TKg6w/6c/tO"
	const newFP = "SHA256://a7FlX9Y4t0WSS+W8ANyY4w+5+axSEVbGzNXp6txjY" // the fixture device's
	args := []string{"provision", "--pair-again", "--name", "bar-01", "--host", "studio-mac.local", "--wifi-ssid", "HomeNet-2G", "--wifi-pass-stdin"}
	paired := func(t *testing.T) (path, oldFP string) {
		t.Helper()
		home := newHome(t)
		path = filepath.Join(configDirOf(home), "devices.toml")
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(oldKey))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := devices.Add(path, devices.Device{Name: "bar-01", Key: oldKey + " bar-01", PublicKey: key, Added: time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)}); err != nil {
			t.Fatal(err)
		}
		return path, ssh.FingerprintSHA256(key)
	}
	entries := func(t *testing.T, path string) []string {
		t.Helper()
		devs, err := devices.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range devs {
			out = append(out, d.Name+" "+d.Fingerprint())
		}
		return out
	}

	t.Run("paired again", func(t *testing.T) {
		path, _ := paired(t)
		dev := newPairedPtyDevice(t, true)
		stdout, stderr, code := llmBarIn(t, pass+"\n", append(append([]string(nil), args...), "--yes", "--port", dev.tty)...)
		if code != 0 {
			t.Fatalf("provision --pair-again: exit %d, stdout %q, stderr %q", code, stdout, stderr)
		}
		if !strings.Contains(stdout, "Hold BOOT on the bar for 1 s") {
			t.Errorf("stdout %q doesn't say to hold BOOT on the bar for 1 s", stdout)
		}
		if lines := dev.lines(); len(lines) == 0 || !bytes.Equal(lines[0], bytes.TrimSuffix(provLine(t, "to-device/valid/pair_again.txt"), []byte("\n"))) {
			t.Errorf("the device's first line is %q; want the pair_again request", lines)
		}
		if got, want := entries(t, path), []string{"bar-01 " + newFP}; !slices.Equal(got, want) {
			t.Errorf("devices.toml holds %q; want %q, the new key in the old one's place", got, want)
		}
	})

	t.Run("n leaves it as it was", func(t *testing.T) {
		path, oldFP := paired(t)
		dev := newPairedPtyDevice(t, false)
		r := startProvision(t, true, pass+"\n", append(append([]string(nil), args...), "--port", dev.tty)...)
		dev.offer(t)
		dev.Boot()
		r.waitTerm(t, "[y/N]")
		if _, err := r.termIn.WriteString("n\n"); err != nil {
			t.Fatal(err)
		}
		if code := r.wait(t); code == 0 {
			t.Errorf("provision exited 0 after n; want an error")
		}
		if got, want := entries(t, path), []string{"bar-01 " + oldFP}; !slices.Equal(got, want) {
			t.Errorf("devices.toml holds %q after n; want %q, as it was", got, want)
		}
	})
}
