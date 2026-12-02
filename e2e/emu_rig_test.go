package e2e

import (
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/internal/surface"
)

// The firmware end-to-end tests (seam S1-10) run the real firmware, device/,
// built for ESP-IDF's linux target, in the kit's emulator through the lcd349
// CLI. They need the emulator, so they run only with LLMBAR_EMUTEST=1, after
// `lcd349 build -C device`.

// ownerHome is HOME as the test binary started, before TestMain swaps in a
// temp one. lcd349 alone gets it: it finds ESP-IDF and its Python
// environment under it. Nothing here, in lcd349 or in the firmware reads
// ~/.config/llm-bar.
var ownerHome = os.Getenv("HOME")

// emuClock is the emulator's RTC at first boot, so screens are repeatable.
const emuClock = "2026-10-31T18:15:00Z"

// An emu is one headless instance of the firmware.
type emu struct {
	id  string
	env []string
	// serial is the instance's virtual serial port, a pty: the board's USB
	// console, which `llm-bar provision` opens.
	serial string
}

// serialPort is `lcd349 run`'s line naming the instance's serial port.
var serialPort = regexp.MustCompile(`serial port:\s+(\S+)`)

// emuNet is the Wi-Fi network the tests put in the instance's range, and
// provision gives the device: the fixtures' emulator network
// (internal/link/testdata/provisioning/to-device/valid/prov_set-emu.txt,
// after prov_offer-ip-host.txt's offer).
const (
	emuSSID = "lcd349-emu"
	emuPass = "emulator-pass"
)

// newEmu starts the firmware in a fresh headless instance, with empty
// storage (so unpaired) and on USB power, and stops it when the test ends.
// Its instance directory is a short temp path, for the control socket
// (macOS's 104 bytes).
func newEmu(t *testing.T) *emu {
	t.Helper()
	return startEmu(t, "")
}

// newEmuStored is newEmu with storage that holds only setup, a setup line,
// in llm-bar's namespace: a device that restarts with no host stored but
// keeps the setup it stored, as the pairing scene's `unpaired` event is
// (testdata/screens/README.md). It's unpaired, so it shows pairing mode in
// the stored setup's theme (app.c's render).
//
// The storage is the kit's emulated NVS, which the instance reads from
// --storage: one file per namespace, named ns-<the namespace in hex>.kv,
// holding "L349KV1\n", the namespace's length and name, then each entry's
// key length, key, type (1, a string), its value's length (4 bytes, little
// endian) and value (lcd349-kit v0.1.0's components/lcd349/src/emu/kv_file.c).
func newEmuStored(t *testing.T, setup string) *emu {
	t.Helper()
	dir, err := os.MkdirTemp("", "lbkv")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	const ns, key = "llmbar", "setup"
	b := []byte("L349KV1\n")
	b = append(b, byte(len(ns)))
	b = append(b, ns...)
	b = append(b, byte(len(key)))
	b = append(b, key...)
	b = append(b, 1)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(setup)))
	b = append(b, setup...)
	if err := os.WriteFile(filepath.Join(dir, "ns-"+hex.EncodeToString([]byte(ns))+".kv"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return startEmu(t, dir)
}

// startEmu starts an instance: with empty storage if storage is "", or else
// with the storage in that directory.
func startEmu(t *testing.T, storage string) *emu {
	t.Helper()
	if os.Getenv("LLMBAR_EMUTEST") != "1" {
		t.Skip("set LLMBAR_EMUTEST=1 to run the emulator")
	}
	inst, err := os.MkdirTemp("", "lbemu")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(inst) })
	e := &emu{id: "llmbar-e2e"}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "HOME=") && !strings.HasPrefix(kv, "LCD349_INSTANCES=") && !strings.HasPrefix(kv, "LLMBAR_FETCH_URL=") {
			e.env = append(e.env, kv)
		}
	}
	e.env = append(e.env, "HOME="+ownerHome, "LCD349_INSTANCES="+inst)
	device, err := filepath.Abs(filepath.Join("..", "device"))
	if err != nil {
		t.Fatal(err)
	}
	keep := []string{"--wipe"}
	if storage != "" {
		keep = []string{"--storage", storage}
	}
	args := append([]string{"run", "-C", device, "--no-build", "--headless", "--detach"}, keep...)
	out, err := e.lcd349(append(args, "--usb", "--clock", emuClock, "--id", e.id)...)
	if err != nil {
		t.Fatalf("lcd349 run: %v\n%s", err, out)
	}
	if m := serialPort.FindStringSubmatch(out); m != nil {
		e.serial = m[1]
	}
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := e.lcd349("logs", e.id, "-n", "40")
			t.Logf("the firmware's last serial lines:\n%s", logs)
		}
		e.lcd349("stop", e.id)
	})
	return e
}

// lcd349 runs the lcd349 CLI with args, in the instance's environment, and
// gives its combined output.
func (e *emu) lcd349(args ...string) (string, error) {
	cmd := exec.Command("lcd349", args...)
	cmd.Env = e.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// must runs the lcd349 CLI with args and fails the test if it fails.
func (e *emu) must(t *testing.T, args ...string) string {
	t.Helper()
	out, err := e.lcd349(args...)
	if err != nil {
		t.Fatalf("lcd349 %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return out
}

// lint runs the kit's design rules on the screen shown, and fails the test
// with the screen's objects if any is broken.
func (e *emu) lint(t *testing.T) {
	t.Helper()
	if out, err := e.lcd349("lint", e.id); err != nil {
		tree, _ := e.lcd349("tree", e.id)
		t.Fatalf("lcd349 lint: %v\n%s\nthe screen's objects:\n%s", err, out, tree)
	}
}

// inRange puts the tests' Wi-Fi network in the instance's range.
func (e *emu) inRange(t *testing.T) {
	t.Helper()
	e.must(t, "state", e.id, "set", fmt.Sprintf(`wifi.networks=[{"ssid":%q,"password":%q}]`, emuSSID, emuPass))
}

// press presses btn ("boot" or "pwr") for ms.
func (e *emu) press(t *testing.T, btn string, ms int) {
	t.Helper()
	e.must(t, "press", e.id, btn, "--ms", strconv.Itoa(ms))
}

// emuShift moves the recorded arrivals 25 s later for the emulator's rig,
// so a card's minutes hold for the first 30 s of serve's clock from
// fixtureTime, not 5 s: pairing, joining and dialling take seconds, and a
// card is made when a verb comes too. Worked by hand: LTZ1294 is then
// expected at 23:22:30, so from 23:14:00 to 23:14:30 it's due in ⌊8m30s⌋
// to ⌊8m00s⌋ = 8 min, and with the example's walk of 4 m and margin of 1 m
// the owner leaves in 3.
const emuShift = 25 * time.Second

// newEmuRig is a serve for the firmware to pair with: newRig's temp HOME,
// host key, fixturesrv (with the arrivals moved by emuShift) and example
// app, but no pager paired, and serve on 127.0.0.1:2278. In the emulator the firmware's sockets are the Mac's, and
// it dials the port `llm-bar provision` gives it, which is always serve's
// own, 2278 (internal/link/provision's ServePort; there's no flag). So
// this serve can't take 127.0.0.1:0 as the host tests' do; it binds the
// loopback address only.
func newEmuRig(t *testing.T) *rig {
	t.Helper()
	trackSources.Do(statSources)
	home, err := os.MkdirTemp("", "lb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	root := shiftedFixtures(t, emuShift)
	fx, err := fixturesrv.Start(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fx.Close)
	fx.Script(arrivalsURL, fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	fx.Script(disruptionsURL, fixturesrv.Reply{File: "tfl/line_disruption.json"})
	fx.Script(statusURL, fixturesrv.Reply{File: "tfl/tube_status.json"})
	fx.Script("/v1/forecast", fixturesrv.Reply{File: "openmeteo/hourly.json"})
	host, err := surface.HostKey(filepath.Join(home, ".config", "llm-bar"))
	if err != nil {
		t.Fatal(err)
	}
	r := &rig{home: home, root: root, fx: fx, host: host.PublicKey(), stderr: &syncBuffer{}}
	// The device's own offline fetch (setup's offline URL) goes to fixturesrv's
	// copy of the Countdown feed, never to TfL (R13.1).
	countdown, err := os.ReadFile(filepath.Join("..", "testdata", "tfl", "countdown.json"))
	if err != nil {
		t.Fatal(err)
	}
	r.fixture(t, "tfl/countdown.json", countdown)
	r.writeEmuApp(t, nil)
	return r
}

// writeEmuApp writes the example app for the emulator's serve: writeApp's,
// listening on 127.0.0.1:2278, with setup's offline URL on fixturesrv; then
// edit, if set.
func (r *rig) writeEmuApp(t *testing.T, edit func(string) string) {
	t.Helper()
	r.app = r.writeApp(t, func(app string) string {
		app = replaceOnce(t, app, `listen = "127.0.0.1:0"`, `listen = "127.0.0.1:2278"`)
		app = regexp.MustCompile(`(?m)^url\s*=\s*"https://countdown\.api\.tfl\.gov\.uk/[^"]*"$`).
			ReplaceAllString(app, `url = "`+r.fx.URL+`/tfl/countdown.json"`)
		if edit != nil {
			app = edit(app)
		}
		return app
	})
	if b, err := os.ReadFile(r.app); err != nil || !strings.Contains(string(b), "/tfl/countdown.json\"") ||
		strings.Contains(string(b), "countdown.api.tfl.gov.uk") {
		t.Fatalf("the app's offline URL isn't fixturesrv's (%v)", err)
	}
}

// updateGoldens rewrites every golden a test reaches from its run, and still
// fails it: `LLMBAR_EMUTEST=1 go test ./e2e -run TestEmuScreensMatchGoldens -update`.
var updateGoldens = flag.Bool("update", false, "rewrite e2e/goldens/ from this run (the test still fails: look at them, then run again)")

// goldenPath is where a screen's golden in a theme is: platform's in
// e2e/goldens/ itself, under the names tools/media/compose.py reads for the
// README's images (`make media`), and each other theme's in
// e2e/goldens/<theme>/.
func goldenPath(theme, name string) string {
	if theme == "platform" {
		return filepath.Join("goldens", name+".png")
	}
	return filepath.Join("goldens", theme, name+".png")
}

// matchGolden checks the screen shown, in theme, against its golden
// (goldenPath). Once the display is idle, it takes screenshots until one
// equals the golden pixel for pixel, for at most d, so a screen still being
// drawn isn't taken for it. A golden that doesn't exist yet, or every golden
// with -update, is written from a screenshot taken at d, and the test fails:
// a golden is made by the code it checks, so it's no evidence until a person
// has looked at it. It's taken at d, not at once, because the screen just
// after a setup can still be its credits, for 3 s: the map theme, whose text
// the walk can't wait for, had its off and start goldens written as the
// credits that way (task 9f.4). A mismatch keeps the last screenshot in a
// temp directory and names it.
//
// The kit's lint runs first, as phase 1's did, though it sees only the one
// canvas every screen but a pairing's confirmation is drawn on (phase 2's
// D25, R7.5, which amends phase 1's R2.1): the layout's own touch targets
// are checked on the host (S2-1) and by taps in the emulator (S1-14, S1-10).
func (e *emu) matchGolden(t *testing.T, theme, name string, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	e.lint(t)
	e.must(t, "wait", e.id, "--idle", "300", "--timeout", "5000")
	dir, err := os.MkdirTemp("", "lbshot")
	if err != nil {
		t.Fatal(err)
	}
	got := filepath.Join(dir, theme+"-"+name+".png")
	golden := goldenPath(theme, name)
	_, err = os.Stat(golden)
	writing := errors.Is(err, os.ErrNotExist) || *updateGoldens
	if writing {
		time.Sleep(time.Until(deadline))
	}
	for {
		e.must(t, "shot", e.id, "-o", got)
		if writing {
			b, err := os.ReadFile(got)
			if err == nil {
				err = os.MkdirAll(filepath.Dir(golden), 0o755)
			}
			if err == nil {
				err = os.WriteFile(golden, b, 0o644)
			}
			os.RemoveAll(dir)
			if err != nil {
				t.Fatal(err)
			}
			t.Errorf("wrote golden %s from this run (it was missing, or -update): look at it, then run again", golden)
			return
		}
		diff := pngDiff(t, golden, got)
		if diff == "" {
			os.RemoveAll(dir)
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("the screen isn't %s: %s; this run's is %s", golden, diff, got)
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// pngDiff compares two PNGs pixel for pixel and says how they differ, or
// "" if they don't.
func pngDiff(t *testing.T, a, b string) string {
	t.Helper()
	ia, ib := readPNG(t, a), readPNG(t, b)
	if ia.Bounds() != ib.Bounds() {
		return fmt.Sprintf("its size is %v, not %v", ib.Bounds(), ia.Bounds())
	}
	n, first := 0, image.Point{}
	for y := ia.Bounds().Min.Y; y < ia.Bounds().Max.Y; y++ {
		for x := ia.Bounds().Min.X; x < ia.Bounds().Max.X; x++ {
			r1, g1, b1, a1 := ia.At(x, y).RGBA()
			r2, g2, b2, a2 := ib.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
				if n == 0 {
					first = image.Pt(x, y)
				}
				n++
			}
		}
	}
	if n > 0 {
		return fmt.Sprintf("%d pixels differ, the first at %v", n, first)
	}
	return ""
}

// onlyArrival cuts the rig's tfl/arrivals_1.json to the one vehicle's
// arrival, so the board holds one card, which fits the screen.
func (r *rig) onlyArrival(t *testing.T, vehicle string) {
	t.Helper()
	path := filepath.Join(r.root, "tfl", "arrivals_1.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var entries []map[string]any
	if err := json.Unmarshal(b, &entries); err != nil {
		t.Fatal(err)
	}
	var kept []map[string]any
	for _, e := range entries {
		if e["vehicleId"] == vehicle {
			kept = append(kept, e)
		}
	}
	if len(kept) != 1 {
		t.Fatalf("arrivals_1.json has %d arrivals of %s; want 1", len(kept), vehicle)
	}
	out, err := json.Marshal(kept)
	if err != nil {
		t.Fatal(err)
	}
	r.fixture(t, "tfl/arrivals_1.json", out)
}

// provision pairs the instance with r's serve, in two steps (task 17.0g):
// `llm-bar provision --yes` on its serial port, as pager-01 (the example's
// [surface] device), on the tests' network, dialling 127.0.0.1. When the
// device shows the prov_offer, BOOT is held 1.2 s through lcd349, which
// confirms it; --yes skips only the question on the Mac, so provision then
// sends the prov_set. It fails the test unless provision exits 0.
func (e *emu) provision(t *testing.T, r *rig) {
	t.Helper()
	if e.serial == "" {
		t.Fatal("lcd349 run didn't name the instance's serial port")
	}
	cmd := exec.Command(llmBar, "provision", "--yes", "--port", e.serial, "--name", "pager-01",
		"--wifi-ssid", emuSSID, "--wifi-pass-stdin", "--host", "127.0.0.1")
	cmd.Env = append(os.Environ(), "HOME="+r.home)
	cmd.Stdin = strings.NewReader(emuPass + "\n")
	var out syncBuffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		cmd.Process.Kill()
		<-done
		if t.Failed() {
			t.Logf("llm-bar provision's output:\n%s", &out)
		}
	})
	e.waitText(t, "PAIR WITH", 30*time.Second)
	e.lint(t)
	// The owner compares the two fingerprints provision prints with the
	// device's (R9.7): the device shows both, in full.
	for _, want := range []struct{ printed, shown string }{
		{`The pager's key:\s+(SHA256:\S+)`, "DEV "},
		{`The bridge's key:\s+(SHA256:\S+)`, "HOST "},
	} {
		m := regexp.MustCompile(want.printed).FindStringSubmatch(out.String())
		if m == nil {
			t.Fatalf("llm-bar provision printed no %q:\n%s", want.printed, &out)
		}
		e.waitText(t, want.shown+m[1], 5*time.Second)
	}
	// The hold confirms the offer at 1 s; provision then sends the prov_set,
	// and the device stores it and restarts 250 ms later, which can end the
	// press's connection first (EOF): provision's exit is the check.
	if out, err := e.lcd349("press", e.id, "boot", "--ms", "1200"); err != nil {
		t.Logf("lcd349 press boot: %v (the device restarting as it pairs)\n%s", err, out)
	}
	select {
	case err := <-done:
		done <- err
		if err != nil {
			t.Fatalf("llm-bar provision: %v\n%s", err, &out)
		}
	case <-time.After(45 * time.Second):
		t.Fatalf("llm-bar provision didn't finish within 45 s:\n%s", &out)
	}
	e.waitRestartedPaired(t)
}

// waitRestartedPaired waits until the instance, restarting after its
// pairing's ok, has booted paired. provision exits on the ok, and the device
// restarts 250 ms later; since the two steps (task 17.0g) that can be after
// the BOOT press has returned, and lcd349 can't reach an instance while it
// restarts (EOF). So each try that fails is tried again, for up to 30 s. The
// serial log spans both boots; the first said "boot: unpaired".
func (e *emu) waitRestartedPaired(t *testing.T) {
	t.Helper()
	var out string
	var err error
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if out, err = e.lcd349("wait", e.id, "--log", "pump: boot: paired", "--since", "0", "--timeout", "5000"); err == nil {
			return
		}
	}
	t.Fatalf("the instance didn't boot paired within 30 s of pairing: %v\n%s", err, out)
}

// waitLog waits until a serial line matching the extended regexp re comes,
// counting from line since (lcd349 state's "next line"; 0 for the start),
// and gives it. It fails the test if none does within d.
func (e *emu) waitLog(t *testing.T, re string, since int, d time.Duration) string {
	t.Helper()
	out, err := e.lcd349("wait", e.id, "--log", re, "--since", strconv.Itoa(since), "--timeout", strconv.FormatInt(d.Milliseconds(), 10))
	if err != nil {
		t.Fatalf("no serial line matching %q within %v: %v\n%s", re, d, err, out)
	}
	return out
}

// pairedOff is a fresh instance paired with a serve on the example app,
// started at fixtureTime with no session, once the device shows the off
// screen (lane controls' off card: phase 2's R1.1, R3.1). Each edit, if
// set, changes the rig before serve starts.
func pairedOff(t *testing.T, edits ...func(*rig)) (*emu, *rig) {
	t.Helper()
	return pairedOffServing(t, nil, edits...)
}

// pairedOffServing is pairedOff with serve given args too, made once the
// rig is.
func pairedOffServing(t *testing.T, args func(*rig) []string, edits ...func(*rig)) (*emu, *rig) {
	t.Helper()
	e := newEmu(t)
	e.inRange(t)
	e.waitUnpaired(t)
	r := newEmuRig(t)
	for _, edit := range edits {
		edit(r)
	}
	e.provision(t, r)
	more := []string{}
	if args != nil {
		more = args(r)
	}
	r.serve(t, append([]string{"--clock", fixtureTime}, more...)...)
	e.waitShown(t, 30*time.Second, "travel-bar is off")
	return e, r
}

// waitConnected waits until status says pager-01 is connected to r's serve,
// which it counts only after a hello it answered with setup, the time and
// the cards, and fails the test if it isn't within d.
func (r *rig) waitConnected(t *testing.T, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		stdout, _, code := r.llmBarCLI(t, "status", "--json")
		var st struct {
			Devices []struct {
				Name      string `json:"name"`
				Connected bool   `json:"connected"`
			} `json:"devices"`
		}
		if code == 0 && json.Unmarshal([]byte(stdout), &st) == nil {
			for _, dev := range st.Devices {
				if dev.Name == "pager-01" && dev.Connected {
					return
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("pager-01 didn't connect to serve within %v; status: %s", d, stdout)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// emuProfile writes the rig's profile, testProfile with its [display] theme,
// for serve's --profile, and gives its path. The profile's other display
// keys are the example app's defaults.
func (r *rig) emuProfile(t *testing.T, theme string) string {
	t.Helper()
	return r.writeProfile(t, testProfile+"\n[display]\ntheme = \""+theme+"\"\n")
}

// setTheme rewrites the profile with theme and has serve reload it, as the
// setup page does after a save (D32), and fails the test unless serve takes
// it. Serve then sends the device a setup naming the theme, the time and
// the current cards (surface.Setup): the setup's credits show for 3 s, and
// the device goes back to its first screen. It gives when the reload was
// asked for.
func (r *rig) setTheme(t *testing.T, theme string) time.Time {
	t.Helper()
	r.emuProfile(t, theme)
	at := time.Now()
	if reply := r.reload(t); !reply.OK {
		t.Fatalf("reload with the theme %s: %+v; want ok", theme, reply)
	}
	return at
}

// pairedWithBoard is pairedOff with the arrivals cut to LTZ1294's, then a
// one-hour session started with `llm-bar on` (the example app is off until
// one runs: phase 2's R1.1), once the board shows its row
// (TestEmuPairsAndShowsBoard's steps).
//
// The row is TestServeSendsBoardCardFromFixture's bus in phase 2's cells: the
// badge 453, its destination, the walk icon with the minutes to leave, and
// the minutes it's due. With the arrivals moved by emuShift, it's due in 8
// for the first 30 s of serve's clock (worked by hand at emuShift). The walk
// icon's 3 isn't looked for here: a lone digit is also in the strip's clock,
// so TestEmuPairsAndShowsBoard looks for it on the row (dotScreen.between).
func pairedWithBoard(t *testing.T) (*emu, *rig) {
	t.Helper()
	e, r := pairedOff(t, func(r *rig) { r.onlyArrival(t, "LTZ1294") })
	r.on(t, "--for", "1h")
	e.waitShown(t, 30*time.Second, "453", "Marylebone", "8 min")
	return e, r
}

// waitText waits until text shows on the screen in LVGL's own labels, as
// confirming a pairing still draws it (phase 2's ui.c; every other screen is
// the canvas: waitShown), and fails the test with the UI's object tree if it
// doesn't within d.
func (e *emu) waitText(t *testing.T, text string, d time.Duration) {
	t.Helper()
	out, err := e.lcd349("wait", e.id, "--text", text, "--timeout", strconv.FormatInt(d.Milliseconds(), 10))
	if err != nil {
		tree, _ := e.lcd349("tree", e.id)
		t.Fatalf("%q didn't show within %v: %v\n%s\nthe screen's objects:\n%s", text, d, err, out, tree)
	}
}
