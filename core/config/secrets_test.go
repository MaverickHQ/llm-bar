package config_test

import (
	"os"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/config"
)

// writeSecrets writes a secrets file holding the demo pack's app_key, at
// mode, and returns its path.
func writeSecrets(t *testing.T, mode os.FileMode) string {
	t.Helper()
	path := writeFile(t, "secrets.toml", "[demo]\napp_key = \"k-123\"\n")
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestSecretsGiveAppKey checks that a secrets file at mode 0600 gives each
// pack its table: the demo pack's app_key (seam S1-12; R2.10, D14).
func TestSecretsGiveAppKey(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app, problems := config.Load(exampleApp, "", writeSecrets(t, 0o600))
	for _, p := range problems {
		t.Errorf("problem: %s", p)
	}
	if key := app.Secrets["demo"]["app_key"]; key != "k-123" {
		t.Errorf("demo's app_key is %q; want k-123", key)
	}
}

// TestSecretsRefuseWideMode checks that a secrets file group or others can
// read is refused (seam S1-12; R2.10, D14): it's one problem, naming the
// file and not quoting the key, and no secret is given.
func TestSecretsRefuseWideMode(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	secrets := writeSecrets(t, 0o644)
	app, problems := config.Load(exampleApp, "", secrets)
	if len(problems) != 1 || problems[0].File != secrets || !strings.Contains(problems[0].What, "0644") {
		t.Fatalf("problems: %q; want one naming %s and its mode 0644", problems, secrets)
	}
	if strings.Contains(problems[0].String(), "k-123") {
		t.Errorf("the problem quotes the key: %s", problems[0])
	}
	if key := app.Secrets["demo"]["app_key"]; key != "" {
		t.Errorf("demo's app_key is %q from a refused file; want none", key)
	}
}
