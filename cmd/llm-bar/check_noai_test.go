package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// noAIApp is serveApp with the claude provider on a fake Messages API, its
// key in an environment variable that's empty, and triage on the profile's
// provider, as travel-bar's ops are (phase 2's R12.7).
func noAIApp(baseURL string) string {
	return serveApp + `
[llm.providers.claude]
base_url = "` + baseURL + `"
key      = "env:LLMBAR_TEST_NO_KEY"

[ops.triage]
provider = "${profile.llm.provider}"
model    = "claude-opus-5-5"

[prices]
"claude-opus-5-5" = { input = 4.00, output = 20.00 }
`
}

// TestCheckLiveSkipsTheLLMWithNoAI (S1-1, R7.6, design D43): with the
// profile's [llm] provider = "none", check --live passes with no LLM key,
// calls no provider (the fake Messages API sees nothing), and says the LLM
// is skipped, where it would list each provider's probe.
func TestCheckLiveSkipsTheLLMWithNoAI(t *testing.T) {
	shortHome(t)
	t.Setenv("LLMBAR_TEST_NO_KEY", "")
	claude := newFakeMessages(t)
	app := writeApp(t, noAIApp(claude.srv.URL))
	profile := filepath.Join(t.TempDir(), "profile.toml")
	if err := os.WriteFile(profile, []byte("[llm]\nprovider = \"none\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := llmBar(t, "check", "-c", app, "--profile", profile, "--live")
	if code != 0 {
		t.Fatalf("check --live with No AI: exit %d, stdout %q, stderr %q; want 0", code, out, errOut)
	}
	if got := claude.requests(); len(got) != 0 {
		t.Errorf("check --live with No AI called the provider %d times; want none", len(got))
	}
	if strings.Contains(out, "Each LLM provider the ops use") {
		t.Errorf("check --live with No AI lists providers to call:\n%s", out)
	}
	if !strings.Contains(out, "No AI") {
		t.Errorf("check --live with No AI doesn't say the LLM is skipped:\n%s", out)
	}
}

// TestCheckLiveNoCallBeforeTerms (S1-1; R7.5, ADR 0014's decision 17; the
// review's finding 6): with the profile choosing claude and no accepted,
// check --live passes, calls no provider, even content-free (the fake
// Messages API sees nothing), and says claude needs the owner.
func TestCheckLiveNoCallBeforeTerms(t *testing.T) {
	shortHome(t)
	t.Setenv("LLMBAR_TEST_NO_KEY", "claude-test-key-not-real")
	claude := newFakeMessages(t)
	app := writeApp(t, noAIApp(claude.srv.URL))
	profile := filepath.Join(t.TempDir(), "profile.toml")
	if err := os.WriteFile(profile, []byte("[llm]\nprovider = \"claude\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, errOut, code := llmBar(t, "check", "-c", app, "--profile", profile, "--live")
	if code != 0 {
		t.Fatalf("check --live before claude's terms: exit %d, stdout %q, stderr %q; want 0", code, out, errOut)
	}
	if got := claude.requests(); len(got) != 0 {
		t.Errorf("check --live before claude's terms called it %d times; want none", len(got))
	}
	if !strings.Contains(out, "claude needs the owner") {
		t.Errorf("check --live before claude's terms doesn't say claude needs the owner:\n%s", out)
	}
}
