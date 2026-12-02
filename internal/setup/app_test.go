package setup_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/proc"
	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/internal/setup"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/agents"
	"github.com/MaverickHQ/llm-bar/packs/tfl"
	"github.com/MaverickHQ/llm-bar/packs/weather"
)

// registry holds the packs llm-bar's binary has (cmd/llm-bar/packs.go).
func registry() *kit.Registry {
	r := &kit.Registry{}
	for _, register := range []func(*kit.Registry){proc.Register, tfl.Register, weather.Register, agents.Register} {
		register(r)
	}
	return r
}

// The recorded searches (testdata/README.md): for baker, 12 matches, six
// stops then six stop areas; for the example stop's 5-digit code, 71995,
// the example stop alone.
const (
	bakerSearch = "tfl/stop_search_baker.json"
	codeSearch  = "tfl/stop_search_code.json"
)

// matchIDs are the recorded search's matches' ids, in its order. The
// repository names no stop but the example's outside testdata/
// (internal/repocheck), so they're read from the recording.
func matchIDs(t *testing.T, search string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", search))
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Matches []struct {
			ID string `json:"id"`
		} `json:"matches"`
	}
	if err := json.Unmarshal(data, &res); err != nil {
		t.Fatal(err)
	}
	ids := make([]string, len(res.Matches))
	for i, m := range res.Matches {
		ids[i] = m.ID
	}
	return ids
}

// startFixtures serves testdata/ as TfL, with the recorded searches for
// baker and 71995. Each search's details, /StopPoint/{its matches' ids},
// are the recorded stop_details.json, which holds the example stop (RC)
// and Baker Street Station's stop B; stop_details keeps the ids asked for.
func startFixtures(t *testing.T) *fixturesrv.Server {
	t.Helper()
	fx, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fx.Close)
	fx.Script("/StopPoint/Search/baker", fixturesrv.Reply{File: bakerSearch})
	fx.Script("/StopPoint/Search/71995", fixturesrv.Reply{File: codeSearch})
	fx.Script("/StopPoint/"+strings.Join(matchIDs(t, bakerSearch), ","), fixturesrv.Reply{File: "tfl/stop_details.json"})
	fx.Script("/StopPoint/"+strings.Join(matchIDs(t, codeSearch), ","), fixturesrv.Reply{File: "tfl/stop_details.json"})
	return fx
}

// writeApp writes the example app, apps/travel-bar/llm-bar.toml, with each
// tfl and weather source fetching from fx (R2.9, R13.1), and gives its path.
func writeApp(t *testing.T, fx *fixturesrv.Server) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "apps", "travel-bar", "llm-bar.toml"))
	if err != nil {
		t.Fatal(err)
	}
	app := regexp.MustCompile(`(?m)^(pack\s*=\s*"(?:tfl|weather)\.[a-z_]+")$`).
		ReplaceAllString(string(b), "$1\nbase_url = \""+fx.URL+"\"")
	path := filepath.Join(t.TempDir(), "llm-bar.toml")
	if err := os.WriteFile(path, []byte(app), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// writeSecrets writes a secrets file holding content, mode 0600, and gives
// its path.
func writeSecrets(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "secrets.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// exampleConfig is the setup for the example app fetching from fx, with
// the profile at profile and the secrets file at secrets.
func exampleConfig(t *testing.T, fx *fixturesrv.Server, profile, secrets string) setup.Config {
	return setup.Config{App: writeApp(t, fx), Profile: profile, Secrets: secrets, Registry: registry()}
}
