package setup_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/doctor"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// Run at login on a Homebrew install (phase 6, R2; D78, D79): the Setup
// line's Run at login station, as doctor judges the llm-bar Homebrew
// installed.

// brewPrefix lays out a Homebrew install of llm-bar 1.0.1 in a temp prefix,
// as brew does, and as internal/doctor's brewInstall does: the binary in the
// versioned Cellar folder, and opt/llm-bar a symlink to that folder. Until
// the test ends, the page takes the Cellar's binary, its symlinks resolved,
// as this llm-bar (SetExecutable). It gives the prefix, resolved, and the
// opt_bin path that Homebrew's service file names.
func brewPrefix(t *testing.T) (prefix, optBin string) {
	t.Helper()
	prefix, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	keg := filepath.Join(prefix, "Cellar", "llm-bar", "1.0.1")
	exe := filepath.Join(keg, "bin", "llm-bar")
	if err := os.MkdirAll(filepath.Dir(exe), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(prefix, "opt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(keg, filepath.Join(prefix, "opt", "llm-bar")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(setup.SetExecutable(exe))
	return prefix, filepath.Join(prefix, "opt", "llm-bar", "bin", "llm-bar")
}

// brewServiceIn writes Homebrew's service file for llm-bar, file (its name
// in ~/Library/LaunchAgents), into home, as brew services start writes it:
// the formula's service block runs program serve.
func brewServiceIn(t *testing.T, home, file, program string) {
	t.Helper()
	writeIn(t, filepath.Join(home, "Library", "LaunchAgents", file), `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>homebrew.mxcl.llm-bar</string>
	<key>ProgramArguments</key>
	<array>
		<string>`+program+`</string>
		<string>serve</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
</dict>
</plist>
`)
}

// loginState is GET /api/setup's Run at login station's state, and the
// answer's body.
func loginState(t *testing.T, p *page) (string, string) {
	t.Helper()
	got, body := getSetup(t, p)
	for _, st := range got.Stations {
		if st.ID == "login" {
			return st.State, body
		}
	}
	t.Fatalf("GET /api/setup has no Run at login: %s", body)
	return "", body
}

// TestLineLoginDoneUnderBrewServices (S6-4; R2.3, R2.6, D79): on a Homebrew
// install of llm-bar 1.0.1, in a temp prefix, with today's Homebrew's
// service file, sh.brew.llm-bar.plist, running the prefix's
// opt/llm-bar/bin/llm-bar serve, and serve answering on its control socket,
// GET /api/setup gives Run at login done: the page's doctor judges the
// llm-bar the page takes as its own, and reads Homebrew's file by either
// name.
func TestLineLoginDoneUnderBrewServices(t *testing.T) {
	cfg, home := newcomerConfig(t)
	h := &stationHome{cfg: cfg, home: home, dir: filepath.Join(home, ".config", "llm-bar")}
	h.doctorRan(t, firewallOff)
	_, optBin := brewPrefix(t)
	brewServiceIn(t, home, "sh.brew.llm-bar.plist", optBin)
	h.cfg.Ctl = serveWithDevices(t)
	macProbes(t, firewallOff, false)
	p := openPage(t, h.cfg)

	if state, body := loginState(t, p); state != setup.StationDone {
		t.Errorf("Run at login under Homebrew's sh.brew.llm-bar.plist, serve answering: %q; want done (%s)", state, body)
	}
}

// TestHomebrewedAgrees (S6-3; R2.8, D79): doctor.Homebrewed is true for an
// llm-bar in Homebrew's Cellar, under either of Homebrew's prefixes, and
// false for one built in a clone; the page's homebrewed gives the same
// answers, so the page and doctor judge alike.
func TestHomebrewedAgrees(t *testing.T) {
	for _, tc := range []struct {
		exe  string
		want bool
	}{
		{"/opt/homebrew/Cellar/llm-bar/1.0.1/bin/llm-bar", true},
		{"/usr/local/Cellar/llm-bar/1.0.1/bin/llm-bar", true},
		{filepath.Join(os.Getenv("HOME"), "llm-bar", "build", "llm-bar"), false},
	} {
		if got := doctor.Homebrewed(tc.exe); got != tc.want {
			t.Errorf("doctor.Homebrewed(%q): %v; want %v", tc.exe, got, tc.want)
		}
		if got := setup.Homebrewed(tc.exe); got != tc.want {
			t.Errorf("the page's homebrewed(%q): %v; want %v, as doctor's", tc.exe, got, tc.want)
		}
	}
}
