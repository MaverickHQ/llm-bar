package main

import (
	"strings"
	"testing"
	"time"
)

// TestServeRefusesASpeedItCantRun (the phase 4 code review's C16): --speed
// must be a finite number above 0 that leaves the pipeline's 1 s tick at
// least 1 ms of real time, so at most 1000. NaN and Inf passed the old check
// (> 0), and 2e9 made the tick 0, so serve panicked in NewTicker. Each is a
// usage error now: exit 2, a line naming --speed, and no panic.
func TestServeRefusesASpeedItCantRun(t *testing.T) {
	shortHome(t)
	app := writeApp(t, serveApp)
	for _, speed := range []string{"NaN", "Inf", "+Inf", "2e9", "1001", "0", "-1"} {
		_, stderr, code := llmBarWithin(t, 10*time.Second, "serve", "-c", app, "--speed", speed)
		if code != 2 || !strings.Contains(stderr, "--speed") || strings.Contains(stderr, "panic") {
			t.Errorf("serve --speed %s: exit %d, stderr %q; want exit 2 and a line saying what --speed takes", speed, code, stderr)
		}
	}
}
