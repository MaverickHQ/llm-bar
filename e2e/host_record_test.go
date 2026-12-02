package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// TestServeRecordReplayIdentical (S1-13, R11.1, R4.7): serve --record writes
// the session: the arrivals, a triaged disruption, the pager's going and the
// ticks. Two runs of `llm-bar replay` on it, with the recorded fake LLM,
// write the same card stream, byte for byte, and it holds the board card
// the pager got (worked by hand in TestServeSendsBoardCardFromFixture).
func TestServeRecordReplayIdentical(t *testing.T) {
	r := newRig(t)
	oneDisruption(t, r)
	script := r.llmScript(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"major","line":"Diverted away from your stop"}}`)
	dir := filepath.Join(r.home, "rec")
	r.serve(t, "--clock", fixtureTime, "--llm-script", script, "--record", dir)
	d := r.pagerOn(t)
	cardsAll(t, d, withID(ltz1294), isNotice)
	if err := d.Send(`{"t":"verb","verb":"act","card":"` + ltz1294 + `","action":"going"}`); err != nil {
		t.Fatal(err)
	}
	cardWhere(t, d, ltz1294, isFollow) // in the arrival's place (17.4e)
	r.stop()

	first, stderr, code := r.llmBarCLI(t, "replay", dir)
	if code != 0 {
		t.Fatalf("replay: exit %d, stderr %q", code, stderr)
	}
	second, _, _ := r.llmBarCLI(t, "replay", dir)
	if first != second {
		t.Errorf("two replays differ:\n%s\n---\n%s", first, second)
	}
	for _, want := range []string{
		`"id":"` + ltz1294 + `","type":"board","class":"show","lines":["453 Marylebone  leave in 3  due 8"]`,
		`"lines":["Diverted away from your stop"]`,
		`"id":"` + ltz1294 + `","type":"board","class":"show","lines":["453 Marylebone  walk  due 8"]`,
	} {
		if !strings.Contains(first, want) {
			t.Errorf("the replay's card stream lacks %s:\n%s", want, first)
		}
	}
}

// TestReplayIsOfflineWithFollow (S1-13, phase 1's R4.7, ADR 0021's decision
// 10, the code review's C7): serve --record runs a session in which the
// owner goes for LTZ1294, the board's first row. The vehicles source fetches
// LTZ1294's arrivals: the recorded vehicle_arrivals.json, made LTZ1294's, in
// which the example stop is the 12th of 17 predictions, so the follow card
// says "11 stops away" (TestFollowStopsAway's worked example). The arrivals
// are polled every 2 s, as in TestGoingStartsFollow, so the card comes
// soon. Then fixturesrv refuses every request the app could make, with a
// 503, and two runs of `llm-bar replay` write the same stream, byte for
// byte, with the follow card's stops away, and make no request.
func TestReplayIsOfflineWithFollow(t *testing.T) {
	r := newRig(t)
	r.app = r.writeApp(t, func(app string) string {
		return replaceOnce(t, app, "places = \"${profile.places}\"    # each place's stop, in one request (phase 2's R10.2)\nevery  = \"30s\"", "places = \"${profile.places}\"\nevery  = \"2s\"")
	})
	b, err := os.ReadFile(filepath.Join("..", "testdata", "tfl", "vehicle_arrivals.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.root, "tfl", "vehicle_ltz1294.json"), []byte(strings.ReplaceAll(string(b), "LK64EHD", "LTZ1294")), 0o600); err != nil {
		t.Fatal(err)
	}
	vehicleURL := "/Vehicle/LTZ1294/Arrivals"
	r.fx.Script(vehicleURL, fixturesrv.Reply{File: "tfl/vehicle_ltz1294.json"})
	dir := filepath.Join(r.home, "rec")
	r.serve(t, "--clock", fixtureTime, "--record", dir)
	d := r.pagerOn(t)
	cardFor(t, d, ltz1294)
	if err := d.Send(`{"t":"verb","verb":"act","card":"` + ltz1294 + `","action":"going"}`); err != nil {
		t.Fatal(err)
	}
	cardWhere(t, d, ltz1294, func(c protocol.Card) bool {
		return isFollow(c) && len(c.Rows) > 0 && len(c.Rows[0].Cells) > 1 && c.Rows[0].Cells[1].Text == "11 stops away"
	})
	r.stop()

	for _, path := range []string{arrivalsURL, disruptionsURL, statusURL, "/v1/forecast", vehicleURL} {
		r.fx.Script(path, fixturesrv.Reply{Status: http.StatusServiceUnavailable})
	}
	before := len(r.fx.Requests())
	first, stderr, code := r.llmBarCLI(t, "replay", dir)
	if code != 0 {
		t.Fatalf("replay: exit %d, stderr %q", code, stderr)
	}
	second, _, _ := r.llmBarCLI(t, "replay", dir)
	if first != second {
		t.Errorf("two replays differ:\n%s\n---\n%s", first, second)
	}
	if !strings.Contains(first, `"text":"11 stops away"`) {
		t.Errorf("the replay's card stream lacks the follow card's stops away:\n%s", first)
	}
	if q := r.fx.Requests()[before:]; len(q) != 0 {
		t.Errorf("the replays made %d requests, the first %s %s; want none", len(q), q[0].Method, q[0].Path)
	}
}

// TestReplayKeepsTheSourcesTypes (S1-13, R4.7 amended, ADR 0020, task
// 17.4j): a recording's facts come back as the sources gave them, so replay
// gives the live run's cards. The fake LLM answers triage overloaded, so the
// disruption's template words its notice from its facts: the lines affects
// tags it with, from the disruption's queried lines, a list of strings. By
// hand, the one disruption is tagged 453 and 88 (TestDisruptionTriagedAndShown's
// template line): "453/88: disruption", not ": disruption" as a []any of
// lines read. The owner then goes for LTZ1294, and the follow card is the
// live one too.
func TestReplayKeepsTheSourcesTypes(t *testing.T) {
	r := newRig(t)
	oneDisruption(t, r)
	script := r.llmScript(t, `{"op":"triage","input_sha256":"*","error":"overloaded"}`)
	dir := filepath.Join(r.home, "rec")
	r.serve(t, "--clock", fixtureTime, "--llm-script", script, "--record", dir)
	d := r.pagerOn(t)
	notice := cardWhere(t, d, "", isNotice)
	if want := "453/88: disruption"; len(notice.Lines) == 0 || notice.Lines[0] != want {
		t.Fatalf("the live notice is %q; want it to begin %q", notice.Lines, want)
	}
	if err := d.Send(`{"t":"verb","verb":"act","card":"` + ltz1294 + `","action":"going"}`); err != nil {
		t.Fatal(err)
	}
	follow := cardWhere(t, d, ltz1294, isFollow)
	r.stop()

	stream, stderr, code := r.llmBarCLI(t, "replay", dir)
	if code != 0 {
		t.Fatalf("replay: exit %d, stderr %q", code, stderr)
	}
	for _, c := range []protocol.Card{notice, follow} {
		lines, _ := json.Marshal(c.Lines)
		if want := `"id":"` + c.ID + `"`; !strings.Contains(stream, want) || !strings.Contains(stream, `"lines":`+string(lines)) {
			t.Errorf("the replay's stream lacks card %s with the live lines %s:\n%s", c.ID, lines, stream)
		}
	}
	if strings.Contains(stream, `": disruption"`) {
		t.Errorf("the replay's notice has no lines tagged, \": disruption\":\n%s", stream)
	}
}

// TestRecordRedactsPrivateText (S1-13, R11.6, decision 22): a private
// source's text is recorded as [redacted], unless serve has
// --record-private, and the recording directory is mode 0700.
//
// The task names an agents notice. This binary has no agents pack yet (lane
// agents, group 11), so the private source is the example's disruptions,
// marked sensitivity = "private" (and llm = "deny") by the app.
func TestRecordRedactsPrivateText(t *testing.T) {
	text := firstDisruptionText(t)
	for _, private := range []bool{false, true} {
		r := newRig(t)
		r.app = r.writeApp(t, privateDisruptions(t))
		oneDisruption(t, r)
		script := r.llmScript(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"minor","line":"Diverted away from your stop"}}`)
		dir := filepath.Join(r.home, "rec")
		args := []string{"--clock", fixtureTime, "--llm-script", script, "--record", dir}
		if private {
			args = append(args, "--record-private")
		}
		r.serve(t, args...)
		d := r.pagerOn(t)
		cardWhere(t, d, "", isNotice)
		r.stop()

		fi, err := os.Stat(dir)
		if err != nil {
			t.Fatal(err)
		}
		if mode := fi.Mode().Perm(); mode != 0o700 {
			t.Errorf("the recording directory is mode %o; want 0700", mode)
		}
		got := recordedText(t, filepath.Join(dir, "events.jsonl"), "disruptions")
		want := "[redacted]"
		if private {
			want = text
		}
		if got != want {
			t.Errorf("with --record-private %v, the disruption's recorded text is %q; want %q", private, got, want)
		}
	}
}

// TestRecordKeepsNothingPrivate (S1-13, F13, R11.6): a recording made
// without --record-private holds nothing private beyond what R11.6 already
// redacts. It copies no profile (the owner's stop, lines and windows), so
// replay runs on the app's own [profile]; and a private source's signals keep
// their kind and times, but their keys are opaque and every fact is
// [redacted]. With --record-private, the profile is copied as it is, and the
// keys and facts are kept.
func TestRecordKeepsNothingPrivate(t *testing.T) {
	for _, private := range []bool{false, true} {
		r := newRig(t)
		r.app = r.writeApp(t, privateDisruptions(t))
		oneDisruption(t, r)
		profile := r.profile(t)
		dir := filepath.Join(r.home, "rec")
		args := []string{"--profile", profile, "--clock", fixtureTime, "--record", dir}
		if private {
			args = append(args, "--record-private")
		}
		r.serve(t, args...)
		d := r.pagerOn(t)
		cardWhere(t, d, "", isNotice)
		r.stop()

		copied, err := os.ReadFile(filepath.Join(dir, "profile.toml"))
		switch {
		case !private && err == nil:
			t.Errorf("a recording without --record-private copied the profile:\n%s", copied)
		case private && err != nil:
			t.Errorf("a recording with --record-private has no profile: %v", err)
		case private:
			if want, _ := os.ReadFile(profile); string(copied) != string(want) {
				t.Errorf("with --record-private, the recorded profile is\n%s\nwant it as written:\n%s", copied, want)
			}
		}

		sig := recordedSignal(t, filepath.Join(dir, "events.jsonl"), "disruptions")
		if sig.Kind != "tfl.disruptions" || sig.At.IsZero() {
			t.Errorf("the recorded disruption is kind %q at %v; want tfl.disruptions with its time", sig.Kind, sig.At)
		}
		hasKey := strings.HasPrefix(sig.Key, "tfl:dis:")
		redactedFacts := len(sig.Facts) > 0
		for _, v := range sig.Facts {
			if v != "[redacted]" {
				redactedFacts = false
			}
		}
		if !private && (hasKey || sig.Key == "" || !redactedFacts) {
			t.Errorf("without --record-private, the disruption's key is %q and its facts %v; want an opaque key and every fact [redacted]", sig.Key, sig.Facts)
		}
		if private && (!hasKey || redactedFacts) {
			t.Errorf("with --record-private, the disruption's key is %q and its facts %v; want them as they were", sig.Key, sig.Facts)
		}

		if out, stderr, code := r.llmBarCLI(t, "replay", dir); code != 0 || !strings.Contains(out, `"type":"notice"`) {
			t.Errorf("replay (private %v): exit %d, stderr %q, stdout %q; want 0 and the disruption's notice", private, code, stderr, out)
		}
	}
}

// aSignal is a recorded signal's fields this file checks.
type aSignal struct {
	Source, Kind, Key, Text string
	At                      time.Time
	Facts                   map[string]any
}

// recordedSignal is the first signal of source in a recording's events.
func recordedSignal(t *testing.T, path, source string) aSignal {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e struct {
			Signal *aSignal `json:"signal"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if e.Signal != nil && e.Signal.Source == source {
			return *e.Signal
		}
	}
	t.Fatalf("%s has no signal of %s", path, source)
	return aSignal{}
}

// privateDisruptions edits the shipped app so its disruptions are a private
// source whose text never goes to the LLM API: sensitivity private, llm
// deny, and so out of the brief's uses, which config refuses otherwise (F17).
func privateDisruptions(t *testing.T) func(string) string {
	return func(app string) string {
		app = replaceOnce(t, app, "triage       = true\n", "triage       = true\nsensitivity  = \"private\"\nllm          = \"deny\"\n")
		return replaceOnce(t, app, `uses = ["arrivals", "disruptions"]`, `uses = ["arrivals"]`)
	}
}

// firstDisruptionText is the description of the disruption oneDisruption
// serves.
func firstDisruptionText(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "tfl", "mode_bus_disruption.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all []struct {
		Description string `json:"description"`
	}
	if err := json.Unmarshal(b, &all); err != nil || len(all) == 0 || all[0].Description == "" {
		t.Fatalf("mode_bus_disruption.json: %v", err)
	}
	return all[0].Description
}

// recordedText is the text of the first signal of source in a recording's
// events.
func recordedText(t *testing.T, path, source string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e struct {
			Signal *struct{ Source, Text string } `json:"signal"`
		}
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		if e.Signal != nil && e.Signal.Source == source {
			return e.Signal.Text
		}
	}
	t.Fatalf("%s has no signal of %s", path, source)
	return ""
}
