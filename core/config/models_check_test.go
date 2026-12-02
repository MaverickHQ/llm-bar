package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/config"
)

// d42Profile is design D42's [llm], as the setup page writes it: a
// provider, one tested model for all three ops, the provider's terms
// accepted with their date, and phase 2's daily budget.
const d42Profile = `[llm]
provider  = "claude"
models    = { triage = "claude-opus-5-5", brief = "claude-opus-5-5", ask = "claude-opus-5-5" }
accepted  = ["claude 2026-11-29"]
daily_usd = 1.00
`

// modelProblem loads app with the profile file profile, and checks it
// gives one problem, in the profile at line, of field, saying what.
func modelProblem(t *testing.T, name, app, profile string, line int, field, what string) {
	t.Helper()
	path := writeFile(t, "profile.toml", profile)
	_, problems := config.Load(app, path, "")
	if len(problems) != 1 {
		t.Errorf("%s: problems %q; want one, profile:%d: %s: …%s…", name, problems, line, field, what)
		return
	}
	p := problems[0]
	if p.File != path || p.Line != line || p.Field != field || !strings.Contains(p.What, what) {
		t.Errorf("%s: problem %s; want %s:%d: %s: …%s…", name, p, path, line, field, what)
	}
}

// TestCheckModels (S1-12; phase 3's R7.3, R7.5, D41, D42): the profile's
// [llm] takes models, an op's model each, and accepted, the providers whose
// terms the owner accepted, each with its date. The D42 example loads with
// no problem: each op calls its model, and the profile holds its accepted.
// check refuses, each as one problem at its line of the profile:
//   - a model that isn't in models.toml, the tested models beside the app
//     (D41): Claude Sonnet 5.5 has a price, but failed 17.3's gates;
//   - provider = "none" with models of the profile's own (D42);
//   - with no models.toml beside the app, any model of the profile's own;
//   - an accepted entry that isn't "<provider> <YYYY-MM-DD>" of a provider
//     the app configures: without its date, or of a provider the app
//     doesn't have. The acceptance is recorded with its date (R7.5,
//     decision 7).
//
// A model that's the app's own [profile.llm] default for its op isn't the
// profile's own: it changes nothing, and the default's are its developer's
// (D41) and ignored under No AI (D42). The setup page saves the defaults
// into the profile (phase 2's draft), so the No AI case passes with them.
//
// A provider whose terms aren't in accepted isn't refused (ADR 0014's
// decision 17, R7.5, D42): its ops use their templates (5.6).
func TestCheckModels(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, problems := config.Load(exampleApp, writeFile(t, "profile.toml", d42Profile), "")
	for _, p := range problems {
		t.Errorf("the D42 example: problem %s", p)
	}
	for _, op := range a.Ops {
		if model, _ := op.Params.String("model"); model != "claude-opus-5-5" {
			t.Errorf("with the D42 example, ops.%s calls %q; want claude-opus-5-5, the profile's", op.Name, model)
		}
	}
	if got := a.Profile.LLM.Accepted; !slices.Equal(got, []string{"claude 2026-11-29"}) {
		t.Errorf("the D42 example's accepted is %q; want [\"claude 2026-11-29\"]", got)
	}
	_, problems = config.Load(exampleApp, writeFile(t, "profile.toml", strings.Replace(d42Profile, `"claude"`, `"none"`, 1)), "")
	for _, p := range problems {
		t.Errorf("No AI with the default's models, as the setup page saves them: problem %s", p)
	}

	modelProblem(t, "an untested model", exampleApp, `[llm]
provider = "claude"
models   = { triage = "claude-sonnet-5-5", brief = "claude-opus-5-5", ask = "claude-opus-5-5" }
accepted = ["claude 2026-11-29"]
`, 3, "llm.models.triage", "isn't a tested model")

	modelProblem(t, "No AI with models", exampleApp, `[llm]
provider = "none"
models   = { triage = "claude-sonnet-5-5", brief = "claude-opus-5-5", ask = "claude-opus-5-5" }
`, 3, "llm.models", "No AI")

	modelProblem(t, "terms without their date", exampleApp, `[llm]
provider = "claude"
models   = { triage = "claude-opus-5-5", brief = "claude-opus-5-5", ask = "claude-opus-5-5" }
accepted = ["claude"]
`, 4, "llm.accepted[0]", `"<provider> <YYYY-MM-DD>"`)

	modelProblem(t, "terms of a provider the app doesn't have", exampleApp, `[llm]
provider = "claude"
accepted = ["openai 2026-11-29"]
`, 3, "llm.accepted[0]", `"openai"`)

	// The shipped app, in a folder of its own, without its models.toml.
	b, err := os.ReadFile(exampleApp)
	if err != nil {
		t.Fatal(err)
	}
	alone := filepath.Join(t.TempDir(), "llm-bar.toml")
	if err := os.WriteFile(alone, b, 0o600); err != nil {
		t.Fatal(err)
	}
	modelProblem(t, "no models.toml", alone, `[llm]
provider = "claude"
models   = { triage = "claude-sonnet-5-5" }
`, 3, "llm.models.triage", "models.toml")

	// The review's finding 3: a profile that chooses MiniMax, with its terms
	// and its key, and no models, would call it with the app's default
	// models, Claude's. MiniMax has no tested model, so it's refused.
	secrets := writeFile(t, "secrets.toml", "[llm]\nminimax_api_key = \"mm-test-key-not-real\"\n")
	profile := writeFile(t, "profile.toml", "[llm]\nprovider = \"minimax\"\naccepted = [\"minimax 2026-11-29\"]\n")
	_, problems = config.Load(exampleApp, profile, secrets)
	if len(problems) != 1 || problems[0].File != profile || problems[0].Line != 2 || problems[0].Field != "llm.provider" || !strings.Contains(problems[0].What, "no tested model") {
		t.Errorf("MiniMax with the app's default models: problems %q; want one, profile:2: llm.provider: …no tested model…", problems)
	}

	// The review's finding 7: an app can't accept the terms for its owner.
	// The shipped app with an accepted of its own, in its [profile.llm], and
	// a profile that chooses claude without one: claude still needs the
	// owner.
	b, err = os.ReadFile(exampleApp)
	if err != nil {
		t.Fatal(err)
	}
	app := writeFile(t, "llm-bar.toml", strings.Replace(string(b), "daily_usd = 1.00", "accepted  = [\"claude 2026-11-29\"]\ndaily_usd = 1.00", 1))
	a, _ = config.Load(app, writeFile(t, "profile.toml", "[llm]\nprovider = \"claude\"\n"), "")
	if got := config.NeedsOwner(a); !slices.Equal(got, []string{"claude"}) || len(a.Profile.LLM.Accepted) > 0 {
		t.Errorf("with the app's own accepted: needs_owner %q, accepted %q; want [claude] and none, the profile's alone", got, a.Profile.LLM.Accepted)
	}
}

// TestModelsShapesAndNoAIsName (S1-12; D42, D43): the profile's [llm]
// models is a table of a model's id for each of the app's ops, so check
// refuses, at the profile's own field, models that isn't a table, an id
// that isn't a string, and an op the app doesn't have. And "none" is No AI,
// never a provider's name, so an app's [llm.providers.none] is refused.
// Other problems may follow from each (an op whose model no longer
// resolves), so each case looks for its own among them. (Added by lane
// ai's review: these checks had no test.)
func TestModelsShapesAndNoAIsName(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct{ name, models, field, what string }{
		{"not a table", `models = "claude-opus-5-5"`, "llm.models", "want a table"},
		{"an id that isn't a string", `models = { triage = 5 }`, "llm.models.triage", "want a model's id"},
		{"an op the app doesn't have", `models = { tidy = "claude-opus-5-5" }`, "llm.models.tidy", `no op "tidy"`},
	} {
		profile := writeFile(t, "profile.toml", "[llm]\nprovider = \"claude\"\n"+tc.models+"\n")
		_, problems := config.Load(exampleApp, profile, "")
		if !slices.ContainsFunc(problems, func(p config.Problem) bool {
			return p.File == profile && p.Line == 3 && p.Field == tc.field && strings.Contains(p.What, tc.what)
		}) {
			t.Errorf("%s: problems %q; want among them profile:3: %s: …%s…", tc.name, problems, tc.field, tc.what)
		}
	}

	b, err := os.ReadFile(exampleApp)
	if err != nil {
		t.Fatal(err)
	}
	app := writeFile(t, "llm-bar.toml", string(b)+"\n[llm.providers.none]\nbase_url = \"http://127.0.0.1:9\"\n")
	_, problems := config.Load(app, "", "")
	if !slices.ContainsFunc(problems, func(p config.Problem) bool {
		return p.File == app && p.Field == "llm.providers.none" && strings.Contains(p.What, "No AI")
	}) {
		t.Errorf("an app with [llm.providers.none]: problems %q; want one at llm.providers.none saying it's No AI", problems)
	}
}

// phaseTwoProfile is the owner's profile in phase 2's form, as phase 2's
// page saved it: every station's part, and a provider in [llm] with no
// models and no accepted (D42; ADR 0014's decision 17).
const phaseTwoProfile = `timezone     = "Europe/London"
quiet_hours  = "22:30-06:45"
tube_lines   = ["victoria", "central"]
tube_station = "Oxford Circus"

[windows.commute]
days = "Mon-Fri"
at   = "07:30-09:00"

[places.home]
tfl_stop  = "490000173RC"
walk      = "4m"
direction = "towards Marylebone"
routes    = ["453", "88"]

[session]
default = "90m"
warn    = true

[display]
theme = "platform"

[llm]
provider  = "claude"
daily_usd = 1.00
brief_at  = "07:35"
`

// TestDefaultModelsResolve (S1-12; R7.6, R7.8, D42): the shipped app with No
// AI, its own default with no profile, and the owner's phase-2-form profile,
// which names a provider and no models, both load with no problem. Each op's
// model, ${profile.llm.models.<op>}, resolves to one of the tested models in
// the shipped models.toml (D41), since the app's [profile.llm] default holds
// a tested model per op.
func TestDefaultModelsResolve(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ms, err := config.LoadModels(shippedModels)
	if err != nil {
		t.Fatal(err)
	}
	var tested []string
	for _, m := range ms.Models {
		tested = append(tested, m.ID)
	}
	for _, tc := range []struct{ name, profile string }{
		{"No AI, the shipped default", ""},
		{"the owner's phase-2-form profile", writeFile(t, "profile.toml", phaseTwoProfile)},
	} {
		a, problems := config.Load(exampleApp, tc.profile, "")
		for _, p := range problems {
			t.Errorf("%s: problem %s", tc.name, p)
		}
		if len(a.Ops) != 3 {
			t.Errorf("%s: %d ops; want triage, brief and ask", tc.name, len(a.Ops))
		}
		for _, op := range a.Ops {
			if model, err := op.Params.String("model"); err != nil || !slices.Contains(tested, model) {
				t.Errorf("%s: ops.%s's model is %q (%v); want a tested model, one of %q", tc.name, op.Name, op.Params["model"], err, tested)
			}
		}
	}
}
