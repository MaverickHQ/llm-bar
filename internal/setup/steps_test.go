package setup_test

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/device"
	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/doctor"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/secrets"
	"github.com/MaverickHQ/llm-bar/internal/setup"
	"github.com/MaverickHQ/llm-bar/internal/share"
	"github.com/MaverickHQ/llm-bar/internal/surface"
)

// The Setup line's stations (S2-2; D38, D39): GET /api/setup, worked out
// from the files and the bar on every call. Its answers are recorded in
// testdata/answers/, written by hand from D39's table, and each test here
// checks the server answers its recording exactly: steps.test.mjs (S3-4)
// runs the page's own logic over the same files, so they can't drift from
// what the server says.

// newcomerConfig is the setup page for a newcomer, in a new empty HOME: the
// app outside it, as the share folder's is, fetching from a fixturesrv; the
// profile and the secrets file where setup puts them, in
// ~/.config/llm-bar; and serve's control socket where serve makes it,
// which nothing answers.
func newcomerConfig(t *testing.T) (setup.Config, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".config", "llm-bar")
	cfg := exampleConfig(t, startFixtures(t), filepath.Join(dir, "travel-bar.toml"), filepath.Join(dir, "secrets.toml"))
	cfg.Ctl = filepath.Join(home, ".local", "state", "llm-bar", "ctl.sock")
	shipped, err := os.ReadFile(shippedModels)
	if err != nil {
		t.Fatal(err)
	}
	besideApp(t, cfg.App, string(shipped)) // as the share folder ships it (D41)
	return cfg, home
}

// getSetup is GET /api/setup's answer, and its body.
func getSetup(t *testing.T, p *page) (setup.SetupAnswer, string) {
	t.Helper()
	resp := p.send(http.MethodGet, "/api/setup", "", nil)
	var a setup.SetupAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(text(resp)), &a) != nil {
		t.Fatalf("GET /api/setup: %s %.300q; want 200 and the stations", resp.Status, text(resp))
	}
	return a, text(resp)
}

// recorded checks that got is the answer recorded in
// testdata/answers/<name>.json, which steps.test.mjs reads.
func recorded(t *testing.T, name string, got setup.SetupAnswer) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "answers", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var want setup.SetupAnswer
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatalf("testdata/answers/%s.json: %v", name, err)
	}
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("GET /api/setup:\n%s\nwant testdata/answers/%s.json's:\n%s", g, name, w)
	}
}

// filesUnder are the files under dir, by their paths from it.
func filesUnder(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			out = append(out, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestSetupFirstRun (S2-2; R1.1, D38): on an empty HOME, with no profile,
// no key and no paired bar, GET /api/setup answers first_run, so the page
// opens on the Setup line, and its first station not done is This Mac: no
// check has made llm-bar's folder or the Mac's key yet. Asking makes
// nothing: HOME is still empty.
func TestSetupFirstRun(t *testing.T) {
	cfg, home := newcomerConfig(t)
	p := openPage(t, cfg)

	got, _ := getSetup(t, p)
	if !got.FirstRun {
		t.Errorf("GET /api/setup on an empty HOME: first_run false; want true")
	}
	first := ""
	for _, st := range got.Stations {
		if st.State != setup.StationDone {
			first = st.ID
			break
		}
	}
	if len(got.Stations) == 0 || got.Stations[0].ID != "mac" || first != "mac" {
		t.Errorf("GET /api/setup on an empty HOME: stations %+v; want This Mac, mac, first, and the first not done", got.Stations)
	}
	recorded(t, "first-run", got)
	if files := filesUnder(t, home); len(files) > 0 {
		t.Errorf("GET /api/setup wrote %q under HOME; want nothing", files)
	}
}

// The firewall's probes, as doctor asks them (ADR 0023), by their words.
const (
	fwState    = doctor.FirewallTool + " --getglobalstate"
	fwBlockAll = doctor.FirewallTool + " --getblockall"
)

// macRecording is a recording of the Mac's probes: testdata/mac/'s (phase
// 3's 1.4), or internal/doctor's own.
func macRecording(name string) string {
	if strings.HasPrefix(name, "blockall-") {
		return filepath.Join("..", "doctor", "testdata", name)
	}
	return filepath.Join("..", "..", "testdata", "mac", name)
}

// The firewall's answers: off; and on, blocking all incoming connections,
// which doctor's firewall check fails.
var (
	firewallOff      = map[string]string{fwState: macRecording("firewall-off.txt")}
	firewallBlocking = map[string]string{fwState: macRecording("firewall-on.txt"), fwBlockAll: macRecording("blockall-on.txt")}
)

// macProbes fakes the Mac's probes for the page's doctor (S3-1's boundary)
// until the test ends: the firewall answers its recordings, by its words,
// and any other probe fails; and a dial of serve's port is refused, so it's
// free, unless held, when it answers.
func macProbes(t *testing.T, firewall map[string]string, held bool) {
	t.Helper()
	probe := func(argv ...string) ([]byte, error) {
		if f, ok := firewall[strings.Join(argv, " ")]; ok {
			return os.ReadFile(f)
		}
		return nil, errors.New("not a probe this test answers")
	}
	dial := func(network, address string) (net.Conn, error) {
		if held {
			c, other := net.Pipe()
			other.Close()
			return c, nil
		}
		return nil, &net.OpError{Op: "dial", Net: network, Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	}
	t.Cleanup(setup.SetDoctorProbes(probe, dial))
}

// A stationHome is one prepared HOME of TestSetupStations: the page's
// config for it, and llm-bar's folder there.
type stationHome struct {
	cfg       setup.Config
	home, dir string
}

// writeProfile writes the profile, content, where the page has it.
func (h *stationHome) profile(t *testing.T, content string) {
	t.Helper()
	writeIn(t, h.cfg.Profile, content)
}

// doctorRan runs doctor as `llm-bar doctor` in a Terminal does, with the
// Mac's probes macProbes faked: it makes llm-bar's folder and the Mac's key.
func (h *stationHome) doctorRan(t *testing.T, firewall map[string]string) {
	t.Helper()
	probe := func(argv ...string) ([]byte, error) {
		if f, ok := firewall[strings.Join(argv, " ")]; ok {
			return os.ReadFile(f)
		}
		return nil, errors.New("not a probe this test answers")
	}
	doctor.RunWith(doctor.Env{Home: h.home, App: h.cfg.App, Share: share.Dir(), Profile: h.cfg.Profile,
		Secrets: h.cfg.Secrets, Registry: registry(), Getenv: os.Getenv, Ctl: h.cfg.Ctl}, probe)
	if _, err := os.Stat(filepath.Join(h.dir, surface.HostKeyFile)); err != nil {
		t.Fatalf("doctor didn't make the Mac's key: %v", err)
	}
}

// pairedBars adds each of names to devices.toml, with the fixture bar's key
// for the first, as a pairing does.
func (h *stationHome) pairedBars(t *testing.T, names ...string) {
	t.Helper()
	if err := os.MkdirAll(h.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(fixtureBarKey))
		if err != nil {
			t.Fatal(err)
		}
		if name != names[0] {
			pub = newBarKey(t)
		}
		d := devices.Device{Name: name, Key: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))), PublicKey: pub, Added: time.Now()}
		if err := devices.Add(filepath.Join(h.dir, devices.File), d); err != nil {
			t.Fatal(err)
		}
	}
}

// newBarKey is a new bar's key.
func newBarKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return signer.PublicKey()
}

// agentRunsThis writes the launchd agent, running this binary's serve at
// login, as the page's Run at login writes it (D48).
func (h *stationHome) agentRunsThis(t *testing.T) {
	t.Helper()
	plist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>dev.llm-bar.serve</string>
  <key>ProgramArguments</key>
  <array><string>` + ownBinary(t) + `</string><string>serve</string></array>
</dict>
</plist>
`
	writeIn(t, doctor.AgentPath(h.home), plist)
}

// writeIn writes content to path, mode 0600, making its folders, mode 0700.
func writeIn(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A place with its stop and routes, the example's (the repository names no
// other outside testdata/).
const homePlace = `
[places.home]
tfl_stop  = "490000173RC"
walk      = "4m"
direction = "towards Marylebone"
routes    = ["453", "88"]
`

// TestSetupStations (S2-2; R1.2, R1.3, D39): one prepared HOME per row of
// D39's table, each from an empty one, with doctor's probes of the Mac
// faked (macProbes) and serve's status from a fake control socket. Each
// answers its station's state, done for every row of the table, and the
// station before it as an empty HOME has it (first-run.json): no station's
// state comes from another's work. The Firewall station is listed only
// while doctor's firewall check fails. A station is done only from what
// the profile itself sets, never from the app's example defaults (O-33).
func TestSetupStations(t *testing.T) {
	baseB, err := os.ReadFile(filepath.Join("testdata", "answers", "first-run.json"))
	if err != nil {
		t.Fatal(err)
	}
	var base setup.SetupAnswer
	if err := json.Unmarshal(baseB, &base); err != nil {
		t.Fatal(err)
	}
	baseState := map[string]string{}
	for _, st := range base.Stations {
		baseState[st.ID] = st.State
	}
	linked := func(name, fw string) ctl.DeviceStatus { return ctl.DeviceStatus{Name: name, Connected: true, FW: fw} }
	sent := time.Date(2026, 11, 25, 7, 40, 0, 0, time.UTC)

	for _, tc := range []struct {
		name    string
		station string
		want    string
		// prepare makes the HOME; firewall is the firewall's answers to
		// the page's doctor, off if nil, and held holds serve's port.
		prepare  func(t *testing.T, h *stationHome)
		firewall map[string]string
		held     bool
		// then runs once the page is open.
		then func(t *testing.T, p *page)
		// changes are other stations this row's work changes too, with
		// their states.
		changes map[string]string
		// record is the answer's recording in testdata/answers/, if any.
		record string
	}{
		{name: "This Mac: doctor made its folder and key, and passes", station: "mac", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) { h.doctorRan(t, firewallOff) }},
		{name: "This Mac: another program holds serve's port", station: "mac", want: setup.StationNeedsYou,
			prepare: func(t *testing.T, h *stationHome) { h.doctorRan(t, firewallOff) }, held: true},
		{name: "TfL key: set", station: "tfl", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) {
				if err := secrets.Set(h.cfg.Secrets, secrets.TfL, "tfl-"+"PLANTED-72"); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "AI: No AI", station: "ai", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) { h.profile(t, "[llm]\nprovider = \"none\"\n") }},
		{name: "AI: Claude, a tested model, its terms accepted and its key set", station: "ai", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) {
				h.profile(t, "[llm]\nprovider = \"claude\"\nmodels = { triage = \"claude-opus-5-5\", brief = \"claude-opus-5-5\", ask = \"claude-opus-5-5\" }\naccepted = [\"claude 2026-11-25\"]\n")
				if err := secrets.Set(h.cfg.Secrets, secrets.Place{Table: "llm", Name: "anthropic_api_key"}, "sk-ant-"+"PLANTED-72"); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "AI: Claude, its key set, its terms not accepted", station: "ai", want: setup.StationNeedsYou,
			prepare: func(t *testing.T, h *stationHome) {
				h.profile(t, "[llm]\nprovider = \"claude\"\n")
				if err := secrets.Set(h.cfg.Secrets, secrets.Place{Table: "llm", Name: "anthropic_api_key"}, "sk-ant-"+"PLANTED-72"); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "AI: Claude, its terms accepted, no key", station: "ai", want: setup.StationToDo,
			prepare: func(t *testing.T, h *stationHome) {
				h.profile(t, "[llm]\nprovider = \"claude\"\naccepted = [\"claude 2026-11-25\"]\n")
			}},
		{name: "Stops: a place with its stop and routes", station: "stops", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) { h.profile(t, homePlace) }},
		{name: "Stops: a fourth place, which is wrong (D52)", station: "stops", want: setup.StationNeedsYou,
			prepare: func(t *testing.T, h *stationHome) {
				places := homePlace
				for i, name := range []string{"work", "gym", "pub"} { // the recorded search's stops, as the repository names no other
					places += strings.NewReplacer("home", name, "490000173RC", matchIDs(t, bakerSearch)[i]).Replace(homePlace)
				}
				h.profile(t, places)
			}},
		{name: "Tube lines: two", station: "lines", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) { h.profile(t, "tube_lines = [\"victoria\", \"central\"]\n") }},
		{name: "Tube lines: None, thanks", station: "lines", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) { h.profile(t, "tube_lines = []\n") }},
		{name: "Sessions and look: [session] and [display]; no stops or lines of its own", station: "look", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) {
				h.profile(t, "[session]\ndefault = \"90m\"\nwarn = true\n\n[display]\ntheme = \"platform\"\n")
			}},
		{name: "Sessions and look: a planned session check refuses (7.8's review)", station: "look", want: setup.StationNeedsYou,
			prepare: func(t *testing.T, h *stationHome) {
				h.profile(t, "[session]\ndefault = \"90m\"\nwarn = true\n\n[display]\ntheme = \"platform\"\n\n[[sessions]]\ndays = \"Someday\"\nat = \"07:30\"\nfor = \"1h\"\n")
			}},
		{name: "Flash: a linked bar reports the shipped version", station: "flash", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) {
				h.cfg.Firmware = releaseDir(t, "0.3.0")
				h.pairedBars(t, "bar-01")
				h.cfg.Ctl = serveWithDevices(t, linked("bar-01", "0.3.0"))
			},
			changes: map[string]string{"wifi": setup.StationDone, "pair": setup.StationDone}},
		{name: "Flash: a bar on USB reports the shipped version", station: "flash", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) {
				h.cfg.Firmware = releaseDir(t, "0.1.0") // devsim's hello says 0.1.0, as the provisioning fixtures do
			},
			then: func(t *testing.T, p *page) {
				bar := openBar(t, devsim.USBOptions{})
				pairWith(t, p, bar)
			},
			record: "usb-offer"}, // the offer stays open: Pair's preview is the bar's confirm screen (R1.5)
		{name: "Wi-Fi: the bar is paired and linked", station: "wifi", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) {
				h.cfg.Firmware = releaseDir(t, "0.3.0")
				h.pairedBars(t, "bar-01")
				h.cfg.Ctl = serveWithDevices(t, linked("bar-01", "0.2.0"))
			},
			changes: map[string]string{"pair": setup.StationDone}},
		{name: "Pair: devices.toml holds a bar", station: "pair", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) { h.pairedBars(t, "bar-01") },
			record:  "paired"}, // the preview: the bar calling this Mac (R1.5; 7.8's review)
		{name: "Firewall: listed while doctor's firewall check fails", station: "firewall", want: setup.StationNeedsYou,
			prepare: func(t *testing.T, h *stationHome) { h.doctorRan(t, firewallBlocking) }, firewall: firewallBlocking,
			changes: map[string]string{"mac": setup.StationDone}, record: "firewall"},
		{name: "Run at login: the agent runs this binary, and serve answers", station: "login", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) {
				h.doctorRan(t, firewallOff)
				h.agentRunsThis(t)
				h.cfg.Ctl = serveWithDevices(t)
			},
			changes: map[string]string{"mac": setup.StationDone}},
		{name: "First board: a linked bar has been sent a board card", station: "board", want: setup.StationDone,
			prepare: func(t *testing.T, h *stationHome) {
				d := linked("bar-01", "")
				d.BoardSent = &sent
				h.cfg.Ctl = serveWithDevices(t, d)
			},
			changes: map[string]string{"wifi": setup.StationDone}, record: "linked"}, // the preview is the live board (R1.5)
		{name: "a profile that isn't TOML: its stations need you", station: "stops", want: setup.StationNeedsYou,
			prepare: func(t *testing.T, h *stationHome) { h.profile(t, "[places.home\n") },
			changes: map[string]string{"ai": setup.StationNeedsYou, "lines": setup.StationNeedsYou, "look": setup.StationNeedsYou}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, home := newcomerConfig(t)
			h := &stationHome{cfg: cfg, home: home, dir: filepath.Join(home, ".config", "llm-bar")}
			if tc.prepare != nil {
				tc.prepare(t, h)
			}
			fw := tc.firewall
			if fw == nil {
				fw = firewallOff
			}
			macProbes(t, fw, tc.held)
			restore := setup.SetBarPorts("/dev/nonexistent-llm-bar-*")
			defer restore()
			p := openPage(t, h.cfg)
			if tc.then != nil {
				tc.then(t, p)
			}
			got, body := getSetup(t, p)
			if strings.Contains(body, "PLANTED") {
				t.Errorf("GET /api/setup holds a key: %s", body)
			}
			states := map[string]string{}
			var ids []string
			for _, st := range got.Stations {
				states[st.ID] = st.State
				ids = append(ids, st.ID)
			}
			if states[tc.station] != tc.want {
				t.Errorf("%s: %q; want %q (%s)", tc.station, states[tc.station], tc.want, body)
			}
			if listed := strings.Contains(strings.Join(ids, " "), "firewall"); listed != (tc.station == "firewall") {
				t.Errorf("stations %q: firewall listed %v; want it only while doctor's firewall check fails", ids, listed)
			}
			for i, id := range ids {
				if id != tc.station || i == 0 {
					continue
				}
				before := ids[i-1]
				want := baseState[before]
				if c, ok := tc.changes[before]; ok {
					want = c
				}
				if states[before] != want {
					t.Errorf("%s, the station before %s: %q; want %q, as an empty HOME has it", before, id, states[before], want)
				}
			}
			for id, want := range tc.changes {
				if states[id] != want {
					t.Errorf("%s: %q; want %q", id, states[id], want)
				}
			}
			if tc.station == "look" { // O-33: the app's example stop and lines aren't the newcomer's
				for _, id := range []string{"stops", "lines"} {
					if states[id] != setup.StationToDo {
						t.Errorf("%s with a profile that sets none: %q; want to do, whatever the app's example has (O-33)", id, states[id])
					}
				}
			}
			if tc.record != "" {
				recorded(t, tc.record, got)
			}
		})
	}
}

// TestSetupResumes (S2-2; R1.7): a newcomer sets the TfL key and a stop on
// the page, then closes it. With no bar, the page started again answers
// those two stations done, and the rest as before: the page keeps no state
// of its own, so a station's state comes from the files.
func TestSetupResumes(t *testing.T) {
	const planted = "tfl-" + "PLANTED-73"
	cfg, _ := newcomerConfig(t)
	macProbes(t, firewallOff, false)
	first, stop := openStoppablePage(t, cfg)
	if resp := first.send(http.MethodPost, "/api/keys/set", `{"name":"tfl","value":"`+planted+`"}`, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/keys/set: %s %s; want 200", resp.Status, text(resp))
	}
	place := `{"name":"home","tfl_stop":"490000173RC","walk":"4m","direction":"towards Marylebone","routes":["453","88"]}`
	if resp := first.send(http.MethodPost, "/api/save", `{"draft":{"places":[`+place+`]},"base":""}`, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/save with a stop: %s %s; want 200", resp.Status, text(resp))
	}
	stop()

	again := openPage(t, cfg)
	got, body := getSetup(t, again)
	if strings.Contains(body, planted) {
		t.Errorf("GET /api/setup holds the TfL key: %s", body)
	}
	recorded(t, "key-and-stop", got)
}

// TestSetupOffersTheAppsBarName (S2-2; 7.8's review): GET /api/state's
// choices name the bar the app fits its lines to, its [surface] device, the
// example's pager-01, which the Pair station offers as the bar's name: serve
// fits the ops' lines to no bar's caps when no paired bar has that name.
func TestSetupOffersTheAppsBarName(t *testing.T) {
	cfg, _ := newcomerConfig(t)
	resp := openPage(t, cfg).send(http.MethodGet, "/api/state", "", nil)
	var state struct {
		Choices struct {
			Device string `json:"device"`
		} `json:"choices"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &state); err != nil || state.Choices.Device != "pager-01" {
		t.Errorf("GET /api/state's choices name the bar %q (%v); want the app's [surface] device, pager-01", state.Choices.Device, err)
	}
}

// TestManageSaysLLMBarsVersion (S2-2; R10.1, R13.4): Manage's This Mac
// shows llm-bar's version, PROJECT_VER (1.0.1 in phase 6's R7.1), from GET
// /api/firmware, with a firmware folder or without one.
func TestManageSaysLLMBarsVersion(t *testing.T) {
	cfg, _ := newcomerConfig(t)
	v := device.Version()
	for _, firmware := range []string{"", releaseDir(t, v)} {
		cfg.Firmware = firmware
		if got := openPage(t, cfg).apiFirmware(); got.LLMBar != v {
			t.Errorf("GET /api/firmware with firmware %q: llm-bar's version %q; want %s (R13.4)", firmware, got.LLMBar, v)
		}
	}
}

// wholeProfile is a profile that sets every station's part itself: No AI,
// the example's stop with its routes, two tube lines, [session] and
// [display].
const wholeProfile = `tube_lines = ["victoria", "central"]

[llm]
provider = "none"

[session]
default = "90m"
warn = true

[display]
theme = "platform"
` + homePlace

// TestSetupWhenSetUp (S2-2; R1.1, R10, D38): a HOME set up whole, a week
// later: doctor's folder and key, the TfL key, a whole profile, a bar
// paired, linked at the shipped version and sent its board, and the agent
// running this binary with serve answering. GET /api/setup answers no first
// run, so the page opens on Manage, and every station done, as set-up.json
// records; the Firewall station isn't listed.
func TestSetupWhenSetUp(t *testing.T) {
	cfg, home := newcomerConfig(t)
	h := &stationHome{cfg: cfg, home: home, dir: filepath.Join(home, ".config", "llm-bar")}
	h.doctorRan(t, firewallOff)
	if err := secrets.Set(h.cfg.Secrets, secrets.TfL, "tfl-"+"PLANTED-74"); err != nil {
		t.Fatal(err)
	}
	h.profile(t, wholeProfile)
	h.pairedBars(t, "bar-01")
	h.agentRunsThis(t)
	h.cfg.Firmware = releaseDir(t, "0.3.0")
	sent := time.Date(2026, 11, 25, 7, 40, 0, 0, time.UTC)
	h.cfg.Ctl = serveWithDevices(t, ctl.DeviceStatus{Name: "bar-01", Connected: true, FW: "0.3.0", BoardSent: &sent})
	macProbes(t, firewallOff, false)
	p := openPage(t, h.cfg)
	got, body := getSetup(t, p)
	if strings.Contains(body, "PLANTED") {
		t.Errorf("GET /api/setup holds the TfL key: %s", body)
	}
	recorded(t, "set-up", got)
}
