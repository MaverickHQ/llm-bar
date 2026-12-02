// Package tests runs the UI demo build's scenarios (seam S1-14, tasks 9.3-9.5) in the kit's
// emulator, so that one command runs them all:
//
//	LLMBAR_EMUTEST=1 go test ./device/tests/
//
// ui.scenario.yaml and caps.scenario.yaml need nothing and also run with lcd349 scenario alone;
// offline.scenario.yaml needs fixturesrv, whose port is new each run, so it runs only from here.
package tests

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// fetchURLVar is the demo's switch to the offline fetch (device/main/ui/ui_demo.c).
const fetchURLVar = "LLMBAR_FETCH_URL"

// runScenario runs lcd349 scenario on file, in this directory, with env added to the environment,
// and fails the test if the scenario fails. It skips without LLMBAR_EMUTEST=1. A LLMBAR_FETCH_URL
// from the caller's environment never reaches the demo: only a test that passes one fetches. HOME
// stays the owner's: lcd349 finds ESP-IDF and its Python environment under it, and nothing in
// these tests, the scenarios or the demo reads ~/.config/llm-bar.
func runScenario(t *testing.T, file string, env ...string) {
	t.Helper()
	if os.Getenv("LLMBAR_EMUTEST") != "1" {
		t.Skip("set LLMBAR_EMUTEST=1 to run the emulator")
	}
	cmd := exec.Command("lcd349", "scenario", file)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, fetchURLVar+"=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	t.Logf("lcd349 scenario:\n%s", out)
	if err != nil {
		t.Fatalf("lcd349 scenario %s: %v", file, err)
	}
}

// TestUIScenario: every screen from the demo's fixture render models against its golden, with the
// kit's lint (task 9.3).
func TestUIScenario(t *testing.T) {
	runScenario(t, "ui.scenario.yaml")
}

// TestCapsScenario: hello's caps from the UI's font, and lines of that many widest glyphs fitting
// while one more doesn't (task 9.4).
func TestCapsScenario(t *testing.T) {
	runScenario(t, "caps.scenario.yaml")
}

// TestOfflineScenario starts fixturesrv on 127.0.0.1:0, then runs offline.scenario.yaml in the
// emulator with the Countdown fixture's URL in LLMBAR_FETCH_URL, which the emulator passes to the
// firmware (spikes/fetch/RESULTS.md), and checks that fixturesrv saw the GET (task 9.5).
func TestOfflineScenario(t *testing.T) {
	if os.Getenv("LLMBAR_EMUTEST") != "1" {
		t.Skip("set LLMBAR_EMUTEST=1 to run the emulator")
	}
	srv, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()

	runScenario(t, "offline.scenario.yaml", fetchURLVar+"="+srv.URL+"/tfl/countdown.json")
	reqs := srv.Requests()
	if len(reqs) == 0 || reqs[0].Method != "GET" || reqs[0].Path != "/tfl/countdown.json" {
		t.Fatalf("fixturesrv saw %+v, want a GET of /tfl/countdown.json first", reqs)
	}
}
