package e2e

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"slices"
	"testing"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// llmBarCLI runs `llm-bar args…` as a process with the rig's HOME, and gives
// its stdout, stderr and exit code (S1-1).
func (r *rig) llmBarCLI(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(llmBar, args...)
	cmd.Env = append(os.Environ(), "HOME="+r.home)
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

// arrivalsGETs counts fixturesrv's requests for the example stop's arrivals.
func (r *rig) arrivalsGETs() int {
	n := 0
	for _, q := range r.fx.Requests() {
		if q.Method == "GET" && q.Path == arrivalsURL {
			n++
		}
	}
	return n
}

// TestAskCLIAnswersOnDeviceAndStdout (S1-1, R7.1, R11.5): `llm-bar ask`,
// run as a process, reaches serve through the control socket. The fake
// LLM's first turn calls the arrivals tool, which GETs from fixturesrv; its
// second turn answers. The answer is on stdout and on the pager as an
// answer card.
//
// Worked by hand: the answer's "453" is a lineName in the tool's result, and
// its "8" is LTZ1294's timeToStation of 484 s in whole minutes, so it's
// grounded; "To Marylebone: 453 due in 8 min" is 31 characters, within the
// pager's 38.
func TestAskCLIAnswersOnDeviceAndStdout(t *testing.T) {
	r := newRig(t)
	toolTurn := r.llmScriptAt(t, "turn0.jsonl", `{"op":"ask","input_sha256":"*","tool_use":[{"name":"arrivals","input":{"stop":"490000173RC"}}]}`)
	answerTurn := r.llmScriptAt(t, "turn1.jsonl", `{"op":"ask","input_sha256":"*","output":{"understood":"To Marylebone:","lines":["453 due in 8 min"]}}`)
	r.serve(t, "--clock", fixtureTime, "--llm-script", toolTurn, "--llm-script", answerTurn)
	d := r.pagerOn(t)
	cardFor(t, d, ltz1294) // the first poll is done
	polled := r.arrivalsGETs()

	stdout, stderr, code := r.llmBarCLI(t, "ask", "When is the next 453 to Marylebone?")
	if code != 0 || stdout != "To Marylebone: 453 due in 8 min\n" {
		t.Errorf("ask: exit %d, stdout %q, stderr %q; want exit 0 and the answer", code, stdout, stderr)
	}
	if r.arrivalsGETs() <= polled {
		t.Errorf("the arrivals tool sent fixturesrv no GET")
	}
	c := cardWhere(t, d, "", func(c protocol.Card) bool { return c.Type == "answer" })
	if want := []string{"To Marylebone: 453 due in 8 min"}; !slices.Equal(c.Lines, want) {
		t.Errorf("answer card %s's lines are %q; want %q", c.ID, c.Lines, want)
	}
}

// TestAskFallbackIsMarked (S1-13, R8.6, R7.3, lane goldens' note on 15.6):
// an answer the guards refuse becomes "Can't answer that from live data",
// which stands in for the op's answer as a template does, so its card
// carries the template mark. Here the answer is grounded but wider than the
// pager's 616 px less 16 (ADR 0020): "To Marylebone: 453 due in 8 min, then
// 2 more from the stop on Oxford Street" is 783 px by the board's advances,
// worked by hand word by word ("To" 25, " Marylebone:" 131, " 453" 41,
// " due" 45, " in" 25, " 8" 18, " min," 51, " then" 53, " 2" 17, " more" 59,
// " from" 54, " the" 39, " stop" 50, " on" 32, " Oxford" 78, " Street" 65),
// and its "2" is LTZ1292's 117 s.
func TestAskFallbackIsMarked(t *testing.T) {
	r := newRig(t)
	toolTurn := r.llmScriptAt(t, "turn0.jsonl", `{"op":"ask","input_sha256":"*","tool_use":[{"name":"arrivals","input":{"stop":"490000173RC"}}]}`)
	answerTurn := r.llmScriptAt(t, "turn1.jsonl", `{"op":"ask","input_sha256":"*","output":{"understood":"To Marylebone:","lines":["453 due in 8 min, then 2 more from the stop on Oxford Street"]}}`)
	r.serve(t, "--clock", fixtureTime, "--llm-script", toolTurn, "--llm-script", answerTurn)
	d := r.pagerOn(t)
	cardFor(t, d, ltz1294) // the first poll is done

	stdout, _, code := r.llmBarCLI(t, "ask", "When is the next 453 to Marylebone?")
	if code != 0 || stdout != "Can't answer that from live data\n" {
		t.Errorf("ask: exit %d, stdout %q; want exit 0 and \"Can't answer that from live data\"", code, stdout)
	}
	c := cardWhere(t, d, "", func(c protocol.Card) bool { return c.Type == "answer" })
	if !slices.Equal(c.Lines, []string{"Can't answer that from live data"}) || !c.Template {
		t.Errorf("answer card %s is %q, template %v; want \"Can't answer that from live data\", marked a template", c.ID, c.Lines, c.Template)
	}
}

// TestAskWithoutServeExitsTwo (S1-1, R11.5, decision 21): with no serve on
// the control socket, `llm-bar ask` exits 2 and says "llm-bar serve isn't
// running".
func TestAskWithoutServeExitsTwo(t *testing.T) {
	r := newRig(t)
	stdout, stderr, code := r.llmBarCLI(t, "ask", "When is the next 453?")
	if code != 2 || stdout != "" || stderr != "llm-bar serve isn't running\n" {
		t.Errorf("ask: exit %d, stdout %q, stderr %q; want exit 2 and \"llm-bar serve isn't running\"", code, stdout, stderr)
	}
}
