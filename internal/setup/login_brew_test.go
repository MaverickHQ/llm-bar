package setup_test

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/doctor"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// brewAnswer sends method to /api/login with body, and gives a 200's
// LoginAnswer and what it says of Homebrew besides: whether Homebrew
// installed this llm-bar.
func brewAnswer(t *testing.T, p *page, method, body string) (setup.LoginAnswer, bool) {
	t.Helper()
	resp := p.send(method, "/api/login", body, nil)
	var ans setup.LoginAnswer
	var brew struct {
		Homebrew bool `json:"homebrew"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(text(resp)), &ans) != nil || json.Unmarshal([]byte(text(resp)), &brew) != nil {
		t.Fatalf("%s /api/login %s: %s %q; want 200 and an answer", method, body, resp.Status, text(resp))
	}
	return ans, brew.Homebrew
}

// TestRunAtLoginPointsHomebrewToServices (S2-2, a temp HOME; R8.6, D74):
// with this llm-bar's resolved path under Homebrew's Cellar,
// /opt/homebrew/Cellar/llm-bar/1.0.0/bin/ (the path's seam, faked here),
// turning Run at login on, with consent or without, answers with brew
// services start llm-bar, says Homebrew installed it, and writes no agent:
// the agent would name the versioned folder, which brew upgrade removes.
// Turning it off answers brew services stop llm-bar. Under any other path,
// /tmp/llm-bar-test/build/llm-bar, it writes the agent running that path,
// as before, and says nothing of Homebrew.
func TestRunAtLoginPointsHomebrewToServices(t *testing.T) {
	p, agent, _ := loginPage(t)
	gone := func(when string) {
		t.Helper()
		if _, err := os.Stat(agent); !os.IsNotExist(err) {
			t.Errorf("%s, the agent is there (%v); want none", when, err)
		}
	}

	restore := setup.SetExecutable("/opt/homebrew/Cellar/llm-bar/1.0.0/bin/llm-bar")
	t.Cleanup(restore)
	if _, brew := brewAnswer(t, p, http.MethodGet, ""); !brew {
		t.Error("GET /api/login from Homebrew's llm-bar doesn't say Homebrew installed it")
	}
	for _, body := range []string{`{"on":true,"consent":false}`, `{"on":true,"consent":true}`} {
		ans, brew := brewAnswer(t, p, http.MethodPost, body)
		if !brew || ans.Written || ans.Plist != "" || !slices.Equal(ans.Commands, []string{"brew services start llm-bar"}) {
			t.Errorf("POST /api/login %s from Homebrew's llm-bar: %+v, homebrew %v; want Homebrew named, no agent, and the command brew services start llm-bar", body, ans, brew)
		}
		gone("after " + body + " from Homebrew's llm-bar")
	}
	if ans, brew := brewAnswer(t, p, http.MethodPost, `{"on":false}`); !brew || !slices.Equal(ans.Commands, []string{"brew services stop llm-bar"}) {
		t.Errorf("POST /api/login {off} from Homebrew's llm-bar: %+v, homebrew %v; want the command brew services stop llm-bar", ans, brew)
	}

	const built = "/tmp/llm-bar-test/build/llm-bar"
	restore()
	t.Cleanup(setup.SetExecutable(built))
	ans, brew := brewAnswer(t, p, http.MethodPost, `{"on":true,"consent":true}`)
	if brew || !ans.Written || !ans.On || len(ans.Commands) == 0 {
		t.Errorf("POST /api/login {on, consent} from %s: %+v, homebrew %v; want the agent written, and its command", built, ans, brew)
	}
	if program, err := doctor.LaunchdProgram(agent); err != nil || program != built {
		t.Errorf("the agent runs %q (%v); want %s", program, err, built)
	}
}
