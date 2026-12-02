package agents_test

import (
	"testing"

	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/agents"
)

// S1-3: what the agents pack registers. R10.3: its ceiling is show, and its
// sources default to private with llm deny.
func TestAgentsRegister(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2

	var r kit.Registry
	agents.Register(&r)

	d, ok := r.Source("agents.notify")
	if !ok {
		t.Fatalf("agents.notify isn't registered; sources: %v", r.Sources())
	}
	want := kit.SourceDef{
		Kind:        kit.KindPush,
		Ceiling:     kit.Show,
		Sensitivity: kit.Private,
		LLM:         kit.LLMDeny,
	}
	if d.Kind != want.Kind || d.Ceiling != want.Ceiling || d.Sensitivity != want.Sensitivity || d.LLM != want.LLM {
		t.Errorf("agents.notify = {Kind: %q, Ceiling: %v, Sensitivity: %q, LLM: %q}, want {Kind: %q, Ceiling: %v, Sensitivity: %q, LLM: %q}",
			d.Kind, d.Ceiling, d.Sensitivity, d.LLM, want.Kind, want.Ceiling, want.Sensitivity, want.LLM)
	}
	if d.Poll != nil {
		t.Errorf("agents.notify has a Poll factory; a push source's runtime makes it")
	}
	if got := r.Sources(); len(got) != 1 {
		t.Errorf("sources = %v, want only agents.notify", got)
	}
}

// S1-3: the template's exact lines. R3.6: a digest of N reads "N agents
// done"; the core's digest gives its candidate the fact n (task 3.4).
func TestAgentsTemplates(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2

	var r kit.Registry
	agents.Register(&r)

	tpl, ok := r.Template("agents.notice")
	if !ok {
		t.Fatalf("agents.notice isn't registered; templates: %v", r.Templates())
	}
	if got := tpl.Type(); got != "notice" {
		t.Errorf("Type() = %q, want notice", got)
	}

	for _, tc := range []struct {
		name string
		c    kit.Candidate
		want string
	}{
		{"one notice", kit.Candidate{Key: "agents:build", Source: "agents", Template: "agents.notice", Class: kit.Show,
			Text: "claude: llm-bar tests green"}, "claude: llm-bar tests green"},
		{"digest of 3", kit.Candidate{Key: "agents:digest", Source: "agents", Template: "agents.notice", Class: kit.Show,
			Facts: map[string]any{"n": 3}, Text: "claude: docs written"}, "3 agents done"},
		// A window of one notice is that notice (contrib/claude-code/hooks.md:
		// "travel-bar shows it as a notice, such as `claude: llm-bar done`").
		{"digest of 1", kit.Candidate{Key: "agents:digest", Source: "agents", Template: "agents.notice", Class: kit.Show,
			Facts: map[string]any{"n": int64(1)}, Text: "claude: llm-bar done"}, "claude: llm-bar done"},
		// The same digest after a recording is read back as TOML or JSON.
		{"digest of 3, int64", kit.Candidate{Source: "agents", Facts: map[string]any{"n": int64(3)}}, "3 agents done"},
		{"digest of 3, float64", kit.Candidate{Source: "agents", Facts: map[string]any{"n": float64(3)}}, "3 agents done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lines, err := tpl.Render(tc.c, nil)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			if len(lines) != 1 || lines[0] != tc.want {
				t.Errorf("Render = %q, want [%q]", lines, tc.want)
			}
		})
	}
}
