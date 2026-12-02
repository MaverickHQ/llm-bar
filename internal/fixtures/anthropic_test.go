package fixtures

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
)

// anthropicDir holds the Messages API fixtures (testdata/anthropic/README.md).
const anthropicDir = "../../testdata/anthropic"

// A response is one fixture: what the fake Messages API serves.
type response struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
}

// TestAnthropicFixturesDecode checks that each Messages API fixture decodes
// into the SDK's response types, with the values its README row gives (seam
// S1-0; R5.1, R7.1, R8.3).
func TestAnthropicFixturesDecode(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	// The expectations, from testdata/anthropic/README.md.
	messages := map[string]struct {
		stop  anthropic.StopReason
		block string // the first content block's type, or "" for none
	}{
		"triage.json":       {anthropic.StopReasonEndTurn, "text"},
		"brief.json":        {anthropic.StopReasonEndTurn, "text"},
		"ask_tool_use.json": {anthropic.StopReasonToolUse, "tool_use"},
		"ask_answer.json":   {anthropic.StopReasonEndTurn, "text"},
		"refusal.json":      {anthropic.StopReasonRefusal, ""},
		// F10: the model thinks before its tool call.
		"ask_tool_use_thinking.json": {anthropic.StopReasonToolUse, "thinking"},
		// ADR 0007: MiniMax-M3's triage through the forced answer tool.
		"minimax-tool-triage.json": {anthropic.StopReasonToolUse, "thinking"},
	}
	errs := map[string]struct {
		status     int
		kind       string
		retryAfter string
	}{
		"error_429.json": {429, "rate_limit_error", "12"},
		"error_400.json": {400, "invalid_request_error", ""},
		"error_529.json": {529, "overloaded_error", ""},
		// Phase 3's 1.4: a key refused, and a model the key can't reach,
		// for the page's Test access (R7.4).
		"error_401.json": {401, "authentication_error", ""},
		"error_404.json": {404, "not_found_error", ""},
	}

	files, err := filepath.Glob(filepath.Join(anthropicDir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, filepath.Base(f))
	}
	for name := range messages {
		if !slices.Contains(names, name) {
			t.Errorf("no %s", name)
		}
	}
	for name := range errs {
		if !slices.Contains(names, name) {
			t.Errorf("no %s", name)
		}
	}

	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(anthropicDir, name))
		if err != nil {
			t.Fatal(err)
		}
		var r response
		if err := json.Unmarshal(data, &r); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if want, ok := messages[name]; ok {
			var m anthropic.Message
			if r.Status != 200 {
				t.Errorf("%s: status %d; want 200", name, r.Status)
			}
			if err := json.Unmarshal(r.Body, &m); err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			model := "claude-opus-5-5"
			if strings.HasPrefix(name, "minimax-") {
				model = "MiniMax-M3"
			}
			if m.ID == "" || m.Model != model || m.Usage.InputTokens <= 0 || m.Usage.OutputTokens <= 0 {
				t.Errorf("%s: id %q, model %q, usage %d in, %d out; want an id, %s and both token counts", name, m.ID, m.Model, m.Usage.InputTokens, m.Usage.OutputTokens, model)
			}
			if m.StopReason != want.stop {
				t.Errorf("%s: stop_reason %q; want %q", name, m.StopReason, want.stop)
			}
			got := ""
			if len(m.Content) > 0 {
				got = m.Content[0].Type
			}
			if got != want.block {
				t.Errorf("%s: first block %q; want %q", name, got, want.block)
			}
			checkMessage(t, name, m)
			continue
		}
		if want, ok := errs[name]; ok {
			var e anthropic.ErrorResponse
			if err := json.Unmarshal(r.Body, &e); err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			if r.Status != want.status || e.Error.Type != want.kind || e.Error.Message == "" || e.RequestID == "" {
				t.Errorf("%s: status %d, error %q %q, request %q; want %d, %q, a message and a request id", name, r.Status, e.Error.Type, e.Error.Message, e.RequestID, want.status, want.kind)
			}
			if r.Headers["retry-after"] != want.retryAfter {
				t.Errorf("%s: retry-after %q; want %q", name, r.Headers["retry-after"], want.retryAfter)
			}
			continue
		}
		t.Errorf("%s isn't in the test's list", name)
	}
}

// checkMessage checks each response's op output against the op's schema
// (design §Op schemas), and the tool call and the refusal's details.
func checkMessage(t *testing.T, name string, m anthropic.Message) {
	t.Helper()
	text := func() []byte {
		if len(m.Content) == 0 {
			return nil
		}
		return []byte(m.Content[0].AsText().Text)
	}
	switch name {
	case "triage.json":
		var out struct {
			AffectsMe *bool  `json:"affects_me"`
			Severity  string `json:"severity"`
			Line      string `json:"line"`
		}
		if err := json.Unmarshal(text(), &out); err != nil || out.AffectsMe == nil ||
			!slices.Contains([]string{"minor", "major", "severe"}, out.Severity) || out.Line == "" {
			t.Errorf("%s: triage output %s (%v); want affects_me, severity and line", name, text(), err)
		}
	case "brief.json", "ask_answer.json":
		var out struct {
			Understood *string  `json:"understood"`
			Lines      []string `json:"lines"`
		}
		max := 3
		if name == "ask_answer.json" {
			max = 2
		}
		if err := json.Unmarshal(text(), &out); err != nil || len(out.Lines) < 1 || len(out.Lines) > max ||
			(name == "ask_answer.json") != (out.Understood != nil) {
			t.Errorf("%s: output %s (%v); want 1 to %d lines, and understood only for ask", name, text(), err, max)
		}
	case "ask_tool_use.json":
		use := m.Content[0].AsToolUse()
		var in map[string]any
		if use.ID == "" || use.Name != "arrivals" || json.Unmarshal(use.Input, &in) != nil {
			t.Errorf("%s: tool_use %q %q %s; want an id, arrivals and an input object", name, use.ID, use.Name, use.Input)
		}
	case "ask_tool_use_thinking.json":
		var types []string
		for _, b := range m.Content {
			types = append(types, b.Type)
		}
		th, use := m.Content[0].AsThinking(), m.Content[len(m.Content)-1].AsToolUse()
		if !slices.Equal(types, []string{"thinking", "redacted_thinking", "tool_use"}) || th.Thinking == "" || th.Signature == "" ||
			m.Content[1].AsRedactedThinking().Data == "" || use.Name != "arrivals" {
			t.Errorf("%s: blocks %q; want thinking (with a signature), redacted_thinking (with data), then a tool_use of arrivals", name, types)
		}
	case "minimax-tool-triage.json":
		use := m.Content[len(m.Content)-1].AsToolUse()
		var out struct {
			AffectsMe *bool  `json:"affects_me"`
			Severity  string `json:"severity"`
			Line      string `json:"line"`
		}
		if use.Name != "answer" || json.Unmarshal(use.Input, &out) != nil || out.AffectsMe == nil || out.Line == "" ||
			!slices.Contains([]string{"minor", "major", "severe"}, out.Severity) {
			t.Errorf("%s: the last block is %q with %s; want the answer tool with triage's output", name, use.Name, use.Input)
		}
	case "refusal.json":
		if m.StopDetails.Type != "refusal" || m.StopDetails.Category == "" {
			t.Errorf("%s: stop_details %+v; want a refusal with its category", name, m.StopDetails)
		}
	}
}
