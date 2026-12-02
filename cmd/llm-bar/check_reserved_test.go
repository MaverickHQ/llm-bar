package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestAnAppNamedForLLMBarsFilesHasNoProfile is the code review's C15: an
// app named secrets or devices would make its profile, where setup writes
// it, ~/.config/llm-bar/secrets.toml or devices.toml, which llm-bar keeps
// for itself. defaultProfile refuses such a name, so neither check nor
// serve reads that file as a profile (nor setup writes it), and check says
// what's wrong at app.name.
func TestAnAppNamedForLLMBarsFilesHasNoProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".config", "llm-bar")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"secrets", "devices", "tiny-approval"} {
		kept := filepath.Join(dir, name+".toml")
		if err := os.WriteFile(kept, []byte("# llm-bar's own file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		app := writeApp(t, "[app]\nname = \""+name+"\"\n")
		if p, err := defaultProfile(app); err == nil {
			t.Errorf("an app named %q: its profile is %s; want none, as llm-bar keeps that file", name, p)
		}
		if p := profileToRun(app); p != "" {
			t.Errorf("an app named %q runs the profile %s; want the app's own", name, p)
		}
		out, _, code := llmBar(t, "check", "-c", app)
		if code != 1 || !strings.Contains(out, app+":2: app.name: ") {
			t.Errorf("check -c <an app named %q>: exit %d, stdout %q; want exit 1 and a problem at app.name", name, code, out)
		}
	}
}

// TestAnAppNamedForLLMBarsFilesInAnotherCase is the code review's C35: the
// Mac's disk is case-insensitive, so an app named "Secrets" would make its
// profile ~/.config/llm-bar/Secrets.toml, which is llm-bar's secrets.toml.
// A kept name is refused in any case.
func TestAnAppNamedForLLMBarsFilesInAnotherCase(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".config", "llm-bar")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"Secrets", "DEVICES", "Tiny-Approval"} {
		kept := filepath.Join(dir, strings.ToLower(name)+".toml")
		if err := os.WriteFile(kept, []byte("# llm-bar's own file\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		app := writeApp(t, "[app]\nname = \""+name+"\"\n")
		if p, err := defaultProfile(app); err == nil {
			t.Errorf("an app named %q: its profile is %s; want none, as llm-bar keeps %s", name, p, kept)
		}
		if p := profileToRun(app); p != "" {
			t.Errorf("an app named %q runs the profile %s; want the app's own", name, p)
		}
		out, _, code := llmBar(t, "check", "-c", app)
		if code != 1 || !strings.Contains(out, app+":2: app.name: ") {
			t.Errorf("check -c <an app named %q>: exit %d, stdout %q; want exit 1 and a problem at app.name", name, code, out)
		}
	}
}
