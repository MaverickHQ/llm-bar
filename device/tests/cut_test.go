package tests

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestUILogsALineItCuts (S1-14, ADR 0020, task 17.4b): when a card's line
// is wider than its room, the UI logs "ui: line cut, <n> px over <w> px" at
// WARN, n the pixels it runs over and w the room's width, and a line that
// fits logs nothing. Phase 2's canvas (its D22, D23) lays a card's line out
// in the big dot font, 4 px a dot, in a board row's 158 dots (632 px). The
// demo's line-fits model is the board row "453 Victoria Bus Station", 128
// dots; its line-cut model is 40 W's, each 5 dots and a 1-dot gap, 239
// dots, so 81 dots, 324 px, over 632. Both worked by hand from
// device/main/ui/fonts/big.txt. (Phase 1's numbers were Montserrat 20's
// in its 616 px labels: 421 px, and 304 px over 616.)
//
// A scenario can't check that a line is never logged, so this test drives
// an instance itself, as e2e's do: it starts on line-fits (the demo's
// LLMBAR_UI_MODEL), reads the instance's log, then shows line-cut.
func TestUILogsALineItCuts(t *testing.T) {
	if os.Getenv("LLMBAR_EMUTEST") != "1" {
		t.Skip("set LLMBAR_EMUTEST=1 to run the emulator")
	}
	inst, err := os.MkdirTemp("", "lbcut") // short, for the control socket (macOS's 104 bytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(inst) })
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, fetchURLVar+"=") && !strings.HasPrefix(kv, "LCD349_INSTANCES=") && !strings.HasPrefix(kv, "LLMBAR_UI_MODEL=") {
			env = append(env, kv)
		}
	}
	env = append(env, "LCD349_INSTANCES="+inst, "LLMBAR_UI_MODEL=line-fits")
	const id = "llmbar-uicut"
	lcd349 := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("lcd349", args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("lcd349 %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	lcd349("run", "-C", ".", "--headless", "--detach", "--wipe", "--usb", "--clock", "2026-10-31T18:15:00Z", "--id", id)
	t.Cleanup(func() {
		// The test's environment: without LCD349_INSTANCES, stop looks in the
		// default root, misses the instance, and its supervisor outlives the
		// test once inst is removed.
		stop := exec.Command("lcd349", "stop", id)
		stop.Env = env
		stop.Run()
	})

	lcd349("wait", id, "--log", "ui-demo: showing line-fits$", "--timeout", "10000")
	if logs := lcd349("logs", id, "-n", "200"); strings.Contains(logs, "line cut") {
		t.Errorf("a line of 128 dots logged a cut:\n%s", logs)
	}

	lcd349("press", id, "boot", "--ms", "100")
	lcd349("wait", id, "--log", "ui-demo: showing line-cut$", "--timeout", "10000")
	if logs := lcd349("logs", id, "-n", "200"); !strings.Contains(logs, "W (") || !strings.Contains(logs, "ui: line cut, 324 px over 632 px") {
		t.Errorf("40 W's, 239 dots, didn't log \"ui: line cut, 324 px over 632 px\" at WARN:\n%s", logs)
	}
}
