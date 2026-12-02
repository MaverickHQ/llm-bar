package measure

import (
	"regexp"
	"strings"
	"testing"
	"time"
)

// bootLine is main.c's first line: the firmware's version, then the kit's.
func bootLine(t testing.TB) string {
	return `llm-bar ` + regexp.QuoteMeta(fwVersion(t)) + `, lcd349_init: `
}

// booted matches either of the bar's two lines that say how it booted, state
// being "paired", "unpaired" or "(un)?paired": pump's "boot: <state>", then
// the test hooks' "@L <ms> boot <state>". Either will do: the bar has failed
// to send the hooks' line of a boot, pump's line before it and the hooks'
// next line both on time (the runner's finish gate, run 8, 2026-11-29).
func booted(state string) string {
	return `(pump: boot:|@L \d+ boot) ` + state + `$`
}

// Boot waits for the test build's boot line on s, resetting the board if it
// doesn't come by itself (opening the port may or may not reset it), then
// for a line saying how it booted (booted), which it returns: its text ends
// " paired" or " unpaired".
func Boot(t testing.TB, s *Serial) Line {
	t.Helper()
	if _, ok := s.WaitFor(bootLine(t), 15*time.Second); !ok {
		s.Reset()
		s.Wait(bootLine(t), 30*time.Second)
	}
	return s.Wait(booted("(un)?paired"), 30*time.Second)
}

// BootUnpaired boots the board unpaired: if llm-bar was paired on it before,
// "@T unpair" forgets the pinned host key, in namespace llmbar only, and the
// board restarts.
func BootUnpaired(t testing.TB, s *Serial) {
	t.Helper()
	if boot := Boot(t, s); strings.HasSuffix(boot.Text, " paired") {
		s.Send("@T unpair")
		s.Wait(`@L \d+ unpair `, 10*time.Second)
		s.Wait(bootLine(t), 60*time.Second)
		s.Wait(booted("unpaired"), 30*time.Second)
	}
}

// TestBoardTestBuildBootsUnpaired is task 16.1: the test build, built and
// flashed with idf.py (never erasing), boots with the test hooks logging
// timestamps, and with no host paired its first screen is the unpaired one,
// PAIR VIA USB (R9.7), with no rows.
func TestBoardTestBuildBootsUnpaired(t *testing.T) {
	Require(t)
	port := Port(t)
	elf := FlashTest(t, port)
	if !HasSymbol(t, elf, "testhooks_event") {
		t.Fatal("the test build doesn't define testhooks_event: the hooks aren't compiled in")
	}
	s := Open(t, port, "boots_unpaired")
	BootUnpaired(t, s)
	screen := s.Wait(`@L \d+ screen `, 5*time.Second)
	if !regexp.MustCompile(`@L \d+ screen pair rows 0 offline 0$`).MatchString(screen.Text) {
		t.Fatalf("the first screen: %q; want the unpaired screen, pair with no rows", screen.Text)
	}
	t.Logf("booted unpaired: %q (the serial log is %s)", screen.Text, s.LogPath())
}
