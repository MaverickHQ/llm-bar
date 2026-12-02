package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/config"
)

// providersApp names two providers: Claude, keyed from the environment, and
// MiniMax's Anthropic-compatible endpoint, keyed from secrets.toml, with
// structured output through a forced tool and no effort (ADR 0007). Triage
// names MiniMax; ask names none, so it's Claude's.
const providersApp = `[app]
name = "demo"

[llm.providers.claude]
key        = "env:LLMBAR_TEST_CLAUDE_KEY"
structured = "output_config"
effort     = true

[llm.providers.minimax]
base_url   = "https://api.minimax.io/anthropic"
key        = "secret:minimax_api_key"
structured = "tool"
effort     = false

[ops.triage]
provider = "minimax"
model    = "MiniMax-M3"

[ops.ask]
model = "claude-sonnet-5-5"

[prices]
"MiniMax-M3"        = { input = 0.30, output = 1.20 }
"claude-sonnet-5-5" = { input = 2.00, output = 10.00 }
`

// TestProvidersFromConfig (S1-12, R8.8, ADR 0007): [llm.providers.<name>]
// takes base_url, key (secret:<name>, read from secrets.toml's [llm], or
// env:<VAR>), structured (output_config or tool) and effort; each op names
// its provider, and one that names none has Claude's. The keys resolve, and
// print as [redacted]. Each bad file (bad_provider_*.toml) is one problem,
// through TestEachBadFileGivesItsProblem: an unknown provider, a key written
// in the app's file, an unknown structured.
func TestProvidersFromConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("LLMBAR_TEST_CLAUDE_KEY", "claude-test-key-not-real")
	dir := t.TempDir()
	app := filepath.Join(dir, "app.toml")
	secrets := filepath.Join(dir, "secrets.toml")
	if err := os.WriteFile(app, []byte(providersApp), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secrets, []byte("[llm]\nminimax_api_key = \"minimax-test-key-not-real\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a, problems := config.Load(app, "", secrets, config.WithRegistry(demoRegistry()))
	if len(problems) > 0 {
		t.Fatalf("problems: %q", problems)
	}
	mm, ok := a.Providers["minimax"]
	if !ok || mm.BaseURL != "https://api.minimax.io/anthropic" || mm.Structured != "tool" || mm.Effort || string(mm.Key) != "minimax-test-key-not-real" {
		t.Errorf("minimax is %+v (key %q); want its base_url, tool, no effort and the secret's key", mm, string(mm.Key))
	}
	cl, ok := a.Providers["claude"]
	if !ok || cl.BaseURL != "" || cl.Structured != "output_config" || !cl.Effort || string(cl.Key) != "claude-test-key-not-real" {
		t.Errorf("claude is %+v (key %q); want the default base URL, output_config, effort and the environment's key", cl, string(cl.Key))
	}
	if s := mm.Key.String(); s != "[redacted]" {
		t.Errorf("a key prints as %q; want [redacted]", s)
	}
	want := map[string]string{"triage": "minimax", "ask": "claude"}
	for _, op := range a.Ops {
		if op.Provider != want[op.Name] {
			t.Errorf("ops.%s's provider is %q; want %q", op.Name, op.Provider, want[op.Name])
		}
	}
}

// claudeSecretApp keys Claude, on the SDK's own endpoint (no base_url),
// from secrets.toml's [llm] anthropic_api_key, as the example app does from
// task 17.3 (17.2's choice).
const claudeSecretApp = `[app]
name = "demo"

[llm.providers.claude]
key = "secret:anthropic_api_key"

[ops.ask]
model = "claude-sonnet-5-5"

[prices]
"claude-sonnet-5-5" = { input = 2.00, output = 10.00 }
`

// TestAbsentClaudeSecretLeavesItToTheSDK (S1-12, R8.8, task 17.3): with the
// secret, claude's key is the secret's. Without it (no secrets file, or no
// anthropic_api_key in its [llm]), that's no problem: claude is the SDK's own
// endpoint, so its key is "" and the SDK finds one as it did before 17.3
// (ANTHROPIC_API_KEY, or ant auth's profile). A provider with its own
// base_url has no such fallback: a missing key there is still a problem
// (TestProviderKeyNeverShown).
func TestAbsentClaudeSecretLeavesItToTheSDK(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	app := filepath.Join(dir, "app.toml")
	if err := os.WriteFile(app, []byte(claudeSecretApp), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, secrets, want string
	}{
		{"no secrets file", "", ""},
		{"no such secret", "[llm]\nminimax_api_key = \"minimax-test-key-not-real\"\n", ""},
		{"the secret", "[llm]\nanthropic_api_key = \"sk-ant-test-not-real\"\n", "sk-ant-test-not-real"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			secrets := filepath.Join(t.TempDir(), "secrets.toml")
			if tc.secrets != "" {
				if err := os.WriteFile(secrets, []byte(tc.secrets), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			a, problems := config.Load(app, "", secrets, config.WithRegistry(demoRegistry()))
			if len(problems) > 0 {
				t.Fatalf("problems: %q; want none", problems)
			}
			cl := a.Providers["claude"]
			if string(cl.Key) != tc.want || cl.KeyFrom != "secret:anthropic_api_key" || cl.BaseURL != "" {
				t.Errorf("claude is %+v (key %q); want key %q from secret:anthropic_api_key, on the SDK's endpoint", cl, string(cl.Key), tc.want)
			}
		})
	}
}
