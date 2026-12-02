package client_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/llm"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
	"github.com/MaverickHQ/llm-bar/llm/client"
	"github.com/MaverickHQ/llm-bar/llm/ledger"
	"github.com/MaverickHQ/llm-bar/llm/ops"
	"github.com/MaverickHQ/llm-bar/llm/ops/ask"
	"github.com/MaverickHQ/llm-bar/llm/ops/brief"
	"github.com/MaverickHQ/llm-bar/llm/ops/triage"
)

// at is a fixed time, 2026-10-31 23:14:01 UTC.
var at = time.Date(2026, 10, 31, 23, 14, 1, 0, time.UTC)

// fakeAPI is the fake Messages API (design D8, S1-6): an httptest server on
// 127.0.0.1 that answers each request with the next of its replies, files
// of testdata/anthropic/ (task 1.5), the last repeating, and records the
// requests' bodies. As the real API does, it answers 400 to a request whose
// schemas hold what the API doesn't take (fakellm.RefuseSchema, task 17.2b),
// a pattern with a bounded repetition among them (task 17.2g).
// And since the real API never answers with a string that breaks its
// schema's pattern, the fake fails a call whose reply would
// (fakellm.RefusePattern, task 17.2e).
type fakeAPI struct {
	srv *httptest.Server

	mu     sync.Mutex
	bodies [][]byte
}

// reply is one fixture: an HTTP response as testdata/anthropic/README.md
// gives it.
type reply struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    json.RawMessage   `json:"body"`
}

func newFakeAPI(t *testing.T, names ...string) *fakeAPI {
	t.Helper()
	var replies []reply
	for _, name := range names {
		replies = append(replies, fixture(t, name))
	}
	return serveReplies(t, replies...)
}

// fixture is testdata/anthropic/<name>.json.
func fixture(t *testing.T, name string) reply {
	t.Helper()
	data, err := os.ReadFile("../../testdata/anthropic/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var r reply
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return r
}

// serveReplies is a fakeAPI answering with replies, in order, the last
// repeating.
func serveReplies(t *testing.T, replies ...reply) *fakeAPI {
	t.Helper()
	api := &fakeAPI{}
	api.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		api.mu.Lock()
		n := len(api.bodies)
		api.bodies = append(api.bodies, body)
		api.mu.Unlock()
		if fakellm.RefuseSchema(w, body) {
			return
		}
		r := replies[min(n, len(replies)-1)]
		if r.Status == http.StatusOK && fakellm.RefusePattern(w, body, r.Body) {
			return
		}
		for k, v := range r.Headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(r.Status)
		w.Write(r.Body)
	}))
	t.Cleanup(api.srv.Close)
	return api
}

// Requests are the requests' bodies so far, decoded, oldest first.
func (api *fakeAPI) Requests(t *testing.T) []map[string]any {
	t.Helper()
	api.mu.Lock()
	defer api.mu.Unlock()
	var out []map[string]any
	for _, b := range api.bodies {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("a request body isn't JSON: %v: %s", err, b)
		}
		out = append(out, m)
	}
	return out
}

func newClient(api *fakeAPI) *client.Client {
	return client.New(client.Config{BaseURL: api.srv.URL, APIKey: "test-key-not-real"})
}

// obj and arr read a decoded JSON value, or give nothing.
func obj(v any) map[string]any { m, _ := v.(map[string]any); return m }
func arr(v any) []any          { a, _ := v.([]any); return a }

// TestTriageRequestShape checks the adapter's request for triage (D5, R5.1,
// S1-6), against the fake Messages API: the model; output_config.effort
// low; output_config.format, a JSON schema that is triage's (design §Op
// schemas, written out here by hand); no temperature, top_p or top_k; and
// the system prefix in D5's order, the op's prompt, the pack's
// instructions, the profile, with the cache breakpoint on its last block
// and the volatile notice only in the messages. The fixture's answer comes
// back as triage's output.
func TestTriageRequestShape(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	api := newFakeAPI(t, "triage")
	const instructions = "A notice names its route; only the owner's lines matter."
	op := triage.New(triage.Config{
		Client:       newClient(api),
		Model:        "claude-opus-5-5",
		Effort:       "low",
		Instructions: instructions,
		Profile: ops.Profile{
			Timezone:  "Europe/London",
			Lines:     []string{"453", "88"},
			Stop:      "Oxford Circus Stn / Regent St",
			Direction: "towards Marylebone",
		},
	})

	out, fb := op.Run(context.Background(), triage.Input{Key: "k", Facts: map[string]any{"line": "453"}, Text: "A notice about Wigmore Street.", Now: at})

	if fb != nil {
		t.Fatalf("triage fell back: %v", fb)
	}
	if want := (triage.Output{AffectsMe: true, Severity: "major", Line: "453 towards Marylebone diverted via Wigmore Street"}); out != want {
		t.Errorf("triage gave %+v; want the fixture's %+v", out, want)
	}
	reqs := api.Requests(t)
	if len(reqs) != 1 {
		t.Fatalf("%d requests; want 1", len(reqs))
	}
	req := reqs[0]

	if req["model"] != "claude-opus-5-5" {
		t.Errorf("model is %v; want claude-opus-5-5", req["model"])
	}
	oc := obj(req["output_config"])
	if oc["effort"] != "low" {
		t.Errorf("output_config.effort is %v; want low", oc["effort"])
	}
	format := obj(oc["format"])
	if format["type"] != "json_schema" {
		t.Errorf("output_config.format.type is %v; want json_schema", format["type"])
	}
	schema := obj(format["schema"])
	props := obj(schema["properties"])
	if obj(props["affects_me"])["type"] != "boolean" || obj(props["line"])["type"] != "string" ||
		obj(props["severity"])["type"] != "string" ||
		!slices.Equal(arr(obj(props["severity"])["enum"]), []any{"minor", "major", "severe"}) {
		t.Errorf("output_config.format.schema's properties are %v; want affects_me boolean, severity minor|major|severe, line string", props)
	}
	req3 := arr(schema["required"])
	for _, f := range []any{"affects_me", "severity", "line"} {
		if !slices.Contains(req3, f) {
			t.Errorf("the schema doesn't require %v: %v", f, req3)
		}
	}
	for _, k := range []string{"temperature", "top_p", "top_k"} {
		if _, ok := req[k]; ok {
			t.Errorf("the request sets %s = %v; want no sampling parameters", k, req[k])
		}
	}

	system := arr(req["system"])
	if len(system) != 3 {
		t.Fatalf("system has %d blocks; want 3, the op's prompt, the pack's instructions and the profile: %v", len(system), system)
	}
	texts := make([]string, 3)
	for i, b := range system {
		texts[i], _ = obj(b)["text"].(string)
	}
	if texts[0] == "" || strings.Contains(texts[0], instructions) || strings.Contains(texts[0], "Oxford Circus") {
		t.Errorf("system[0] isn't the op's own prompt: %q", texts[0])
	}
	if texts[1] != instructions {
		t.Errorf("system[1] is %q; want the pack's instructions", texts[1])
	}
	for _, s := range []string{"453", "88", "Oxford Circus Stn / Regent St", "towards Marylebone", "Europe/London"} {
		if !strings.Contains(texts[2], s) {
			t.Errorf("system[2], the profile, doesn't hold %q: %q", s, texts[2])
		}
	}
	if cc := obj(obj(system[2])["cache_control"]); cc["type"] != "ephemeral" {
		t.Errorf("the last system block's cache_control is %v; want the prefix cached (ephemeral)", cc)
	}
	for _, s := range texts {
		if strings.Contains(s, "Wigmore Street") {
			t.Errorf("the system prefix holds the volatile notice: %q", s)
		}
	}
	msgs := arr(req["messages"])
	if last := obj(msgs[len(msgs)-1]); last["role"] != "user" || !strings.Contains(string(mustJSON(t, last["content"])), "A notice about Wigmore Street.") {
		t.Errorf("the last message isn't the user's, with the notice: %v", last)
	}
}

// tool is a read-only test tool for ask, as core's tests use test
// processors. Its result grounds the ask fixture's answer: 453, 4 and 12.
type tool struct{}

func (tool) Name() string { return "arrivals" }
func (tool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"stop":{"type":"string"}},"required":["stop"],"additionalProperties":false}`)
}
func (tool) Call(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	return json.RawMessage(`{"line":"453","due_in_min":4,"walk_min":12}`), nil
}

// TestAskRequestHasStrictToolsAuto checks the adapter's requests for ask
// (D5, R7.1, S1-6), against the fake Messages API answering with the tool
// use fixture and then the answer fixture: each request offers the tool
// strict, with its schema, and tool_choice auto, at effort medium, with the
// pack's instructions second in the system prefix; the second carries the
// model's tool use and then the tool's result, under the fixture's id.
func TestAskRequestHasStrictToolsAuto(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	api := newFakeAPI(t, "ask_tool_use", "ask_answer")
	const instructions = "Answer from the tools only."
	op := ask.New(ask.Config{
		Client: newClient(api), Model: "claude-opus-5-5", Effort: "medium", Instructions: instructions,
		Profile: ops.Profile{Timezone: "Europe/London", Lines: []string{"453"}},
		Tools:   []kit.Tool{tool{}},
	})

	out, fb := op.Run(context.Background(), ask.Input{Question: "How do I get to King's Cross?", Now: at})

	if fb != nil {
		t.Fatalf("ask fell back: %v", fb)
	}
	if want := []string{"To King's Cross St Pancras: 453 in 4 min", "then 12 min walk from Euston Road"}; out.Understood != "To King's Cross St Pancras:" || !slices.Equal(out.Lines, want) {
		t.Errorf("ask gave %+v; want the fixture's answer %q", out, want)
	}
	reqs := api.Requests(t)
	if len(reqs) != 2 {
		t.Fatalf("%d requests; want 2", len(reqs))
	}
	for i, req := range reqs {
		tools := arr(req["tools"])
		if len(tools) != 1 {
			t.Fatalf("request %d offers %d tools; want 1", i+1, len(tools))
		}
		tl := obj(tools[0])
		schema := obj(tl["input_schema"])
		if tl["name"] != "arrivals" || tl["strict"] != true || schema["type"] != "object" ||
			obj(obj(schema["properties"])["stop"])["type"] != "string" ||
			!slices.Equal(arr(schema["required"]), []any{"stop"}) || schema["additionalProperties"] != false {
			t.Errorf("request %d's tool is %v; want arrivals, strict, with its schema", i+1, tl)
		}
		if tc := obj(req["tool_choice"]); tc["type"] != "auto" {
			t.Errorf("request %d's tool_choice is %v; want auto", i+1, tc)
		}
		if oc := obj(req["output_config"]); oc["effort"] != "medium" {
			t.Errorf("request %d's effort is %v; want medium", i+1, oc["effort"])
		}
		if system := arr(req["system"]); len(system) != 3 || obj(system[1])["text"] != instructions {
			t.Errorf("request %d's system is %v; want the prompt, the pack's instructions, the profile", i+1, system)
		}
	}
	msgs := arr(reqs[1]["messages"])
	if len(msgs) != 3 {
		t.Fatalf("the second request has %d messages; want the question, the tool use and its result", len(msgs))
	}
	use := obj(arr(obj(msgs[1])["content"])[0])
	if obj(msgs[1])["role"] != "assistant" || use["type"] != "tool_use" || use["id"] != "toolu_01FIXTUREarrivals00001" ||
		use["name"] != "arrivals" || obj(use["input"])["stop"] != "490000173RC" {
		t.Errorf("the second request's second message is %v; want the fixture's tool use", msgs[1])
	}
	result := obj(arr(obj(msgs[2])["content"])[0])
	if obj(msgs[2])["role"] != "user" || result["type"] != "tool_result" || result["tool_use_id"] != "toolu_01FIXTUREarrivals00001" ||
		!strings.Contains(string(mustJSON(t, result["content"])), "due_in_min") {
		t.Errorf("the second request's last message is %v; want the tool's result for the fixture's id", msgs[2])
	}
}

// minimaxTriage is triage on a client for a provider like MiniMax-M3 (ADR
// 0007): structured output through a forced tool, and no effort.
func minimaxTriage(api *fakeAPI) *triage.Op {
	return triage.New(triage.Config{
		Client: client.New(client.Config{BaseURL: api.srv.URL, APIKey: "test-key-not-real", Structured: client.StructuredTool, NoEffort: true}),
		Model:  "MiniMax-M3",
		Effort: "low",
		Profile: ops.Profile{
			Timezone: "Europe/London", Lines: []string{"453", "88"},
			Stop: "Oxford Circus Stn / Regent St", Direction: "towards Marylebone",
		},
	})
}

// TestToolStructuredOutput (S1-6, R8.8, ADR 0007): with structured
// output through a tool, the request carries the op's schema as one strict
// tool, "answer", with tool_choice forced to it, and no
// output_config.format. The answer's tool_use input is the op's output
// (minimax-tool-triage.json, shaped like the 2026-11-01 probe's response:
// thinking, then the forced tool), and the guards apply unchanged: here it's
// grounded (453 is in the facts) and fits.
func TestToolStructuredOutput(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	api := newFakeAPI(t, "minimax-tool-triage")
	out, fb := minimaxTriage(api).Run(context.Background(), triage.Input{Key: "k", Facts: map[string]any{"line": "453"}, Text: "A notice about Wigmore Street.", Now: at})
	if fb != nil {
		t.Fatalf("triage fell back: %v", fb)
	}
	if want := (triage.Output{AffectsMe: true, Severity: "major", Line: "453 towards Marylebone diverted via Wigmore Street"}); out != want {
		t.Errorf("triage gave %+v; want the tool's input %+v", out, want)
	}
	reqs := api.Requests(t)
	if len(reqs) != 1 {
		t.Fatalf("%d requests; want 1", len(reqs))
	}
	req := reqs[0]
	tools := arr(req["tools"])
	if len(tools) != 1 {
		t.Fatalf("the request offers %d tools; want 1, the answer's", len(tools))
	}
	tl := obj(tools[0])
	props := obj(obj(tl["input_schema"])["properties"])
	if tl["name"] != "answer" || tl["strict"] != true || obj(props["affects_me"])["type"] != "boolean" ||
		!slices.Equal(arr(obj(props["severity"])["enum"]), []any{"minor", "major", "severe"}) {
		t.Errorf("the tool is %v; want answer, strict, with triage's schema", tl)
	}
	if tc := obj(req["tool_choice"]); tc["type"] != "tool" || tc["name"] != "answer" {
		t.Errorf("tool_choice is %v; want the answer tool, forced", tc)
	}
	if oc := obj(req["output_config"]); oc["format"] != nil {
		t.Errorf("output_config.format is %v; want none", oc["format"])
	}
}

// TestToolAnswerKeepsARefusal (S1-6, R8.3, R8.8, task 18.1's review, L7):
// through the answer tool, a response that stopped for a refusal, or at its
// token limit, isn't the op's output though it carries an answer call: the
// op falls back, for the refusal as a refusal. minimax-tool-triage.json, its
// stop_reason changed by hand.
func TestToolAnswerKeepsARefusal(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	for _, c := range []struct {
		stop string
		want ops.Reason
	}{
		{"refusal", ops.ReasonRefusal},
		{"max_tokens", ""},
	} {
		r := fixture(t, "minimax-tool-triage")
		r.Body = json.RawMessage(strings.Replace(string(r.Body), `"stop_reason": "tool_use"`, `"stop_reason": "`+c.stop+`"`, 1))
		if !strings.Contains(string(r.Body), c.stop) {
			t.Fatalf("the fixture's stop_reason wasn't replaced")
		}
		_, fb := minimaxTriage(serveReplies(t, r)).Run(context.Background(), triage.Input{Key: "k", Facts: map[string]any{"line": "453"}, Text: "A notice about Wigmore Street.", Now: at})
		if fb == nil || (c.want != "" && fb.Reason != c.want) {
			t.Errorf("stop_reason %s with an answer call: fallback %v; want one%s", c.stop, fb, map[bool]string{true: " for " + string(c.want)}[c.want != ""])
		}
	}
}

// TestNoEffortWhenUnsupported (S1-6, R8.8): a provider that doesn't take
// effort gets no output_config.effort, whatever the op's effort is.
func TestNoEffortWhenUnsupported(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	api := newFakeAPI(t, "minimax-tool-triage")
	minimaxTriage(api).Run(context.Background(), triage.Input{Key: "k", Facts: map[string]any{"line": "453"}, Text: "A notice.", Now: at})
	reqs := api.Requests(t)
	if len(reqs) != 1 {
		t.Fatalf("%d requests; want 1", len(reqs))
	}
	if oc, ok := reqs[0]["output_config"]; ok && obj(oc)["effort"] != nil {
		t.Errorf("output_config is %v; want no effort", oc)
	}
}

// refusedByTheAPI lists what v, a request's schema, holds at any depth that
// the Messages API refuses (Anthropic's structured outputs docs, §JSON
// Schema limitations, as ADR 0017's decision 6 gives them): the keywords
// maxItems, minLength, maxLength, minimum, maximum and multipleOf; a
// minItems over 1; and an additionalProperties other than false.
func refusedByTheAPI(v any) []string {
	var got []string
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			n, _ := e.(float64)
			switch {
			case slices.Contains([]string{"maxItems", "minLength", "maxLength", "minimum", "maximum", "multipleOf"}, k):
				got = append(got, k)
			case k == "minItems" && n > 1:
				got = append(got, "minItems over 1")
			case k == "additionalProperties" && e != false:
				got = append(got, "additionalProperties other than false")
			}
			got = append(got, refusedByTheAPI(e)...)
		}
	case []any:
		for _, e := range v {
			got = append(got, refusedByTheAPI(e)...)
		}
	}
	return got
}

// TestRequestSchemaHasOnlyWhatTheAPITakes (S1-6, ADR 0017's decision 6,
// task 17.2b): ask's schema allows 1 or 2 lines and brief's 1 to 3, and the
// Messages API refuses maxItems (17.3's live run: 400, "For 'array' type,
// property 'maxItems' is not supported"). For triage, brief and ask, the
// request's output_config.format.schema, and each strict tool's schema,
// hold nothing the API refuses, and the fake API, which refuses them as the
// real one does, answers. The op's full schema still holds locally: ask
// answered with 3 lines falls back on the schema guard.
func TestRequestSchemaHasOnlyWhatTheAPITakes(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	profile := ops.Profile{Timezone: "Europe/London", Lines: []string{"453", "88"}}
	check := func(op string, api *fakeAPI) {
		t.Helper()
		reqs := api.Requests(t)
		if len(reqs) == 0 {
			t.Fatalf("%s made no request", op)
		}
		for i, req := range reqs {
			schema := obj(obj(req["output_config"])["format"])["schema"]
			if schema == nil {
				t.Errorf("%s's request %d has no output_config.format.schema", op, i+1)
			}
			if got := refusedByTheAPI(schema); len(got) > 0 {
				t.Errorf("%s's request %d: output_config.format.schema holds %q, which the API refuses: %s", op, i+1, got, mustJSON(t, schema))
			}
			for _, tl := range arr(req["tools"]) {
				if got := refusedByTheAPI(obj(tl)["input_schema"]); len(got) > 0 {
					t.Errorf("%s's request %d: tool %v's schema holds %q, which the API refuses", op, i+1, obj(tl)["name"], got)
				}
			}
		}
	}

	api := newFakeAPI(t, "triage")
	_, fb := triage.New(triage.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "low", Profile: profile}).
		Run(context.Background(), triage.Input{Key: "k", Facts: map[string]any{"line": "453"}, Text: "A notice.", Now: at})
	check("triage", api)
	if fb != nil {
		t.Errorf("triage fell back: %v; want the fake API's answer", fb)
	}

	api = newFakeAPI(t, "brief")
	_, fb = brief.New(brief.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "low", Profile: profile}).
		Run(context.Background(), brief.Input{Signals: []kit.Signal{{Source: "arrivals", Kind: "pack.arrivals", Facts: map[string]any{"line": "453"}}}, Now: at})
	check("brief", api)
	if fb != nil && fb.Reason == ops.ReasonError {
		t.Errorf("brief's call failed: %v; want the fake API's answer", fb)
	}

	askOp := func(api *fakeAPI) *ask.Op {
		return ask.New(ask.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "medium", Profile: profile, Tools: []kit.Tool{tool{}}})
	}
	api = newFakeAPI(t, "ask_tool_use", "ask_answer")
	_, fb = askOp(api).Run(context.Background(), ask.Input{Question: "How do I get to King's Cross?", Now: at})
	check("ask", api)
	if fb != nil {
		t.Errorf("ask fell back: %v; want the fake API's answer", fb)
	}

	// Three lines, where ask's full schema allows two: the API, given no
	// maxItems, may send them, and the guard refuses them.
	three := fixture(t, "ask_answer")
	var body map[string]any
	if err := json.Unmarshal(three.Body, &body); err != nil {
		t.Fatal(err)
	}
	obj(arr(body["content"])[0])["text"] = `{"understood":"To King's Cross St Pancras:","lines":["To King's Cross St Pancras: 453 in 4 min","then 12 min walk","from Euston Road"]}`
	three.Body = mustJSON(t, body)
	api = serveReplies(t, fixture(t, "ask_tool_use"), three)
	_, fb = askOp(api).Run(context.Background(), ask.Input{Question: "How do I get to King's Cross?", Now: at})
	if fb == nil || fb.Reason != ops.ReasonSchema {
		t.Errorf("ask answered with 3 lines: fallback %v; want the schema guard's, since its schema allows 2", fb)
	}
}

// triageReply is the triage fixture with its answer's line replaced.
func triageReply(t *testing.T, line string) reply {
	t.Helper()
	r := fixture(t, "triage")
	var body map[string]any
	if err := json.Unmarshal(r.Body, &body); err != nil {
		t.Fatal(err)
	}
	out := mustJSON(t, map[string]any{"affects_me": true, "severity": "major", "line": line})
	obj(arr(body["content"])[0])["text"] = string(out)
	r.Body = mustJSON(t, body)
	return r
}

// TestPromptBudgetLeavesAMargin (S1-6, ADR 0018's decision 3 revised, task
// 17.2g, in place of 17.2c's TestTriagePromptCarriesTheBudget): the API no
// longer bounds a line's length (TestRequestSchemaPatternIsUnbounded), so
// each op's prompt asks for a margin under the caps: N − 4 characters. With
// the board's caps, 38 characters a line (caps.chars in
// testdata/protocol/to-host/valid/hello.ndjson), triage's, brief's and
// ask's prompts each say at most 34; with no caps, the protocol's 128 less
// 4, 124. Fits still enforces N: with the board's caps an answer of 38
// characters is shown, and one of 39 falls back on fit, with triage's
// judgement kept (ADR 0017's decision 4). The numbers are worked by hand.
func TestPromptBudgetLeavesAMargin(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	const (
		fits    = "453 diverted via Wigmore Street today!"  // 38 characters
		over    = "453 diverted via Wigmore Street, today!" // 39
		askFits = "Next run: none due at Wigmore St today"  // 38, beginning with understood
		askOver = "Next run: none due at Wigmore St, today" // 39
	)
	for _, s := range []string{fits, askFits} {
		if n := utf8.RuneCountInString(s); n != 38 {
			t.Fatalf("the test's line %q is %d characters; want 38", s, n)
		}
	}
	for _, s := range []string{over, askOver} {
		if n := utf8.RuneCountInString(s); n != 39 {
			t.Fatalf("the test's line %q is %d characters; want 39", s, n)
		}
	}
	profile := ops.Profile{Timezone: "Europe/London", Lines: []string{"453"}}
	facts := map[string]any{"line": "453"}

	// prompt is the request's system text, which holds the op's prompt.
	prompt := func(api *fakeAPI) string {
		t.Helper()
		reqs := api.Requests(t)
		if len(reqs) == 0 {
			t.Fatal("no request")
		}
		var text strings.Builder
		for _, b := range arr(reqs[0]["system"]) {
			text.WriteString(obj(b)["text"].(string))
		}
		return text.String()
	}
	type run func(chars []int, line string) (*fakeAPI, string, *ops.Fallback)
	for _, op := range []struct {
		name       string
		fits, over string
		run        run
	}{
		{"triage", fits, over, func(chars []int, line string) (*fakeAPI, string, *ops.Fallback) {
			api := serveReplies(t, triageReply(t, line))
			out, fb := triage.New(triage.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "low", Profile: profile}).
				Run(context.Background(), triage.Input{Key: "k", Facts: facts, Text: "A notice.", Caps: protocol.Caps{Chars: chars}, Now: at})
			if fb != nil && !(triage.Judged(fb) && out.AffectsMe && out.Severity == "major") {
				t.Errorf("triage of %q: gave %+v, fallback %v; want the model's judgement kept", line, out, fb)
			}
			return api, out.Line, fb
		}},
		{"brief", fits, over, func(chars []int, line string) (*fakeAPI, string, *ops.Fallback) {
			api := serveReplies(t, briefReply(t, line))
			out, fb := brief.New(brief.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "low", Profile: profile}).
				Run(context.Background(), brief.Input{Signals: []kit.Signal{{Source: "arrivals", Kind: "pack.arrivals", Facts: facts}}, Caps: protocol.Caps{Chars: chars}, Now: at})
			return api, strings.Join(out.Lines, "|"), fb
		}},
		{"ask", askFits, askOver, func(chars []int, line string) (*fakeAPI, string, *ops.Fallback) {
			api := serveReplies(t, answerReply(t, "Next run:", line))
			out, fb := ask.New(ask.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "medium", Profile: profile}).
				Run(context.Background(), ask.Input{Question: "When's the next run?", Caps: protocol.Caps{Chars: chars}, Now: at})
			return api, strings.Join(out.Lines, "|"), fb
		}},
	} {
		for _, c := range []struct {
			chars  []int
			budget string
		}{
			{[]int{38, 38, 38}, "at most 34 characters"},
			{nil, "at most 124 characters"},
		} {
			api, _, _ := op.run(c.chars, op.fits)
			if p := prompt(api); !strings.Contains(p, c.budget) {
				t.Errorf("caps %v: %s's prompt doesn't say %q:\n%s", c.chars, op.name, c.budget, p)
			}
		}

		board := []int{38, 38, 38}
		if _, got, fb := op.run(board, op.fits); fb != nil || got != op.fits {
			t.Errorf("%s answered %q, 38 characters, with the board's caps: gave %q, fallback %v; want it shown", op.name, op.fits, got, fb)
		}
		if _, got, fb := op.run(board, op.over); fb == nil || fb.Reason != ops.ReasonFit {
			t.Errorf("%s answered %q, 39 characters, with the board's caps: gave %q, fallback %v; want a fit fallback", op.name, op.over, got, fb)
		}
	}
}

// TestPromptBudgetFromWidth (S1-6, ADR 0020's decision 1, task 17.4b): with
// caps that have advances, an op's prompt asks for N − 4 characters a line,
// where N = ⌊width_px × 63 / the sum of the advances of a–z, A–Z, 0–9 and
// the space⌋. With the board's hello (hello.ndjson), the sum is 801 (worked
// by hand: a–z 305, A–Z 374, 0–9 117, the space 5), so N = ⌊616 × 63 / 801⌋
// = ⌊48.4⌋ = 48, and each of triage's, brief's and ask's prompts says at
// most 44. With a hello of characters only, [38,38,38], it says 34 as
// before; with no caps, 124.
func TestPromptBudgetFromWidth(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	data, err := os.ReadFile("../../testdata/protocol/to-host/valid/hello.ndjson")
	if err != nil {
		t.Fatal(err)
	}
	m, err := protocol.Decode(bytes.TrimSuffix(data, []byte("\n")))
	if err != nil {
		t.Fatal(err)
	}
	board := m.(protocol.Hello).Caps
	profile := ops.Profile{Timezone: "Europe/London", Lines: []string{"453"}}
	facts := map[string]any{"line": "453"}
	prompt := func(api *fakeAPI) string {
		t.Helper()
		reqs := api.Requests(t)
		if len(reqs) == 0 {
			t.Fatal("no request")
		}
		var text strings.Builder
		for _, b := range arr(reqs[0]["system"]) {
			text.WriteString(obj(b)["text"].(string))
		}
		return text.String()
	}
	for _, op := range []struct {
		name string
		run  func(caps protocol.Caps) *fakeAPI
	}{
		{"triage", func(caps protocol.Caps) *fakeAPI {
			api := serveReplies(t, triageReply(t, "453 diverted"))
			triage.New(triage.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "low", Profile: profile}).
				Run(context.Background(), triage.Input{Key: "k", Facts: facts, Text: "A notice.", Caps: caps, Now: at})
			return api
		}},
		{"brief", func(caps protocol.Caps) *fakeAPI {
			api := serveReplies(t, briefReply(t, "453 running"))
			brief.New(brief.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "low", Profile: profile}).
				Run(context.Background(), brief.Input{Signals: []kit.Signal{{Source: "arrivals", Kind: "pack.arrivals", Facts: facts}}, Caps: caps, Now: at})
			return api
		}},
		{"ask", func(caps protocol.Caps) *fakeAPI {
			api := serveReplies(t, answerReply(t, "Next run:", "Next run: none"))
			ask.New(ask.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "medium", Profile: profile}).
				Run(context.Background(), ask.Input{Question: "When's the next run?", Caps: caps, Now: at})
			return api
		}},
	} {
		for _, c := range []struct {
			name   string
			caps   protocol.Caps
			budget string
		}{
			{"the board's hello", board, "at most 44 characters"},
			{"characters only", protocol.Caps{Lines: 3, Chars: []int{38, 38, 38}}, "at most 34 characters"},
			{"no caps", protocol.Caps{}, "at most 124 characters"},
		} {
			if p := prompt(op.run(c.caps)); !strings.Contains(p, c.budget) {
				t.Errorf("%s: %s's prompt doesn't say %q:\n%s", c.name, op.name, c.budget, p)
			}
		}
	}
}

// briefReply is the brief fixture with its answer's lines replaced.
func briefReply(t *testing.T, lines ...string) reply {
	t.Helper()
	r := fixture(t, "brief")
	var body map[string]any
	if err := json.Unmarshal(r.Body, &body); err != nil {
		t.Fatal(err)
	}
	obj(arr(body["content"])[0])["text"] = string(mustJSON(t, map[string]any{"lines": lines}))
	r.Body = mustJSON(t, body)
	return r
}

// answerReply is the ask_answer fixture with its answer replaced by
// understood and lines.
func answerReply(t *testing.T, understood string, lines ...string) reply {
	t.Helper()
	r := fixture(t, "ask_answer")
	var body map[string]any
	if err := json.Unmarshal(r.Body, &body); err != nil {
		t.Fatal(err)
	}
	out := mustJSON(t, map[string]any{"understood": understood, "lines": lines})
	obj(arr(body["content"])[0])["text"] = string(out)
	r.Body = mustJSON(t, body)
	return r
}

// TestRequestSchemaPatternIsUnbounded (S1-6, ADR 0018's decision 3 revised,
// task 17.2g, in place of 17.2e's TestRequestSchemaCarriesTheCapsPattern):
// in an array's items the API won't compile a bounded repetition such as
// ^[ -~]{1,38}$ (17.3's third run: no answer in 60 s, or "Schema is too
// complex."), and on triage's line it cut lines mid-word. So each op's
// request schema gives its lines ^[ -~]+$, printable ASCII with no length
// bound, whatever the caps: with the board's [38,38,38] and with none.
// Triage's line is one line; ask's and brief's lines are each an item of
// lines. No pattern anywhere in a request holds a "{". The pattern is
// written out here by hand.
func TestRequestSchemaPatternIsUnbounded(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	const pattern = "^[ -~]+$"
	profile := ops.Profile{Timezone: "Europe/London", Lines: []string{"453", "88"}}
	for _, chars := range [][]int{{38, 38, 38}, nil} {
		lineSchema := func(op string, api *fakeAPI, path ...string) {
			t.Helper()
			reqs := api.Requests(t)
			if len(reqs) == 0 {
				t.Fatalf("caps %v: %s made no request", chars, op)
			}
			s := obj(obj(reqs[0]["output_config"])["format"])["schema"]
			for _, k := range path {
				s = obj(s)[k]
			}
			if got := obj(s)["pattern"]; got != pattern {
				t.Errorf("caps %v: %s's request schema at %s is %s; want the pattern %q",
					chars, op, strings.Join(path, "."), mustJSON(t, s), pattern)
			}
			for i, req := range reqs {
				for _, p := range patterns(req) {
					if strings.Contains(p, "{") {
						t.Errorf("caps %v: %s's request %d holds the pattern %q, a bounded repetition the API won't compile", chars, op, i+1, p)
					}
				}
			}
		}

		api := serveReplies(t, triageReply(t, "453 diverted via Wigmore Street"))
		triage.New(triage.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "low", Profile: profile}).
			Run(context.Background(), triage.Input{Key: "k", Facts: map[string]any{"line": "453"}, Text: "A notice.", Caps: protocol.Caps{Chars: chars}, Now: at})
		lineSchema("triage", api, "properties", "line")

		api = newFakeAPI(t, "brief")
		brief.New(brief.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "low", Profile: profile}).
			Run(context.Background(), brief.Input{Signals: []kit.Signal{{Source: "arrivals", Kind: "pack.arrivals", Facts: map[string]any{"line": "453"}}}, Caps: protocol.Caps{Chars: chars}, Now: at})
		lineSchema("brief", api, "properties", "lines", "items")

		api = serveReplies(t, fixture(t, "ask_tool_use"), answerReply(t, "Next 453:", "None due"))
		ask.New(ask.Config{Client: newClient(api), Model: "claude-opus-5-5", Effort: "medium", Profile: profile, Tools: []kit.Tool{tool{}}}).
			Run(context.Background(), ask.Input{Question: "When's the next 453?", Caps: protocol.Caps{Chars: chars}, Now: at})
		lineSchema("ask", api, "properties", "lines", "items")
	}
}

// patterns are the values of every "pattern" key in a decoded request, at
// any depth: its output_config, its tools' schemas and anything else.
func patterns(v any) []string {
	var out []string
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			if s, ok := e.(string); ok && k == "pattern" {
				out = append(out, s)
			}
			out = append(out, patterns(e)...)
		}
	case []any:
		for _, e := range v {
			out = append(out, patterns(e)...)
		}
	}
	return out
}

// TestAskToolLoopKeepsThinking (S1-6, F10): the model thinks before it calls
// a tool (ask_tool_use_thinking.json: a thinking block with its signature, a
// redacted_thinking block, then the tool use). Ask's second request must
// carry that assistant turn back exactly as the API sent it, every block in
// order and unchanged, or the API refuses the turn.
func TestAskToolLoopKeepsThinking(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	api := newFakeAPI(t, "ask_tool_use_thinking", "ask_answer")
	op := ask.New(ask.Config{
		Client: newClient(api), Model: "claude-opus-5-5", Effort: "medium",
		Profile: ops.Profile{Timezone: "Europe/London", Lines: []string{"453"}},
		Tools:   []kit.Tool{tool{}},
	})

	if _, fb := op.Run(context.Background(), ask.Input{Question: "How do I get to King's Cross?", Now: at}); fb != nil {
		t.Fatalf("ask fell back: %v", fb)
	}
	reqs := api.Requests(t)
	if len(reqs) != 2 {
		t.Fatalf("%d requests; want 2", len(reqs))
	}
	data, err := os.ReadFile("../../testdata/anthropic/ask_tool_use_thinking.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Body struct {
			Content []any `json:"content"`
		} `json:"body"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	msgs := arr(reqs[1]["messages"])
	if len(msgs) != 3 || obj(msgs[1])["role"] != "assistant" {
		t.Fatalf("the second request's messages are %v; want the question, the assistant's turn and the tool's result", msgs)
	}
	if got := arr(obj(msgs[1])["content"]); !reflect.DeepEqual(got, fixture.Body.Content) {
		t.Errorf("the second request's assistant turn is\n%s\nwant the response's content unchanged:\n%s", mustJSON(t, got), mustJSON(t, fixture.Body.Content))
	}
}

// refusedTool is a read-only test tool whose API refuses it, as the
// travel app's journey planner refuses API clients (ADR 0018): its server answers 403
// with a challenge page. Its error holds all it could: the status, the URL
// and the page. It's named for the ask fixture's tool use.
type refusedTool struct{ url string }

func (refusedTool) Name() string { return "arrivals" }
func (refusedTool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"stop":{"type":"string"}},"required":["stop"],"additionalProperties":false}`)
}
func (r refusedTool) Call(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.url+"/Journey/JourneyResults/490000173RC/to/Paddington", nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s: %s", req.URL, resp.Status, body)
	}
	return body, nil
}

// TestRefusedToolSaysOnlyUnavailable checks R7.1 as ADR 0018 amends it
// (S1-6): a tool whose server answers 403 gives the model, in the second
// request's tool result, only {"error":"unavailable"}, marked an error, with
// no status code, URL or page it could quote. Ask's log still records the
// status, with the tool's name.
func TestRefusedToolSaysOnlyUnavailable(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	planner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cf-Mitigated", "challenge")
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, "<html><title>Just a moment...</title>Verification required. Enable JavaScript and cookies to continue</html>")
	}))
	t.Cleanup(planner.Close)
	api := newFakeAPI(t, "ask_tool_use", "ask_answer")
	var log strings.Builder
	op := ask.New(ask.Config{
		Client: newClient(api), Model: "claude-opus-5-5", Effort: "medium",
		Profile: ops.Profile{Timezone: "Europe/London", Lines: []string{"453"}},
		Tools:   []kit.Tool{refusedTool{planner.URL}},
		Log:     slog.New(slog.NewTextHandler(&log, nil)),
	})

	op.Run(context.Background(), ask.Input{Question: "When's the next 453?", Now: at})

	reqs := api.Requests(t)
	if len(reqs) != 2 {
		t.Fatalf("%d requests; want 2, the question and the tool's result", len(reqs))
	}
	msgs := arr(reqs[1]["messages"])
	result := obj(arr(obj(msgs[len(msgs)-1])["content"])[0])
	var text []string
	for _, b := range arr(result["content"]) {
		text = append(text, fmt.Sprint(obj(b)["text"]))
	}
	if result["type"] != "tool_result" || result["is_error"] != true || strings.Join(text, "") != `{"error":"unavailable"}` {
		t.Errorf("the model was given %s; want only {\"error\":\"unavailable\"}, marked an error", mustJSON(t, result))
	}
	sent := string(mustJSON(t, reqs[1]))
	for _, leak := range []string{"403", "Forbidden", planner.URL, "Journey", "Verification"} {
		if strings.Contains(sent, leak) {
			t.Errorf("the second request holds %q, from the refused tool's error", leak)
		}
	}
	if l := log.String(); !strings.Contains(l, "403 Forbidden") || !strings.Contains(l, "arrivals") {
		t.Errorf("ask's log is %q; want the tool's name and its status, 403 Forbidden", l)
	}
}

// TestRefusalResponseMapsToRefusal checks R8.3 and D5 at the adapter
// (S1-6): the refusal fixture (stop_reason refusal, no content) comes back
// from Do as a refusal with no output and no tool calls, and its usage
// (418 in, 3 out, 1,536 read from the cache); and triage, given it, falls
// back with reason refusal.
func TestRefusalResponseMapsToRefusal(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	api := newFakeAPI(t, "refusal")
	c := newClient(api)

	resp, err := c.Do(context.Background(), llm.Request{Op: "triage", Model: "claude-opus-5-5", Effort: "low", MaxTokens: 1024,
		System: []string{"A prompt."}, Messages: []llm.Message{{Role: llm.User, Text: "A notice."}}})

	if err != nil {
		t.Fatalf("Do: %v; want the refusal as a response", err)
	}
	if resp.StopReason != llm.StopRefusal || resp.Output != nil || resp.ToolUses != nil {
		t.Errorf("Do gave stop %q, output %s, tool uses %v; want a refusal with neither", resp.StopReason, resp.Output, resp.ToolUses)
	}
	if want := (llm.Usage{InputTokens: 418, OutputTokens: 3, CacheReadTokens: 1536}); resp.Usage != want {
		t.Errorf("Do's usage is %+v; want %+v", resp.Usage, want)
	}

	op := triage.New(triage.Config{Client: c, Model: "claude-opus-5-5", Effort: "low", Profile: ops.Profile{Timezone: "Europe/London"}})
	if _, fb := op.Run(context.Background(), triage.Input{Key: "k", Text: "A notice.", Now: at}); fb == nil || fb.Reason != ops.ReasonRefusal {
		t.Errorf("triage on a refusal: fallback %v; want a refusal", fb)
	}
}

// TestErrorClasses checks the adapter's retries and error classes (R8.3,
// S1-6), against the error fixtures: a 429 is retried and then fails as
// rate-limited; a 400 isn't retried and fails as a bad request; a 529 is
// retried, and fails as overloaded, or is answered on a retry. With 2
// retries, a failure that's retried is 3 requests. The 429 says Retry-After
// 12 s; the client waits that, capped at its MaxWait (20 ms here), so its
// two retries take at least 40 ms.
func TestErrorClasses(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	const wait = 20 * time.Millisecond
	req := llm.Request{Op: "triage", Model: "claude-opus-5-5", Effort: "low", MaxTokens: 1024,
		System: []string{"A prompt."}, Messages: []llm.Message{{Role: llm.User, Text: "A notice."}}}
	for _, c := range []struct {
		name     string
		replies  []string
		requests int
		class    error // nil: answered
	}{
		{"a 429", []string{"error_429"}, 3, llm.ErrRateLimited},
		{"a 400", []string{"error_400"}, 1, llm.ErrBadRequest},
		{"a 529", []string{"error_529"}, 3, llm.ErrOverloaded},
		{"a 529, then an answer", []string{"error_529", "triage"}, 2, nil},
	} {
		api := newFakeAPI(t, c.replies...)
		cl := client.New(client.Config{BaseURL: api.srv.URL, APIKey: "test-key-not-real", MaxRetries: 2, MaxWait: wait})

		start := time.Now()
		resp, err := cl.Do(context.Background(), req)
		took := time.Since(start)

		if n := len(api.Requests(t)); n != c.requests {
			t.Errorf("%s: %d requests; want %d", c.name, n, c.requests)
		}
		switch {
		case c.class == nil && (err != nil || resp.StopReason != llm.StopEndTurn):
			t.Errorf("%s: Do gave %+v, %v; want the answer", c.name, resp, err)
		case c.class != nil && !errors.Is(err, c.class):
			t.Errorf("%s: Do's error is %v; want %v", c.name, err, c.class)
		}
		if c.name == "a 429" && took < 2*wait {
			t.Errorf("a 429: Do took %v; want at least %v, waiting Retry-After capped at %v twice", took, 2*wait, wait)
		}
	}
}

// TestTimeoutIsUnavailable checks a call that outlives its context (S1-6's
// timeouts), added by the lane's review: against a fake Messages API that
// never answers, Do gives up when ctx does (here after 100 ms, so well
// within 1 s), fails as unavailable, and isn't retried.
func TestTimeoutIsUnavailable(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	var mu sync.Mutex
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests++
		mu.Unlock()
		io.Copy(io.Discard, r.Body) // read, so the server sees the client hang up
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	cl := client.New(client.Config{BaseURL: srv.URL, APIKey: "test-key-not-real", MaxRetries: 2, MaxWait: 20 * time.Millisecond})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	start := time.Now()
	_, err := cl.Do(ctx, llm.Request{Op: "triage", Model: "claude-opus-5-5", Effort: "low", MaxTokens: 1024,
		System: []string{"A prompt."}, Messages: []llm.Message{{Role: llm.User, Text: "A notice."}}})
	took := time.Since(start)

	if !errors.Is(err, llm.ErrUnavailable) {
		t.Errorf("Do's error is %v; want %v", err, llm.ErrUnavailable)
	}
	if took > time.Second {
		t.Errorf("Do took %v; want it to give up with ctx, after 100 ms", took)
	}
	mu.Lock()
	defer mu.Unlock()
	if requests != 1 {
		t.Errorf("%d requests; want 1, since a call whose ctx is done isn't retried", requests)
	}
}

// TestUsageIsReported checks N5 and D10 through the adapter (S1-6): a
// triage answered by the triage fixture (412 input tokens, 38 output, 1,536
// read from the prompt cache, none written) is reported by the ledger with
// all its tokens and its dollars at the example app's prices. Worked by
// hand: 412 × $4.00 + 38 × $20.00 + 1,536 × $0.20, per million, is $0.0016480
// + $0.0007600 + $0.0003072 = $0.0027152.
func TestUsageIsReported(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	api := newFakeAPI(t, "triage")
	led := ledger.New(ledger.Config{
		Now:    func() time.Time { return at },
		Prices: map[string]ledger.Price{"claude-opus-5-5": {Input: 4.00, Output: 20.00, CacheRead: 0.20}},
	})
	op := triage.New(triage.Config{Client: newClient(api), Ledger: led, Model: "claude-opus-5-5", Effort: "low", Profile: ops.Profile{Timezone: "Europe/London"}})

	if _, fb := op.Run(context.Background(), triage.Input{Key: "k", Facts: map[string]any{"line": "453"}, Text: "A notice.", Now: at}); fb != nil {
		t.Fatalf("triage fell back: %v", fb)
	}

	got := led.Report().Ops["triage"]
	if got.Calls != 1 || got.InputTokens != 412 || got.OutputTokens != 38 || got.CacheReadTokens != 1536 || got.CacheWriteTokens != 0 {
		t.Errorf("the report's triage is %+v; want 1 call, 412 in, 38 out, 1536 read from the cache, 0 written", got)
	}
	if math.Abs(got.USD-0.0027152) > 1e-9 {
		t.Errorf("the report's triage cost $%.7f; want $0.0027152", got.USD)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
