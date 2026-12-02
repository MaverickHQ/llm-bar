package e2e

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// TestStatusJSONShape (S1-1, R2.6, R8.4, N5): `llm-bar status --json`, run as
// a process against a running serve, reports each source's health (ok, age
// and last success), the LLM's state, the paired pager, and each op's spend.
//
// Worked by hand: triage's one call used 2,000 input and 100 output tokens
// on claude-opus-5-5, at the example's $4 and $20 per million: $0.008 +
// $0.002 = $0.010.
func TestStatusJSONShape(t *testing.T) {
	r := newRig(t)
	oneDisruption(t, r)
	script := r.llmScript(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"minor","line":"Diverted away from your stop"},"usage":{"input_tokens":2000,"output_tokens":100}}`)
	r.serve(t, "--clock", fixtureTime, "--llm-script", script)
	d := r.pagerOn(t)
	cardWhere(t, d, "", isNotice) // triage has run

	stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
	if code != 0 {
		t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
	}
	var st struct {
		Sources []struct {
			Name        string     `json:"name"`
			OK          *bool      `json:"ok"`
			AgeS        *int64     `json:"age_s"`
			LastSuccess *time.Time `json:"last_success"`
		} `json:"sources"`
		LLM     string `json:"llm"`
		Devices []struct {
			Name      string `json:"name"`
			Connected *bool  `json:"connected"`
		} `json:"devices"`
		Spend []struct {
			Op           string   `json:"op"`
			Calls        *int     `json:"calls"`
			InputTokens  *int64   `json:"input_tokens"`
			OutputTokens *int64   `json:"output_tokens"`
			USD          *float64 `json:"usd"`
		} `json:"spend"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("status --json printed what isn't JSON: %v\n%s", err, stdout)
	}

	var names []string
	start, _ := time.Parse(time.RFC3339, fixtureTime)
	for _, s := range st.Sources {
		names = append(names, s.Name)
		if s.OK == nil || !*s.OK || s.AgeS == nil || *s.AgeS < 0 || *s.AgeS > 60 || s.LastSuccess == nil ||
			s.LastSuccess.Before(start) || s.LastSuccess.After(start.Add(time.Minute)) {
			t.Errorf("source %s: ok %v, age_s %v, last_success %v; want ok, a small age and a success just after %s", s.Name, s.OK, s.AgeS, s.LastSuccess, fixtureTime)
		}
	}
	// status is the tube lines' status (phase 2's R4.1), and vehicles the
	// followed vehicles' arrivals (ADR 0021's decision 10): with none
	// followed, it has nothing to fetch, which is a success.
	if want := []string{"arrivals", "disruptions", "status", "vehicles", "weather"}; !slices.Equal(names, want) {
		t.Errorf("status names sources %q; want %q", names, want)
	}
	if st.LLM != "ok" {
		t.Errorf("llm is %q; want ok", st.LLM)
	}
	if len(st.Devices) != 1 || st.Devices[0].Name != "pager-01" || st.Devices[0].Connected == nil || !*st.Devices[0].Connected {
		t.Errorf("devices are %+v; want pager-01, connected", st.Devices)
	}
	var ops []string
	for _, s := range st.Spend {
		ops = append(ops, s.Op)
		if s.Calls == nil || s.InputTokens == nil || s.OutputTokens == nil || s.USD == nil {
			t.Errorf("spend for %s lacks a field: %s", s.Op, stdout)
			continue
		}
		if s.Op == "triage" && (*s.Calls != 1 || *s.InputTokens != 2000 || *s.OutputTokens != 100 || *s.USD != 0.010) {
			t.Errorf("triage's spend is %d calls, %d in, %d out, $%v; want 1 call, 2000 in, 100 out, $0.010", *s.Calls, *s.InputTokens, *s.OutputTokens, *s.USD)
		}
	}
	if want := []string{"ask", "brief", "triage"}; !slices.Equal(ops, want) {
		t.Errorf("status gives spend for %q; want each op, %q", ops, want)
	}
}

// TestStatusReportsFirmwareAndBoard (S2-2, devsim; phase 3's 1.6, R2.1,
// R9.1): with devsim linked to serve, `status --json` lists the bar's fw, as
// its hello gave it (the fixture's), and no board_sent while the app is off
// and the bar has had only the off card, a notice. Once a session is on and
// serve has sent the bar its first board card, board_sent is when, on
// serve's clock. It also gives needs_owner, the providers whose terms the
// profile hasn't accepted (R7.5): a list, empty until lane ai's 5.6 fills
// it.
func TestStatusReportsFirmwareAndBoard(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", fixtureTime)
	d := r.pager(t)
	cardWhere(t, d, "session:off", func(protocol.Card) bool { return true }) // linked: hello answered
	var hello struct {
		FW string `json:"fw"`
	}
	if err := json.Unmarshal([]byte(fixture(t, "to-host/valid/hello-board.ndjson")), &hello); err != nil || hello.FW == "" {
		t.Fatalf("the hello fixture's fw: %q, %v", hello.FW, err)
	}
	type device struct {
		Name      string     `json:"name"`
		Connected bool       `json:"connected"`
		FW        string     `json:"fw"`
		BoardSent *time.Time `json:"board_sent"`
	}
	status := func() (devices []device, needsOwner []string, raw string) {
		t.Helper()
		stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
		if code != 0 {
			t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
		}
		var st struct {
			Devices    []device  `json:"devices"`
			NeedsOwner *[]string `json:"needs_owner"`
		}
		if err := json.Unmarshal([]byte(stdout), &st); err != nil {
			t.Fatalf("status --json printed what isn't JSON: %v\n%s", err, stdout)
		}
		if st.NeedsOwner == nil {
			t.Fatalf("status --json has no needs_owner list: %s", stdout)
		}
		return st.Devices, *st.NeedsOwner, stdout
	}

	devs, needs, raw := status()
	if len(devs) != 1 || !devs[0].Connected || devs[0].FW != hello.FW || devs[0].BoardSent != nil {
		t.Errorf("before a session: devices %s; want pager-01, connected, fw %q, and no board_sent", raw, hello.FW)
	}
	if len(needs) != 0 {
		t.Errorf("needs_owner is %q; want none until lane ai's 5.6", needs)
	}

	r.on(t)
	board := cardWhere(t, d, "", func(c protocol.Card) bool { return c.Type == "board" })
	start, _ := time.Parse(time.RFC3339, fixtureTime)
	devs, _, raw = status()
	if len(devs) != 1 || devs[0].FW != hello.FW || devs[0].BoardSent == nil ||
		devs[0].BoardSent.Before(start) || devs[0].BoardSent.After(start.Add(time.Minute)) {
		t.Errorf("after the board card %s: devices %s; want fw %q and board_sent just after %s", board.ID, raw, hello.FW, fixtureTime)
	}
}

// TestPollErrorLoggedAndShown (S1-13, F27, R2.6): Open-Meteo answers 503.
// serve logs the weather source's failure, naming the 503, and `status`
// shows it: in --json, weather is not ok and its error names the 503; in the
// table, the 503 is on weather's row. Neither holds the request's URL.
func TestPollErrorLoggedAndShown(t *testing.T) {
	r := newRig(t)
	r.fx.Script("/v1/forecast", fixturesrv.Reply{Status: http.StatusServiceUnavailable})
	r.serve(t, "--clock", fixtureTime)
	r.on(t) // the example app polls only in a session (phase 2's R1.1)

	line := r.waitLog(t, "weather", "503")
	if strings.Contains(line, r.fx.URL) {
		t.Errorf("serve's log line holds the request's URL: %s", line)
	}

	stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
	if code != 0 {
		t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
	}
	var st struct {
		Sources []struct {
			Name  string `json:"name"`
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		} `json:"sources"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("status --json printed what isn't JSON: %v\n%s", err, stdout)
	}
	for _, s := range st.Sources {
		if s.Name == "weather" && (s.OK || !strings.Contains(s.Error, "503") || strings.Contains(s.Error, r.fx.URL)) {
			t.Errorf("status --json gives weather ok %v, error %q; want not ok and an error naming the 503", s.OK, s.Error)
		}
		if s.Name != "weather" && s.Error != "" {
			t.Errorf("status --json gives %s, which is healthy, the error %q", s.Name, s.Error)
		}
	}

	table, _, _ := r.llmBarCLI(t, "status")
	found := false
	for _, row := range strings.Split(table, "\n") {
		if strings.HasPrefix(row, "weather") && strings.Contains(row, "503") {
			found = true
		}
	}
	if !found {
		t.Errorf("status's table has no weather row naming the 503:\n%s", table)
	}
}

// TestStatusSaysStale (S1-1, R2.6 amended, ADR 0020's decision 9, task
// 17.4i): a source whose last success is older than twice its interval is
// stale: the arrivals, every 30 s, at 61 s since their last success, and not
// at 59 s. serve runs at 4 times the real rate; the arrivals succeed at
// first, then answer 503. Each `status --json` while they fail must give
// "stale" exactly when its age_s is over 60 (at exactly 60, either: it's
// whole seconds), and the test must see both sides of that line. The table says "stale" in its OK column for them.
func TestStatusSaysStale(t *testing.T) {
	r := newRig(t)
	r.fx.Script(arrivalsURL, fixturesrv.Reply{File: "tfl/arrivals_1.json"}, fixturesrv.Reply{Status: http.StatusServiceUnavailable})
	// At 4 times the real rate, the 50 to 60 s window the test must sample
	// is 2.5 s of real time, and over 60 s comes 15 s after the success. At 10
	// times it was 1 s, and one `status` call, which starts a process, can take
	// that long when the suite loads the machine: the window was missed.
	r.serve(t, "--clock", fixtureTime, "--speed", "4")
	r.on(t) // the example app polls only in a session (phase 2's R1.1)
	var fresh, stale bool
	deadline := time.Now().Add(60 * time.Second)
	for !(fresh && stale) && time.Now().Before(deadline) {
		stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
		if code != 0 {
			t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
		}
		var st struct {
			Sources []struct {
				Name  string `json:"name"`
				OK    bool   `json:"ok"`
				AgeS  int64  `json:"age_s"`
				Stale *bool  `json:"stale"`
			} `json:"sources"`
		}
		if err := json.Unmarshal([]byte(stdout), &st); err != nil {
			t.Fatal(err)
		}
		for _, s := range st.Sources {
			if s.Name != "arrivals" || s.OK {
				continue
			}
			// age_s is whole seconds, so at 60 the age may be just over 60 s: either.
			if s.Stale == nil || s.AgeS != 60 && *s.Stale != (s.AgeS > 60) {
				t.Fatalf("arrivals at age_s %d give stale %v; want %v, over twice its 30 s", s.AgeS, s.Stale, s.AgeS > 60)
			}
			fresh = fresh || s.AgeS >= 50 && s.AgeS < 60
			stale = stale || s.AgeS > 60
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !fresh || !stale {
		t.Fatalf("status never showed the arrivals failing both at 50 to 60 s (%v) and over 60 s (%v) since their last success", fresh, stale)
	}
	table, _, _ := r.llmBarCLI(t, "status")
	found := false
	for _, row := range strings.Split(table, "\n") {
		found = found || strings.HasPrefix(row, "arrivals") && strings.Contains(row, "stale")
	}
	if !found {
		t.Errorf("status's table doesn't say the arrivals are stale:\n%s", table)
	}
}

// TestStatusSaysSnoozedUntil (S1-1, R4.9, ADR 0020's decision 3, task
// 17.4f): after the pager's snooze 30 (PWR held, as the example maps it),
// `llm-bar status` says "snoozed until HH:MM" in the profile's time, and
// --json gives snoozed_until. Worked by hand: serve's clock starts at
// 23:14:00 UTC on 31 October, which is London's time that day, and the
// snooze comes within seconds, so it ends at 23:44. Before the snooze,
// status says nothing of one, and --json has no snoozed_until.
func TestStatusSaysSnoozedUntil(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", fixtureTime)
	d := r.pagerOn(t)
	cardFor(t, d, ltz1294)
	if stdout, _, _ := r.llmBarCLI(t, "status", "--json"); strings.Contains(stdout, "snoozed_until") {
		t.Errorf("status --json before any snooze gives snoozed_until: %s", stdout)
	}

	if err := d.Send(`{"t":"verb","verb":"snooze","mins":30}`); err != nil {
		t.Fatal(err)
	}
	var st struct {
		SnoozedUntil *time.Time `json:"snoozed_until"`
	}
	deadline := time.Now().Add(waitFor)
	for st.SnoozedUntil == nil && time.Now().Before(deadline) {
		stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
		if code != 0 {
			t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
		}
		if err := json.Unmarshal([]byte(stdout), &st); err != nil {
			t.Fatalf("status --json printed what isn't JSON: %v\n%s", err, stdout)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if st.SnoozedUntil == nil || st.SnoozedUntil.UTC().Format("15:04") != "23:44" {
		t.Fatalf("status --json gives snoozed_until %v; want 23:44 on 31 October", st.SnoozedUntil)
	}
	table, _, _ := r.llmBarCLI(t, "status")
	if !strings.Contains(table, "snoozed until 23:44") {
		t.Errorf("status doesn't say \"snoozed until 23:44\":\n%s", table)
	}
}
