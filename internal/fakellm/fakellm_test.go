package fakellm_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/kit/llm"
)

// request reads a hand-written request, in the compact JSON form of
// llm.Request, and its sha256 as the script names it.
func request(t *testing.T, file string) (llm.Request, string) {
	t.Helper()
	data, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.TrimSuffix(data, []byte("\n"))
	var req llm.Request
	if err := json.Unmarshal(data, &req); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return req, hex.EncodeToString(sum[:])
}

// tb records what Strict reports, standing in for the test it would fail.
type tb struct {
	errors   []string
	cleanups []func()
}

func (t *tb) Helper()                        {}
func (t *tb) Cleanup(f func())               { t.cleanups = append(t.cleanups, f) }
func (t *tb) Errorf(format string, a ...any) { t.errors = append(t.errors, fmt.Sprintf(format, a...)) }

// TestFakeLLMFailsOnUnscriptedInput checks that a call no line answers
// fails loudly, since an op would quietly fall back to its template on an
// error: Do returns ErrUnscripted naming the op and the input's sha256 (what
// a script line needs), Unscripted lists it, and Strict fails the test at
// its end.
func TestFakeLLMFailsOnUnscriptedInput(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	triage, triageSHA := request(t, "triage_request.json")
	f, err := fakellm.Parse(strings.NewReader(`{"op":"triage","input_sha256":"` + strings.Repeat("0", 64) + `","refusal":true}
{"op":"brief","input_sha256":"*","refusal":true}
`))
	if err != nil {
		t.Fatal(err)
	}
	strict := &tb{}
	f.Strict(strict)

	_, err = f.Do(context.Background(), triage)
	if !errors.Is(err, fakellm.ErrUnscripted) || !strings.Contains(err.Error(), "triage") || !strings.Contains(err.Error(), triageSHA) {
		t.Errorf("an unscripted triage: %v; want ErrUnscripted naming triage and %s", err, triageSHA)
	}
	if _, err := f.Do(context.Background(), llm.Request{Op: "ask"}); !errors.Is(err, fakellm.ErrUnscripted) {
		t.Errorf("an op with no lines: %v; want ErrUnscripted", err)
	}
	if _, err := f.Do(context.Background(), llm.Request{Op: "brief"}); err != nil {
		t.Errorf("a scripted brief: %v", err)
	}

	u := f.Unscripted()
	if len(u) != 2 || u[0].Op != "triage" || u[0].InputSHA256 != triageSHA || u[1].Op != "ask" {
		t.Errorf("Unscripted() is %+v; want the triage and the ask", u)
	}
	if len(f.Calls()) != 3 {
		t.Errorf("%d calls recorded; want all 3", len(f.Calls()))
	}
	if len(strict.errors) != 0 || len(strict.cleanups) != 1 {
		t.Fatalf("Strict reported %v before the test's end, with %d cleanups; want nothing yet, and 1", strict.errors, len(strict.cleanups))
	}
	strict.cleanups[0]()
	if len(strict.errors) != 2 || !strings.Contains(strict.errors[0], triageSHA) || !strings.Contains(strict.errors[1], "op ask") {
		t.Errorf("Strict reported %q at the end; want two errors, the first naming %s, the second the ask", strict.errors, triageSHA)
	}
}

// TestFakeLLMReplaysScript checks that the fake answers each call from the
// script line for its op and input (design D8): an output with its usage,
// tool calls with ids, a refusal, and an error of the client's classes; a
// "*" line matches any input of its op; and it records every call in order.
func TestFakeLLMReplaysScript(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	triage, triageSHA := request(t, "triage_request.json")
	ask1, ask1SHA := request(t, "ask_request_1.json")
	ask2, ask2SHA := request(t, "ask_request_2.json")
	script := fmt.Sprintf(`{"op":"triage","input_sha256":%q,"output":{"affects_me":true,"severity":"major","line":"453 diverted"},"usage":{"input_tokens":2000,"output_tokens":100}}
{"op":"ask","input_sha256":%q,"tool_use":[{"name":"arrivals","input":{"stop":"490000173RC"}}]}
{"op":"ask","input_sha256":%q,"output":{"understood":"To King's Cross St Pancras:","lines":["453 in 4 min"]}}

{"op":"brief","input_sha256":"*","refusal":true}
{"op":"triage","input_sha256":"*","error":"overloaded"}
`, triageSHA, ask1SHA, ask2SHA)
	f, err := fakellm.Parse(strings.NewReader(script))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	resp, err := f.Do(ctx, triage)
	if err != nil || resp.StopReason != llm.StopEndTurn ||
		string(resp.Output) != `{"affects_me":true,"severity":"major","line":"453 diverted"}` ||
		resp.Usage.InputTokens != 2000 || resp.Usage.OutputTokens != 100 {
		t.Errorf("triage: %+v, %v; want end_turn, its output and 2000 in, 100 out", resp, err)
	}

	resp, err = f.Do(ctx, ask1)
	if err != nil || resp.StopReason != llm.StopToolUse || len(resp.ToolUses) != 1 ||
		resp.ToolUses[0].ID != "toolu_fake_1" || resp.ToolUses[0].Name != "arrivals" ||
		string(resp.ToolUses[0].Input) != `{"stop":"490000173RC"}` {
		t.Errorf("ask, turn 1: %+v, %v; want tool_use: toolu_fake_1, arrivals, the stop", resp, err)
	}

	resp, err = f.Do(ctx, ask2)
	if err != nil || resp.StopReason != llm.StopEndTurn ||
		string(resp.Output) != `{"understood":"To King's Cross St Pancras:","lines":["453 in 4 min"]}` {
		t.Errorf("ask, turn 2: %+v, %v; want end_turn and its output", resp, err)
	}

	brief := llm.Request{Op: "brief", Model: "claude-opus-5-5"}
	resp, err = f.Do(ctx, brief)
	if err != nil || resp.StopReason != llm.StopRefusal || resp.Output != nil {
		t.Errorf("brief: %+v, %v; want a refusal", resp, err)
	}

	other := triage
	other.Messages = []llm.Message{{Role: llm.User, Text: "Another notice."}}
	if _, err := f.Do(ctx, other); !errors.Is(err, llm.ErrOverloaded) {
		t.Errorf("triage of another notice: %v; want llm.ErrOverloaded", err)
	}

	calls := f.Calls()
	wantOps := []string{"triage", "ask", "ask", "brief", "triage"}
	if len(calls) != len(wantOps) {
		t.Fatalf("%d calls recorded; want %d", len(calls), len(wantOps))
	}
	for i, op := range wantOps {
		if calls[i].Op != op {
			t.Errorf("call %d is %s; want %s", i, calls[i].Op, op)
		}
	}
	for i, sha := range map[int]string{0: triageSHA, 1: ask1SHA, 2: ask2SHA} {
		if calls[i].InputSHA256 != sha {
			t.Errorf("call %d's input_sha256 is %s; want %s", i, calls[i].InputSHA256, sha)
		}
	}
	if calls[3].Request.Op != "brief" || calls[4].Request.Messages[0].Text != "Another notice." {
		t.Errorf("the calls' requests aren't recorded: %+v", calls[3:])
	}
}

// TestSchemaRefusal checks the HTTP fakes' model of the Messages API's
// JSON Schema limitations (task 17.2b): each keyword the API refuses is
// refused at any depth, in output_config.format.schema or a strict tool's
// schema; a minItems of 0 or 1 and additionalProperties false are taken;
// and a property named like a keyword isn't one.
func TestSchemaRefusal(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	format := func(schema string) string {
		return `{"model":"m","output_config":{"format":{"type":"json_schema","schema":` + schema + `}}}`
	}
	for _, c := range []struct {
		name, body string
		refused    bool
	}{
		{"triage's schema", format(`{"type":"object","properties":{"affects_me":{"type":"boolean"},"severity":{"type":"string","enum":["minor","major","severe"]},"line":{"type":"string"}},"required":["affects_me","severity","line"],"additionalProperties":false}`), false},
		{"minItems 1, no maxItems", format(`{"type":"object","properties":{"lines":{"type":"array","items":{"type":"string"},"minItems":1}},"additionalProperties":false}`), false},
		{"a property named minimum", format(`{"type":"object","properties":{"minimum":{"type":"string"}},"additionalProperties":false}`), false},
		{"maxItems in a property", format(`{"type":"object","properties":{"lines":{"type":"array","items":{"type":"string"},"minItems":1,"maxItems":2}}}`), true},
		{"minItems 2", format(`{"type":"array","items":{"type":"string"},"minItems":2}`), true},
		{"maxLength in items", format(`{"type":"array","items":{"type":"string","maxLength":38}}`), true},
		{"minLength", format(`{"type":"string","minLength":1}`), true},
		{"minimum in anyOf", format(`{"anyOf":[{"type":"integer","minimum":0},{"type":"string"}]}`), true},
		{"maximum", format(`{"type":"number","maximum":9}`), true},
		{"multipleOf", format(`{"type":"integer","multipleOf":5}`), true},
		{"additionalProperties true", format(`{"type":"object","properties":{},"additionalProperties":true}`), true},
		{"maxItems in a strict tool", `{"model":"m","tools":[{"name":"answer","strict":true,"input_schema":{"type":"object","properties":{"lines":{"type":"array","maxItems":2}}}}]}`, true},
		{"maxItems in a tool that isn't strict", `{"model":"m","tools":[{"name":"t","input_schema":{"type":"object","properties":{"lines":{"type":"array","maxItems":2}}}}]}`, false},
	} {
		msg := fakellm.SchemaRefusal([]byte(c.body))
		if (msg != "") != c.refused {
			t.Errorf("%s: SchemaRefusal gave %q; want refused %v", c.name, msg, c.refused)
		}
	}
	const want = "output_config.format.schema: For 'array' type, property 'maxItems' is not supported"
	if msg := fakellm.SchemaRefusal([]byte(format(`{"type":"object","properties":{"lines":{"type":"array","maxItems":2}}}`))); msg != want {
		t.Errorf("the message is %q; want the API's own, from 17.3's live run: %q", msg, want)
	}
}

// TestSchemaRefusesABoundedPattern checks the HTTP fakes' model of the
// API's patterns (ADR 0018's decision 3 revised, task 17.2g). In 17.3's
// third run the API wouldn't compile ^[ -~]{1,38}$ in an array's items: no
// answer in 60 s, or 400 "Schema is too complex.". So the fakes refuse a
// pattern with any bounded repetition, {n}, {n,} or {n,m}, wherever it is,
// with the API's own message, and take ^[ -~]+$ and a literal brace.
func TestSchemaRefusesABoundedPattern(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	format := func(pattern string) string {
		line, _ := json.Marshal(map[string]any{"type": "string", "pattern": pattern})
		return `{"model":"m","output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"lines":{"type":"array","items":` +
			string(line) + `,"minItems":1}},"additionalProperties":false}}}}`
	}
	for _, c := range []struct {
		name, body string
		refused    bool
	}{
		{"{1,38} in items", format(`^[ -~]{1,38}$`), true},
		{"{1,128} in items", format(`^[ -~]{1,128}$`), true},
		{"{3}", format(`^[0-9]{3}$`), true},
		{"{2,}", format(`^[ -~]{2,}$`), true},
		{"{1,38} on a property", `{"model":"m","output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"line":{"type":"string","pattern":"^[ -~]{1,38}$"}},"additionalProperties":false}}}}`, true},
		{"{1,38} in a strict tool", `{"model":"m","tools":[{"name":"answer","strict":true,"input_schema":{"type":"object","properties":{"line":{"type":"string","pattern":"^[ -~]{1,38}$"}},"additionalProperties":false}}]}`, true},
		{"printable ASCII, unbounded", format(`^[ -~]+$`), false},
		{"a literal brace", format(`^\{[a-z]+\}$`), false},
		{"a star and a question mark", format(`^a*b?$`), false},
	} {
		msg := fakellm.SchemaRefusal([]byte(c.body))
		if (msg != "") != c.refused {
			t.Errorf("%s: SchemaRefusal gave %q; want refused %v", c.name, msg, c.refused)
		}
		if c.refused && msg != "" && msg != "Schema is too complex." {
			t.Errorf("%s: the message is %q; want the API's own, from 17.3's third run: %q", c.name, msg, "Schema is too complex.")
		}
	}
}

// TestPatternBroken checks the HTTP fakes' model of a schema's pattern
// (ADR 0018's decision 3, task 17.2e): the real API decodes to a string
// schema's pattern, so it never answers with a string that breaks one. An
// answer of a fake that does, in output_config.format's text or in a strict
// tool's input, is one the real API can't give. The patterns and lines are
// written by hand: "453 diverted via Wigmore Street" is 31 characters.
func TestPatternBroken(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	const line38 = `{"type":"string","pattern":"^[ -~]{1,38}$"}`
	format := `{"model":"m","output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"line":` + line38 +
		`,"lines":{"type":"array","items":` + line38 + `}},"additionalProperties":false}}}}`
	text := func(output string) string {
		b, _ := json.Marshal(map[string]any{"content": []any{map[string]any{"type": "text", "text": output}}})
		return string(b)
	}
	tool := `{"model":"m","tools":[{"name":"answer","strict":true,"input_schema":{"type":"object","properties":{"line":` + line38 + `}}}]}`
	use := func(line string) string {
		b, _ := json.Marshal(map[string]any{"content": []any{map[string]any{"type": "tool_use", "id": "toolu_1", "name": "answer", "input": map[string]any{"line": line}}}})
		return string(b)
	}
	for _, c := range []struct {
		name, request, reply string
		broken               bool
	}{
		{"a line that keeps it", format, text(`{"line":"453 diverted via Wigmore Street"}`), false},
		{"a line of 39", format, text(`{"line":"453 diverted via Wigmore Street, today!"}`), true},
		{"a curly apostrophe", format, text(`{"line":"Bluebell Close’s stop"}`), true},
		{"an item of lines", format, text(`{"lines":["453 in 4 min","453 diverted via Wigmore Street, today!"]}`), true},
		{"items that keep it", format, text(`{"lines":["453 in 4 min","88 in 7 min"]}`), false},
		{"an empty line", format, text(`{"line":""}`), true},
		{"a tool's input", tool, use("453 diverted via Wigmore Street, today!"), true},
		{"a tool's input that keeps it", tool, use("453 diverted via Wigmore Street"), false},
		{"no pattern", `{"model":"m","output_config":{"format":{"type":"json_schema","schema":{"type":"object","properties":{"line":{"type":"string"}}}}}}`, text(`{"line":"453 diverted via Wigmore Street, today!"}`), false},
	} {
		msg := fakellm.PatternBroken([]byte(c.request), []byte(c.reply))
		if (msg != "") != c.broken {
			t.Errorf("%s: PatternBroken gave %q; want broken %v", c.name, msg, c.broken)
		}
	}
}
