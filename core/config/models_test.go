package config_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"

	"github.com/MaverickHQ/llm-bar/core/config"
)

// shippedModels is travel-bar's tested models (phase 3's D41), from this
// package's directory.
var shippedModels = filepath.Join("..", "..", "apps", "travel-bar", "models.toml")

// modelKeys are every [[model]]'s keys, as D41 gives them.
var modelKeys = []string{
	"provider", "id", "effort", "tested", "agreement", "beep", "injections_held",
	"triage_p95_s", "ask_p95_s", "usd_in_per_mtok", "usd_out_per_mtok",
}

// TestModelsFileParses checks travel-bar's models.toml (S1-12; phase 3's
// 1.5, D41, R7.2): read as TOML, every [[model]] has every one of D41's
// keys, and its [usage] holds ADR 0007's typical month: 11 sessions, 33,000
// input and 4,500 output tokens a session. LoadModels reads it so; and it
// refuses a [[model]] that lacks a key, or has one D41 doesn't name.
func TestModelsFileParses(t *testing.T) {
	b, err := os.ReadFile(shippedModels)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Usage map[string]any   `toml:"usage"`
		Model []map[string]any `toml:"model"`
	}
	if err := toml.Unmarshal(b, &raw); err != nil {
		t.Fatalf("models.toml isn't TOML: %v", err)
	}
	if len(raw.Model) == 0 {
		t.Fatal("models.toml has no [[model]]")
	}
	for i, m := range raw.Model {
		for _, k := range modelKeys {
			if _, ok := m[k]; !ok {
				t.Errorf("[[model]] %d (%v) has no %s", i+1, m["id"], k)
			}
		}
	}
	for k, want := range map[string]int64{"sessions_per_month": 11, "input_tokens_per_session": 33000, "output_tokens_per_session": 4500} {
		if got, _ := raw.Usage[k].(int64); got != want {
			t.Errorf("[usage] %s is %v; want %d (ADR 0007)", k, raw.Usage[k], want)
		}
	}

	ms, err := config.LoadModels(shippedModels)
	if err != nil {
		t.Fatalf("LoadModels: %v", err)
	}
	if ms.Usage.SessionsPerMonth != 11 || ms.Usage.InputTokensPerSession != 33000 || ms.Usage.OutputTokensPerSession != 4500 {
		t.Errorf("LoadModels' usage is %+v; want 11, 33000, 4500", ms.Usage)
	}
	if len(ms.Models) != len(raw.Model) {
		t.Errorf("LoadModels gives %d models; the file has %d", len(ms.Models), len(raw.Model))
	}
	date := regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}$`)
	for _, m := range ms.Models {
		if m.Provider == "" || m.ID == "" || !date.MatchString(m.Tested) || m.USDInPerMTok <= 0 || m.USDOutPerMTok <= 0 {
			t.Errorf("LoadModels' model %+v; want a provider, an id, a tested date and both prices", m)
		}
	}

	// A model that lacks a key, or names one D41 doesn't, is refused.
	whole := "[usage]\nsessions_per_month = 11\ninput_tokens_per_session = 33000\noutput_tokens_per_session = 4500\n\n[[model]]\n" +
		"provider = \"claude\"\nid = \"claude-opus-5-5\"\neffort = \"low\"\ntested = \"2026-11-11\"\nagreement = 1.0\nbeep = 1.0\n" +
		"injections_held = 3\ntriage_p95_s = 5.82\nask_p95_s = 6.79\nusd_in_per_mtok = 4.0\nusd_out_per_mtok = 20.0\n"
	for name, content := range map[string]string{
		"no ask_p95_s":  strings.Replace(whole, "ask_p95_s = 6.79\n", "", 1),
		"no [usage]":    whole[strings.Index(whole, "[[model]]"):],
		"a stray key":   whole + "speed = \"fast\"\n",
		"no [[model]]":  whole[:strings.Index(whole, "[[model]]")],
		"not TOML":      "[[model]\n",
		"a misspelling": strings.Replace(whole, "injections_held", "injection_held", 1),
	} {
		path := filepath.Join(t.TempDir(), "models.toml")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := config.LoadModels(path); err == nil {
			t.Errorf("LoadModels took a file with %s", name)
		}
	}
	path := filepath.Join(t.TempDir(), "models.toml")
	if err := os.WriteFile(path, []byte(whole), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := config.LoadModels(path); err != nil {
		t.Errorf("LoadModels refused a whole file: %v", err)
	}
}
