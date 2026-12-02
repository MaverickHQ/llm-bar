// Package fakellm is the fake LLM that ops, the pipeline and serve run
// against in tests (design D8): an llm.Client that answers each call from a
// script, and records every call.
//
// The script is JSONL, one line per answer:
//
//	{"op": "triage", "input_sha256": "<hex>", "output": {…}, "usage": {"input_tokens": 2000, "output_tokens": 100}}
//	{"op": "ask", "input_sha256": "<hex>", "tool_use": [{"name": "arrivals", "input": {…}}]}
//	{"op": "brief", "input_sha256": "*", "refusal": true}
//	{"op": "triage", "input_sha256": "*", "error": "overloaded"}
//
// Each line has an op, an input_sha256 and exactly one answer: output (the
// structured output, end_turn), tool_use (the model's calls, tool_use),
// refusal, or error (rate_limited, overloaded, bad_request or unavailable,
// returned as kit/llm's error of that class). usage is optional.
//
// A call's input_sha256 is InputSHA256 of its request: the sha256 of the
// request's compact JSON. A line matches a call with its op and that hash;
// failing that, a line of its op with input_sha256 "*" matches any input.
// Lines are never used up. Blank lines are skipped.
package fakellm

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sync"

	"github.com/MaverickHQ/llm-bar/kit/llm"
)

// A Fake is an llm.Client.
var _ llm.Client = (*Fake)(nil)

// A Fake answers from a script. It's safe for concurrent use.
type Fake struct {
	lines []line

	mu         sync.Mutex
	calls      []Call
	unscripted []Call
}

// A Call is one call the fake received.
type Call struct {
	Op          string
	InputSHA256 string
	Request     llm.Request
}

// line is one line of the script.
type line struct {
	Op          string          `json:"op"`
	InputSHA256 string          `json:"input_sha256"`
	Output      json.RawMessage `json:"output"`
	ToolUse     []llm.ToolUse   `json:"tool_use"`
	Refusal     bool            `json:"refusal"`
	Error       string          `json:"error"`
	Usage       *struct {
		InputTokens              int64 `json:"input_tokens"`
		OutputTokens             int64 `json:"output_tokens"`
		CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

var (
	sha256Hex    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	errorsByName = map[string]error{
		"rate_limited": llm.ErrRateLimited,
		"overloaded":   llm.ErrOverloaded,
		"bad_request":  llm.ErrBadRequest,
		"unavailable":  llm.ErrUnavailable,
	}
)

// Load reads the script at path.
func Load(path string) (*Fake, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return Parse(file)
}

// Parse reads a script. A line it can't use is an error naming its number.
func Parse(r io.Reader) (*Fake, error) {
	f := &Fake{}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for n := 1; sc.Scan(); n++ {
		text := bytes.TrimSpace(sc.Bytes())
		if len(text) == 0 {
			continue
		}
		var l line
		dec := json.NewDecoder(bytes.NewReader(text))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&l); err != nil {
			return nil, fmt.Errorf("fakellm: script line %d: %w", n, err)
		}
		if err := l.check(); err != nil {
			return nil, fmt.Errorf("fakellm: script line %d: %w", n, err)
		}
		f.lines = append(f.lines, l)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("fakellm: script: %w", err)
	}
	return f, nil
}

func (l *line) check() error {
	if l.Op == "" {
		return fmt.Errorf("no op")
	}
	if l.InputSHA256 != "*" && !sha256Hex.MatchString(l.InputSHA256) {
		return fmt.Errorf("input_sha256 %q isn't \"*\" or 64 lower-case hex digits", l.InputSHA256)
	}
	answers := 0
	for _, has := range []bool{l.Output != nil, l.ToolUse != nil, l.Refusal, l.Error != ""} {
		if has {
			answers++
		}
	}
	if answers != 1 {
		return fmt.Errorf("want exactly one of output, tool_use, refusal and error; got %d", answers)
	}
	if _, ok := errorsByName[l.Error]; l.Error != "" && !ok {
		return fmt.Errorf("error %q isn't rate_limited, overloaded, bad_request or unavailable", l.Error)
	}
	return nil
}

// InputSHA256 is the key a script line names a request by: the sha256, in
// hex, of the request's compact JSON (Go's encoding/json, fields in
// llm.Request's order).
func InputSHA256(req llm.Request) string {
	data, err := json.Marshal(req)
	if err != nil {
		panic("fakellm: a request that won't encode: " + err.Error())
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Do answers one call from the script, and records it.
func (f *Fake) Do(ctx context.Context, req llm.Request) (llm.Response, error) {
	sha := InputSHA256(req)
	f.mu.Lock()
	f.calls = append(f.calls, Call{Op: req.Op, InputSHA256: sha, Request: req})
	f.mu.Unlock()

	l, ok := f.match(req.Op, sha)
	if !ok {
		f.mu.Lock()
		f.unscripted = append(f.unscripted, Call{Op: req.Op, InputSHA256: sha, Request: req})
		f.mu.Unlock()
		return llm.Response{}, fmt.Errorf("%w: op %s, input_sha256 %s", ErrUnscripted, req.Op, sha)
	}
	if l.Error != "" {
		return llm.Response{}, fmt.Errorf("fakellm: scripted %s: %w", l.Error, errorsByName[l.Error])
	}
	var resp llm.Response
	if l.Usage != nil {
		resp.Usage = llm.Usage{
			InputTokens:      l.Usage.InputTokens,
			OutputTokens:     l.Usage.OutputTokens,
			CacheReadTokens:  l.Usage.CacheReadInputTokens,
			CacheWriteTokens: l.Usage.CacheCreationInputTokens,
		}
	}
	switch {
	case l.Refusal:
		resp.StopReason = llm.StopRefusal
	case l.ToolUse != nil:
		resp.StopReason = llm.StopToolUse
		for i, u := range l.ToolUse {
			if u.ID == "" {
				u.ID = fmt.Sprintf("toolu_fake_%d", i+1)
			}
			u.Input = compact(u.Input)
			resp.ToolUses = append(resp.ToolUses, u)
		}
	default:
		resp.StopReason = llm.StopEndTurn
		resp.Output = compact(l.Output)
	}
	return resp, nil
}

// match finds the line for op and sha: an exact one, else op's "*".
func (f *Fake) match(op, sha string) (line, bool) {
	for _, l := range f.lines {
		if l.Op == op && l.InputSHA256 == sha {
			return l, true
		}
	}
	for _, l := range f.lines {
		if l.Op == op && l.InputSHA256 == "*" {
			return l, true
		}
	}
	return line{}, false
}

func compact(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return nil
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return raw
	}
	return buf.Bytes()
}

// ErrUnscripted is a call no script line answers. Its message names the op
// and the input's sha256, which is what a line for it needs.
var ErrUnscripted = errors.New("fakellm: unscripted call")

// Unscripted are the calls no line answered, oldest first.
func (f *Fake) Unscripted() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.unscripted...)
}

// A TB is the part of testing.TB that Strict uses.
type TB interface {
	Helper()
	Cleanup(func())
	Errorf(format string, args ...any)
}

// Strict fails t at its end if any call was unscripted. An op falls back to
// its template on any error, so without it an unscripted call could pass a
// test unseen.
func (f *Fake) Strict(t TB) {
	t.Helper()
	t.Cleanup(func() {
		for _, c := range f.Unscripted() {
			t.Errorf("fakellm: unscripted call: op %s, input_sha256 %s", c.Op, c.InputSHA256)
		}
	})
}

// Calls are the calls so far, oldest first.
func (f *Fake) Calls() []Call {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Call(nil), f.calls...)
}
