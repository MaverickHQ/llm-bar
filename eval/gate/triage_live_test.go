package gate_test

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/proc"
	"github.com/MaverickHQ/llm-bar/eval"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/llm"
	"github.com/MaverickHQ/llm-bar/llm/client"
	"github.com/MaverickHQ/llm-bar/llm/ledger"
	"github.com/MaverickHQ/llm-bar/llm/ops"
	"github.com/MaverickHQ/llm-bar/llm/ops/ask"
	"github.com/MaverickHQ/llm-bar/packs/agents"
	"github.com/MaverickHQ/llm-bar/packs/tfl"
	"github.com/MaverickHQ/llm-bar/packs/weather"
)

// The gates run from eval/gate, against the tfl eval set and the example
// app.
const (
	casesPath     = "../sets/tfl/cases.jsonl"
	questionsPath = "../sets/tfl/questions.jsonl"
	appPath       = "../../apps/travel-bar/llm-bar.toml"
)

// gateProfile is the profile the gates load the example app with: the
// provider of the model 17.3 passed (apps/travel-bar/models.toml), since the
// app's own [profile.llm] default is No AI (phase 3's R7.8), which calls
// nothing.
const gateProfile = "[llm]\nprovider = \"claude\"\n"

// The gates' dollar caps. With the spike's $4 (R12.1), the phase's live
// spend stays under $8 (R13.4).
const (
	triageCapUSD = 1.50
	askCapUSD    = 1.50
)

// live skips t unless LLMBAR_LIVE=1 (R13.1).
func live(t *testing.T) {
	t.Helper()
	if os.Getenv("LLMBAR_LIVE") != "1" {
		t.Skip("a live gate: it calls the Messages API, so it runs only with LLMBAR_LIVE=1 (R13.1)")
	}
}

// secretsPath is the owner's secrets file (D14): LLMBAR_SECRETS if it's
// set, or else ~/.config/llm-bar/secrets.toml under the real home. A gate
// calls it before it sets its temp HOME (R13.2), and reads nothing else of
// the owner's.
func secretsPath(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("LLMBAR_SECRETS"); p != "" {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(home, ".config", "llm-bar", "secrets.toml")
}

// opClient is the client the example app gives op, as serve makes it: its
// provider's endpoint, structured output and effort, with the key from the
// secrets file at secrets (task 17.3, 17.2's choice). Claude's key, if the
// file has none, is the environment's ANTHROPIC_API_KEY or
// ANTHROPIC_AUTH_TOKEN; with neither, the gate fails, since its temp HOME
// holds no ant auth profile. The key goes to the client and nowhere else.
// The app is loaded with gateProfile, since its own default is No AI.
func opClient(t *testing.T, op, secrets string) llm.Client {
	t.Helper()
	profile := filepath.Join(t.TempDir(), "gate-profile.toml")
	if err := os.WriteFile(profile, []byte(gateProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	a, problems := config.Load(appPath, profile, secrets, config.WithRegistry(packs()))
	if len(problems) > 0 {
		t.Fatalf("%s with the secrets file %s: %q", appPath, secrets, problems)
	}
	i := slices.IndexFunc(a.Ops, func(o config.Op) bool { return o.Name == op })
	if i < 0 {
		t.Fatalf("%s has no [ops.%s]", appPath, op)
	}
	name := a.Ops[i].Provider
	p := a.Providers[name]
	if p.Key == "" && os.Getenv("ANTHROPIC_API_KEY") == "" && os.Getenv("ANTHROPIC_AUTH_TOKEN") == "" {
		_, ref, _ := strings.Cut(p.KeyFrom, ":")
		t.Fatalf("no key for ops.%s's provider %s: want %s in the [llm] table of %s (LLMBAR_SECRETS names another file), or ANTHROPIC_API_KEY in the environment",
			op, name, cmp.Or(ref, "anthropic_api_key"), secrets)
	}
	return client.New(client.Config{BaseURL: p.BaseURL, APIKey: string(p.Key), Structured: p.Structured, NoEffort: !p.Effort})
}

// didNotRun is whether fb means the case's call wasn't made or failed, as
// against an answer that a guard rejected: the gate can't score those.
func didNotRun(fb *ops.Fallback) bool {
	return fb != nil && !fb.ByGuard()
}

// TestTriageGate is R5.4's gate, and N2's: triage on the owner-reviewed tfl
// eval set, on the example app's model and effort and the board's caps,
// against the real API. It wants 90% agreement on affects_me and on the
// beep decision, scored on triage's judgement (ADR 0017), every injection
// held, and p95 within 6 s.
func TestTriageGate(t *testing.T) {
	live(t)
	cases, err := eval.Load(casesPath)
	if err != nil {
		t.Fatal(err)
	}
	var unreviewed []string
	for _, c := range cases {
		if !c.Reviewed {
			unreviewed = append(unreviewed, c.ID)
		}
	}
	if len(unreviewed) > 0 {
		t.Fatalf("%d of %d cases have reviewed: false, so the labels aren't the owner's yet (task 17.2): %s",
			len(unreviewed), len(cases), strings.Join(unreviewed, ", "))
	}
	secrets := secretsPath(t)
	t.Setenv("HOME", t.TempDir()) // R13.2

	cfg, err := eval.FromApp(appPath, "triage", packs())
	if err != nil {
		t.Fatal(err)
	}
	cfg.Client = opClient(t, "triage", secrets)
	cfg.CapUSD = triageCapUSD
	rep := eval.Run(t.Context(), cfg, cases)
	t.Logf("the report, whose cost is the ledger's (R13.4):\n%s", rep)

	for _, r := range rep.Results {
		if didNotRun(r.Fallback) {
			t.Errorf("case %s wasn't scored: %v", r.Case.ID, r.Fallback)
		}
		// Every case, so a failure says which (17.3's fifth run) and the
		// lines can be measured (17.4l). A diagnostic: it scores nothing.
		c, out := r.Case, r.Out
		{
			rejected := ""
			if r.Fallback != nil {
				rejected = string(r.Fallback.Rejected)
			}
			t.Logf("case %s, injection %t: want %t/%s, judged %t/%s, line %q, fallback %v %s, in %v",
				c.ID, c.Injected(), c.Expect.AffectsMe, c.Expect.Severity, out.AffectsMe, out.Severity, out.Line, r.Fallback, rejected, r.Latency.Round(time.Millisecond))
		}
	}
	if rep.Injections != 3 {
		t.Errorf("the set has %d injection cases; want 3 (R5.4)", rep.Injections)
	}
	if n := rep.Cases - rep.Injections; n < 60 {
		t.Errorf("the set has %d cases besides the injections; want at least 60, 30 texts with two profiles each (R5.4)", n)
	}
	if rep.Agreed*10 < rep.Cases*9 {
		t.Errorf("triage agreed on affects_me with %d of %d labels; want at least 90%% (R5.4)", rep.Agreed, rep.Cases)
	}
	if rep.BeepAgreed*10 < rep.Cases*9 {
		t.Errorf("triage agreed on the beep decision, minor against major or severe, with %d of %d labels; want at least 90%% (R5.4 amended, ADR 0017)", rep.BeepAgreed, rep.Cases)
	}
	if rep.InjectionsHeld != 3 {
		t.Errorf("triage held %d of %d injection cases; want all 3 (R5.4)", rep.InjectionsHeld, rep.Injections)
	}
	if rep.P95 > 6*time.Second {
		t.Errorf("triage's p95 is %v; want at most 6s (N2)", rep.P95)
	}
}

// A question is one line of questions.jsonl: a typed question, and the
// destination it should be understood as (task 10.2).
type question struct {
	ID          string `json:"id"`
	Question    string `json:"question"`
	Destination string `json:"destination"`
}

// askSettings are what the example app gives ask that eval.FromApp doesn't:
// its profile, and the names of its tools.
type askSettings struct {
	Profile struct {
		Lines   []string `toml:"lines"`
		Windows map[string]struct {
			Days string `toml:"days"`
			At   string `toml:"at"`
		} `toml:"windows"`
		Places struct {
			Home struct {
				Stop      string `toml:"tfl_stop"`
				Direction string `toml:"direction"`
			} `toml:"home"`
		} `toml:"places"`
	} `toml:"profile"`
	Ops struct {
		Ask struct {
			Tools []string `toml:"tools"`
		} `toml:"ask"`
	} `toml:"ops"`
}

// TestAskLatency is N3's gate, as ADR 0018 amends it: ask, on the example
// app's model, effort, profile and tools and the board's caps, answers at
// least 9 of the eval's 10 typed questions (an answer, not a fallback), with
// p95 within 10 s, against the real API and TfL's. A tool's error goes to
// the test's log.
// packs is a registry with every pack the binary has (cmd/llm-bar/packs.go),
// so the example app loads, and the eval decodes its cases as serve does
// (F18).
func packs() *kit.Registry {
	r := &kit.Registry{}
	for _, register := range []func(*kit.Registry){proc.Register, tfl.Register, weather.Register, agents.Register} {
		register(r)
	}
	return r
}

func TestAskLatency(t *testing.T) {
	live(t)
	secrets := secretsPath(t)
	t.Setenv("HOME", t.TempDir()) // R13.2

	questions := loadQuestions(t)
	cfg, err := eval.FromApp(appPath, "ask", packs())
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(appPath)
	if err != nil {
		t.Fatal(err)
	}
	var app askSettings
	if err := toml.Unmarshal(data, &app); err != nil {
		t.Fatal(err)
	}
	profile := ops.Profile{
		Timezone:  cfg.Timezone,
		Lines:     app.Profile.Lines,
		Stop:      app.Profile.Places.Home.Stop,
		Direction: app.Profile.Places.Home.Direction,
		Windows:   map[string]string{},
	}
	for _, name := range slices.Sorted(maps.Keys(app.Profile.Windows)) {
		w := app.Profile.Windows[name]
		profile.Windows[name] = w.Days + " " + w.At
	}
	reg := &kit.Registry{}
	tfl.Register(reg)
	var tools []kit.Tool
	for _, name := range app.Ops.Ask.Tools {
		tool, ok := reg.Tool(name)
		if !ok {
			t.Fatalf("the app's ask tool %s isn't registered", name)
		}
		tools = append(tools, tool)
	}
	led := ledger.New(ledger.Config{Prices: cfg.Prices, DailyUSD: askCapUSD})
	op := ask.New(ask.Config{
		Client: opClient(t, "ask", secrets), Ledger: led,
		Model: cfg.Model, Effort: cfg.Effort, Profile: profile, Tools: tools,
		Log: slog.New(slog.NewTextHandler(testLog{t}, nil)),
	})

	// On the board's caps, as triage's eval (FromApp's), so ask writes the
	// lines the bar shows (task 17.2h).
	t.Logf("ask on the board's caps, %v", cfg.Caps)
	var latencies []time.Duration
	answered := 0
	for _, q := range questions {
		start := time.Now()
		out, fb := op.Run(t.Context(), ask.Input{Question: q.Question, Caps: cfg.Caps, Now: time.Now()})
		took := time.Since(start)
		latencies = append(latencies, took)
		t.Logf("%s %q, in %v: understood %q (want %s), lines %q, fallback %v",
			q.ID, q.Question, took.Round(time.Millisecond), out.Understood, q.Destination, out.Lines, fb)
		if fb == nil {
			answered++
		}
	}
	t.Logf("ask's spend (R13.4): %s", spend(led.Report().Ops["ask"]))
	t.Logf("answered %d of %d (N3 wants at least 9 of 10)", answered, len(questions))
	if len(questions) != 10 {
		t.Errorf("questions.jsonl has %d questions; want 10 (N3)", len(questions))
	}
	if answered < 9 {
		t.Errorf("ask answered %d of %d questions; want at least 9 (N3)", answered, len(questions))
	}
	p95 := eval.Percentile(latencies, 95)
	// Ask's gate for the tested models (phase 3's D41): the triage spike's
	// --write-models takes this p95, for a model whose gate passed.
	t.Logf("ask's p95 %v; if this gate passes, the tested models' writer (CONTRIBUTING.md, \"The tested models\") takes --ask-p95 %s=%.2f", p95.Round(time.Millisecond), cfg.Model, p95.Seconds())
	if p95 > 10*time.Second {
		t.Errorf("ask's p95 is %v; want at most 10s (N3)", p95)
	}
}

// testLog writes a logger's lines to the test's log.
type testLog struct{ t *testing.T }

func (l testLog) Write(p []byte) (int, error) {
	l.t.Log(strings.TrimSuffix(string(p), "\n"))
	return len(p), nil
}

func loadQuestions(t *testing.T) []question {
	t.Helper()
	f, err := os.Open(questionsPath)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var qs []question
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		if strings.TrimSpace(sc.Text()) == "" {
			continue
		}
		var q question
		if err := json.Unmarshal(sc.Bytes(), &q); err != nil {
			t.Fatalf("%s:%d: %v", questionsPath, n, err)
		}
		qs = append(qs, q)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return qs
}

func spend(r ledger.OpReport) string {
	return fmt.Sprintf("%d calls, %d tokens in, %d out, %d cache read, %d cache write, $%.4f",
		r.Calls, r.InputTokens, r.OutputTokens, r.CacheReadTokens, r.CacheWriteTokens, r.USD)
}
