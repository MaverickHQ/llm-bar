package measure

import (
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// TestBootTakesEitherBootLine: Boot answers how the bar booted from either of
// its two lines that say so, pump's "boot: paired|unpaired" or, a moment
// later, the test hooks' "@L <ms> boot paired|unpaired". The runner's finish
// gate on 2026-11-29 (run 8) lost the hooks' line of one boot: pump's line
// came, and the hooks' next line 2 ms after it, both on time, so the bar
// never sent it, and TestBoardOfflineFetchReal failed waiting for it. A pty
// stands in for the bar's port.
func TestBootTakesEitherBootLine(t *testing.T) {
	for _, state := range []string{"paired", "unpaired"} {
		t.Run(state, func(t *testing.T) {
			t.Setenv("LLMBAR_MEASURE_OUT", t.TempDir())
			board, port, err := pty.Open()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { board.Close(); port.Close() })
			s := Open(t, port.Name(), "boot_line_lost")
			time.Sleep(200 * time.Millisecond) // its reader is waiting in a read
			for _, line := range []string{
				"I (1221) llm-bar: llm-bar " + fwVersion(t) + ", lcd349_init: LCD349_OK, status 0x000, 0.12.2/mbedtls",
				"\x1b[0;32mI (1245) pump: boot: " + state + "\x1b[0m",
				// the hooks' "@L 505 boot <state>" never came
				"\x1b[0;32mI (1247) testhooks: @L 506 backlight 80 80\x1b[0m",
			} {
				if _, err := board.Write([]byte(line + "\r\n")); err != nil {
					t.Fatal(err)
				}
			}
			if boot := Boot(t, s); !strings.HasSuffix(boot.Text, " "+state) {
				t.Errorf("Boot gave %q; want a line saying the bar booted %s", boot.Text, state)
			}
		})
	}
}
