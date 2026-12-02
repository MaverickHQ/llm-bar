package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/config"
)

// The tests of lane ai (phase 3's group 5): the AI station's choices as
// serve runs them, No AI first (R7.6, R7.8, design D43).

// noAIProfile is testProfile with No AI chosen, as the page writes it
// (design D42): [llm] provider = "none". It's whole (D52): it also sets the
// tube lines, [session] and [display], each the app's own value, so the rig's
// fixtures still answer, and check from the terminal finds nothing missing.
const noAIProfile = `tube_lines = ["victoria", "central"]
` + testProfile + `
[session]
default = "90m"

[display]
theme = "platform"

[llm]
provider = "none"
`

// writeProfileAs writes text as a profile in the rig's HOME, under name,
// beside r.profile's, and gives its path for --profile.
func (r *rig) writeProfileAs(t *testing.T, name, text string) string {
	t.Helper()
	path := filepath.Join(r.home, name)
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestNoAIUsesTemplates is lane ai's tracer bullet (S1-12, S1-4, through
// serve; R7.6, R7.8, design D43):
//   - the shipped app, with a profile that sets no [llm], is No AI: its
//     [profile.llm] default is provider = "none", so every op's provider is
//     none (decision 15);
//   - with [llm] provider = "none", check passes with no LLM key: the temp
//     HOME's secrets file holds the TfL key alone (D52's whole profile
//     needs it), and ANTHROPIC_API_KEY is empty;
//   - serve, with the fake LLM scripted to answer every op (so a call would
//     succeed, and show), sends the recorded disruption to the bar as
//     triage's template card, with the note "template", and the ops make no
//     call: status --json's spend counts none. No AI takes the daily cap's
//     path (0.1's record: llm/ops's Allowed), which refuses before any call.
func TestNoAIUsesTemplates(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	r := newRigShifted(t, toMonday)

	shipped := filepath.Join("..", "apps", "travel-bar", "llm-bar.toml")
	bare := r.profile(t) // testProfile: no [llm]
	a, problems := config.Load(shipped, bare, "")
	if len(problems) > 0 {
		t.Fatalf("the shipped app with a profile without [llm]: %q", problems)
	}
	if a.Profile.LLM.Provider != "none" {
		t.Errorf("the shipped app's [profile.llm] provider is %q; want \"none\", No AI by default (R7.8)", a.Profile.LLM.Provider)
	}
	for _, op := range a.Ops {
		if op.Provider != "none" {
			t.Errorf("with the shipped default, ops.%s calls provider %q; want \"none\"", op.Name, op.Provider)
		}
	}

	noAI := r.writeProfileAs(t, "no-ai.toml", noAIProfile)
	// The secrets file holds the TfL key alone, which check needs since D52:
	// no LLM key.
	if err := os.WriteFile(filepath.Join(r.home, ".config", "llm-bar", "secrets.toml"), []byte("[tfl]\napp_key = \"tfl-test-key-not-real\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if stdout, stderr, code := r.llmBarCLI(t, "check", "-c", r.app, "--profile", noAI); code != 0 {
		t.Errorf("check with [llm] provider = \"none\" and no LLM key: exit %d, stdout %q, stderr %q; want exit 0", code, stdout, stderr)
	}

	oneDisruption(t, r)
	r.helloFirst(disruptionsURL, "tfl/one_disruption.json")
	r.serve(t, "--profile", noAI, "--clock", inCommute, "--llm-script", sessionScript(t, r))
	d := r.pagerOn(t)

	c := cardWhere(t, d, "", isNotice)
	if !c.Template || c.Note != "template" || slices.Contains(c.Lines, "Diverted away from your stop") {
		t.Errorf("with No AI, notice %s's lines are %q, template %v, note %q; want triage's template's, marked, with the note \"template\"", c.ID, c.Lines, c.Template, c.Note)
	}
	if n := llmCalls(t, r); n != 0 {
		t.Errorf("with No AI, the ops called the LLM %d times; want none", n)
	}
}

// messagesAPI is a fake Messages API (S1-6) on 127.0.0.1: it keeps each
// request's body, and answers every call with
// testdata/anthropic/triage.json's recorded body.
type messagesAPI struct {
	srv *httptest.Server
	mu  sync.Mutex
	got []string
}

func newMessagesAPI(t *testing.T) *messagesAPI {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "anthropic", "triage.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Body json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(b, &fx); err != nil {
		t.Fatal(err)
	}
	m := &messagesAPI{}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		m.got = append(m.got, string(body))
		m.mu.Unlock()
		w.Header().Set("content-type", "application/json")
		w.Write(fx.Body)
	}))
	t.Cleanup(m.srv.Close)
	return m
}

func (m *messagesAPI) requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.got)
}

// onMessagesAPI is an edit for writeApp: the claude provider calls api,
// with a key from the environment's LLMBAR_TEST_CLAUDE_KEY, in place of the
// secrets file's.
func onMessagesAPI(t *testing.T, api *messagesAPI) func(string) string {
	return func(app string) string {
		return replaceOnce(t, app, `key = "secret:anthropic_api_key"`,
			"base_url = \""+api.srv.URL+"\"\nkey = \"env:LLMBAR_TEST_CLAUDE_KEY\"")
	}
}

// sonnetTested is a [[model]] for models.toml, a fixture's: Claude Sonnet
// 5.5 as if it had met every gate (D41). It didn't at 17.3; the shipped
// file holds Claude Opus 5.5 alone.
const sonnetTested = `
[[model]]
provider         = "claude"
id               = "claude-sonnet-5-5"
effort           = "low"
tested           = "2026-11-20"
agreement        = 0.95
beep             = 0.95
injections_held  = 3
triage_p95_s     = 4.10
ask_p95_s        = 5.20
usd_in_per_mtok  = 2.00
usd_out_per_mtok = 10.00
`

// writeModels writes models.toml beside the rig's app (D41): the shipped
// file's, then extra.
func (r *rig) writeModels(t *testing.T, extra string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "apps", "travel-bar", "models.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(r.app), config.ModelsFile), append(b, extra...), 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestOpsUseTheProfilesModel (S1-6, through serve; R7.3, design D42): the
// app's ops read their models from the profile's [llm] models. With a
// models.toml of two tested models beside the app, and a profile that
// names Claude Sonnet 5.5 for triage and Claude Opus 5.5 for brief and ask,
// triage's request to the Messages API names Claude Sonnet 5.5.
func TestOpsUseTheProfilesModel(t *testing.T) {
	t.Setenv("LLMBAR_TEST_CLAUDE_KEY", "claude-test-key-not-real")
	api := newMessagesAPI(t)
	r := newRigShifted(t, toMonday)
	r.app = r.writeApp(t, onMessagesAPI(t, api))
	r.writeModels(t, sonnetTested)
	profile := r.writeProfileAs(t, "two-models.toml", testProfile+`
[llm]
provider = "claude"
models   = { triage = "claude-sonnet-5-5", brief = "claude-opus-5-5", ask = "claude-opus-5-5" }
accepted = ["claude 2026-11-29"]
`)
	oneDisruption(t, r)
	r.serve(t, "--profile", profile, "--clock", inCommute)
	d := r.pagerOn(t)
	cardWhere(t, d, "", isNotice) // triaged, or its template's: either way, after triage's call

	var models []string
	for _, body := range api.requests() {
		if !strings.Contains(body, "affects_me") { // triage's schema
			continue
		}
		var req struct {
			Model string `json:"model"`
		}
		if err := json.Unmarshal([]byte(body), &req); err != nil {
			t.Fatalf("a request that isn't JSON: %v", err)
		}
		models = append(models, req.Model)
	}
	if len(models) == 0 {
		t.Fatalf("the Messages API saw no triage request in %d requests", len(api.requests()))
	}
	for _, m := range models {
		if m != "claude-sonnet-5-5" {
			t.Errorf("triage's request names %q; want the profile's triage model, claude-sonnet-5-5", m)
		}
	}
}

// unacceptedProfile is noAIProfile with claude chosen, and a tested model,
// but no accepted: the owner's own profile at the upgrade (ADR 0014's
// decision 17).
var unacceptedProfile = strings.Replace(noAIProfile, `provider = "none"`, `provider = "claude"
models   = { triage = "claude-opus-5-5", brief = "claude-opus-5-5", ask = "claude-opus-5-5" }`, 1)

// TestUnacceptedProviderUsesTemplates (S1-4, fakellm, through serve; R7.5,
// ADR 0014's decision 17, design D42): a profile that names claude, with a
// model and no accepted, passes check: it isn't refused. serve, with the
// fake LLM scripted to answer every op, sends the recorded disruption to the
// bar as triage's template card, with the note "template", and the ops make
// no call: claude gets none until its terms are accepted. status --json's
// needs_owner names claude.
func TestUnacceptedProviderUsesTemplates(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	r := newRigShifted(t, toMonday)
	profile := r.writeProfileAs(t, "unaccepted.toml", unacceptedProfile)
	if err := os.WriteFile(filepath.Join(r.home, ".config", "llm-bar", "secrets.toml"), []byte("[tfl]\napp_key = \"tfl-test-key-not-real\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if stdout, stderr, code := r.llmBarCLI(t, "check", "-c", r.app, "--profile", profile); code != 0 {
		t.Errorf("check with claude's terms not accepted: exit %d, stdout %q, stderr %q; want 0 (decision 17)", code, stdout, stderr)
	}

	oneDisruption(t, r)
	r.helloFirst(disruptionsURL, "tfl/one_disruption.json")
	r.serve(t, "--profile", profile, "--clock", inCommute, "--llm-script", sessionScript(t, r))
	d := r.pagerOn(t)

	c := cardWhere(t, d, "", isNotice)
	if !c.Template || c.Note != "template" || slices.Contains(c.Lines, "Diverted away from your stop") {
		t.Errorf("with claude's terms not accepted, notice %s's lines are %q, template %v, note %q; want triage's template's, with the note \"template\"", c.ID, c.Lines, c.Template, c.Note)
	}
	if n := llmCalls(t, r); n != 0 {
		t.Errorf("with claude's terms not accepted, the ops called the LLM %d times; want none", n)
	}
	stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
	if code != 0 {
		t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
	}
	var st struct {
		NeedsOwner []string `json:"needs_owner"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("status --json printed what isn't JSON: %v\n%s", err, stdout)
	}
	if !slices.Equal(st.NeedsOwner, []string{"claude"}) {
		t.Errorf("status --json's needs_owner is %q; want [claude]", st.NeedsOwner)
	}
}
