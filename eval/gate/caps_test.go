package gate_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// TestAskGateUsesTheBoardsCaps (S1-7, offline; task 17.2h, ADR 0018 §After
// the fourth run; the real width since 17.4b, ADR 0020; the small dots since
// 9b.3, ADR 0021's decision 2): the ask gate gives ask the board's caps
// (eval.BoardCaps, the small dots' hello), as triage's eval does since
// 17.2c, so N3 measures the answer the bar shows. Each of ask's requests
// asks for at most 34 characters a line: ⌊632 × 63 / 1,044⌋ = 38, less
// 17.2g's margin of 4. An answer whose line is 1,000 px by the small dots'
// advances (worked by hand, word by word: "Next" 68, " bus" 60, " at" 44,
// " your" 76, " stop:" 84, " due" 60, " any" 64, " time" 84, " now," 84,
// " then" 80, " every" 92, " few" 68, " minutes" 136), over its 632 px less
// 16, falls back on fit, for every question.
//
// The gate runs as a process against a fake Messages API, as in
// TestGateKeyFromSecrets, which answers each of ask's calls with that line.
func TestAskGateUsesTheBoardsCaps(t *testing.T) {
	const line = "Next bus at your stop: due any time now, then every few minutes" // 1,000 px
	api := newFakeAPI(t, `{"understood":"Next bus at your stop:","lines":["`+line+`"]}`)
	secrets := filepath.Join(t.TempDir(), "secrets.toml")
	if err := os.WriteFile(secrets, []byte("[llm]\nanthropic_api_key = \"sk-ant-test-caps\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runGates(t, api, "^TestAskLatency$", "HOME="+t.TempDir(), "LLMBAR_SECRETS="+secrets)
	shown := string(out)
	t.Logf("the ask gate against the fake API (%v); the end of its output:\n%s", err, shown[max(0, len(shown)-2500):])

	if !strings.Contains(shown, "=== RUN   TestAskLatency") {
		t.Fatal("TestAskLatency didn't run")
	}
	asks := 0
	budget := regexp.MustCompile(`each at most \d+ characters`)
	for i, c := range api.seen() {
		if !c.tools {
			continue
		}
		asks++
		if !strings.Contains(c.system, "each at most 34 characters") {
			t.Errorf("ask's call %d: its system prompt says %q; want \"each at most 34 characters\", the small dots' 38 less the margin", i+1, budget.FindString(c.system))
		}
	}
	if asks != 10 {
		t.Errorf("the fake API got %d calls from ask; want 10, one for each question", asks)
	}
	const fit = "fallback: fit: line 1 is 1000 px; the surface's line holds 616"
	if n := strings.Count(shown, fit); n != 10 {
		t.Errorf("%d of the 10 questions fell back with %q; want all 10, on the board's caps", n, fit)
	}
}
