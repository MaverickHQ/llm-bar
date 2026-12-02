package fixtures

import (
	"os"
	"testing"

	"github.com/pelletier/go-toml/v2"
)

// exampleApp is the repository's example app (design §App config).
const exampleApp = "../../apps/travel-bar/llm-bar.toml"

// readExample parses the example app as plain TOML.
func readExample(t *testing.T) map[string]any {
	t.Helper()
	data, err := os.ReadFile(exampleApp)
	if err != nil {
		t.Fatal(err)
	}
	var app map[string]any
	if err := toml.Unmarshal(data, &app); err != nil {
		t.Fatalf("%s isn't TOML: %v", exampleApp, err)
	}
	return app
}

// TestExampleAppParsesAsTOML checks that the example app is TOML with the
// tables design §App config gives it (seam S1-0; R10.1, R13.3).
func TestExampleAppParsesAsTOML(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	app := readExample(t)
	for _, table := range []string{"app", "server", "profile", "sources", "ops", "policy", "budget", "prices", "surface"} {
		if _, ok := app[table].(map[string]any); !ok {
			t.Errorf("no [%s] table", table)
		}
	}
	if procs, ok := app["processors"].([]any); !ok || len(procs) != 6 {
		t.Errorf("[[processors]] is %v; want 6 entries", app["processors"])
	}
	if name := app["app"].(map[string]any)["name"]; name != "travel-bar" {
		t.Errorf("app.name is %v; want travel-bar", name)
	}
}
