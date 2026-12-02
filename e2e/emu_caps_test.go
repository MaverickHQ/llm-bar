package e2e

import (
	"testing"
	"time"
)

// TestEmuCapsReachGuard (S1-10, R8.2, R9.1; the width since 17.4b, ADR
// 0020): the firmware's hello carries the caps its fonts measure, each
// line's width and the font's advances with its characters, and serve's fit
// guard uses them. The fake LLM's answer is
// TestAskCLIAnswersOnDeviceAndStdout's, "To Marylebone: 453 due in 8 min",
// 31 characters. In phase 1 it was over the firmware's 26 a line by
// Montserrat 20's widest glyph, but inside the line's width by its advances,
// so the guard, measuring by the width the hello brought, showed it, on
// stdout and on the device. A hello of characters only would have refused
// it for fit.
//
// Phase 2: the example app is off until a session runs (R1.1), so a
// one-hour session starts once the device shows the off screen after its
// hello, and the board's row shows (pairedWithBoard's: the badge, its
// destination and the minutes it's due).
//
// Since ADR 0021 (decisions 1 and 2, task 9d.1), an answer's lines are drawn
// in the small dot font, and the hello's caps describe it: each advance is
// the glyph's dots plus the font's 1-dot gap, times 4 px, and a line's room
// is 632 px. Worked by hand from device/main/ui/fonts/small.txt: the reply's
// 31 glyphs are 92 dots (a space 2, ":" 1, M 5, N 4, every other 3), so its
// advances are (92 + 31) × 4 = 492 px, inside 632, and it's drawn 92 + 30 =
// 122 dots wide, inside the row's 158. So the guard shows it, and the bar
// shows it whole, in the small dots, where phase 2's first canvas cut it to
// "To Marylebone: 453 due in…" in the big ones.
func TestEmuCapsReachGuard(t *testing.T) {
	e := newEmu(t)
	e.inRange(t)
	e.waitUnpaired(t)
	r := newEmuRig(t)
	r.onlyArrival(t, "LTZ1294")
	toolTurn := r.llmScriptAt(t, "turn0.jsonl", `{"op":"ask","input_sha256":"*","tool_use":[{"name":"arrivals","input":{"stop":"490000173RC"}}]}`)
	answerTurn := r.llmScriptAt(t, "turn1.jsonl", `{"op":"ask","input_sha256":"*","output":{"understood":"To Marylebone:","lines":["453 due in 8 min"]}}`)
	e.provision(t, r)
	r.serve(t, "--clock", fixtureTime, "--llm-script", toolTurn, "--llm-script", answerTurn)
	e.waitShown(t, 30*time.Second, "travel-bar is off") // connected, after its hello
	r.on(t, "--for", "1h")
	e.waitShown(t, 30*time.Second, "453", "Marylebone", "8 min")

	stdout, stderr, code := r.llmBarCLI(t, "ask", "When is the next 453 to Marylebone?")
	if code != 0 || stdout != "To Marylebone: 453 due in 8 min\n" {
		t.Errorf("ask: exit %d, stdout %q, stderr %q; want exit 0 and the answer, shown by its width", code, stdout, stderr)
	}
	const answer = "To Marylebone: 453 due in 8 min"
	s := e.waitShown(t, 10*time.Second, answer)
	if len(s.findSmall(t, answer)) != 1 {
		t.Errorf("%q shows, but not once in the small dots (decision 1); the screen's dots:\n%s", answer, s)
	}
}
