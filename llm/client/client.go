// Package client is the LLM client: kit/llm's Client, made with the
// Anthropic Go SDK against the Messages API (design D5, R5, R7).
package client

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"

	"github.com/MaverickHQ/llm-bar/kit/llm"
)

// Config is how a client is made.
type Config struct {
	// BaseURL overrides the API's; tests point it at the fake Messages API
	// on 127.0.0.1. "" is the SDK's default.
	BaseURL string
	// APIKey is the key to call with. "" leaves it to the SDK, which reads
	// ANTHROPIC_API_KEY (design §Operations).
	APIKey string
	// MaxRetries is how many times a failed call that may succeed later
	// (a 429, a 529, another 5xx, the network) is tried again; 0 means 2,
	// and less than 0 none: one call, as the setup page's test of a model
	// makes (phase 3's R7.4).
	MaxRetries int
	// MaxWait caps the wait before a retry, which is the response's
	// Retry-After if it has one; 0 means 10 s.
	MaxWait time.Duration
	// Structured is how the endpoint gives structured output (R8.8):
	// StructuredOutputConfig ("" too), or StructuredTool for one that
	// ignores output_config, such as MiniMax's (ADR 0007).
	Structured string
	// NoEffort leaves output_config.effort out, for a model that doesn't
	// take it.
	NoEffort bool
}

// The ways an endpoint gives structured output.
const (
	StructuredOutputConfig = "output_config"
	StructuredTool         = "tool"
)

// A Client is an llm.Client on the Messages API.
type Client struct {
	api        anthropic.Client
	retries    int
	maxWait    time.Duration
	structured string
	noEffort   bool
}

// answerTool is the forced tool's name, when structured output comes
// through a tool: its input is the op's output.
const answerTool = "answer"

var _ llm.Client = (*Client)(nil)

// New makes a client. It does its own retries, so the SDK's are off.
//
// A client with its own BaseURL, another provider's or a fake's, takes none
// of the SDK's environment defaults: no ANTHROPIC_API_KEY,
// ANTHROPIC_AUTH_TOKEN or ant auth key reaches another host, only APIKey
// (ADR 0021's decision 17, the security review's S3).
func New(cfg Config) *Client {
	opts := []option.RequestOption{option.WithMaxRetries(0)}
	if cfg.BaseURL != "" {
		opts = append([]option.RequestOption{option.WithoutEnvironmentDefaults()}, opts...)
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	if cfg.APIKey != "" {
		opts = append(opts, option.WithAPIKey(cfg.APIKey))
	}
	c := &Client{api: anthropic.NewClient(opts...), retries: cfg.MaxRetries, maxWait: cfg.MaxWait,
		structured: cfg.Structured, noEffort: cfg.NoEffort}
	switch {
	case c.retries == 0:
		c.retries = 2
	case c.retries < 0:
		c.retries = 0
	}
	if c.maxWait == 0 {
		c.maxWait = 10 * time.Second
	}
	return c
}

// Do makes one call: a Messages API request made from req, and its
// response as kit/llm has it. A failure is retried if it may succeed
// later, and its error wraps one of kit/llm's classes.
func (c *Client) Do(ctx context.Context, req llm.Request) (llm.Response, error) {
	p, err := params(req)
	if err != nil {
		return llm.Response{}, fmt.Errorf("%w: %v", llm.ErrBadRequest, err)
	}
	if c.noEffort {
		p.OutputConfig.Effort = ""
	}
	tool := c.structured == StructuredTool
	if tool {
		if p, err = asTool(p, req); err != nil {
			return llm.Response{}, fmt.Errorf("%w: %v", llm.ErrBadRequest, err)
		}
	}
	for attempt := 0; ; attempt++ {
		msg, err := c.api.Messages.New(ctx, p)
		if err == nil {
			r := response(msg)
			if tool {
				r = answered(r)
			}
			return r, nil
		}
		retry, wait, class := classify(ctx, err, attempt)
		if !retry || attempt >= c.retries {
			return llm.Response{}, fmt.Errorf("%w: %w", class, err) // the API's error too, for Status
		}
		select {
		case <-time.After(min(wait, c.maxWait)):
		case <-ctx.Done():
			return llm.Response{}, fmt.Errorf("%w: %v", llm.ErrUnavailable, ctx.Err())
		}
	}
}

// Status is the HTTP status the Messages API answered a failed Do with, the
// call whose error err is; 0 if there was no answer, such as on the
// network. The setup page's test of a model tells a refused key (401) from
// a model it has no access to (403, 404) by it (phase 3's R7.4).
func Status(err error) int {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode
	}
	return 0
}

// classify is whether a failed call may succeed later, how long to wait
// first (the response's Retry-After, or else half a second doubling with
// each attempt), and the call's class (kit/llm's), last, as Go's errors are.
//   - 429: rate limited, retried;
//   - 529: overloaded, retried;
//   - 400: a bad request, never retried;
//   - another 5xx, 408 or 409, and the network: unavailable, retried;
//   - another 4xx (such as 401): unavailable, not retried, since it won't
//     change.
func classify(ctx context.Context, err error, attempt int) (retry bool, wait time.Duration, class error) {
	wait = 500 * time.Millisecond << attempt
	var apiErr *anthropic.Error
	if !errors.As(err, &apiErr) {
		if ctx.Err() == nil {
			return true, wait, llm.ErrNetwork // no answer at all: the network (R6.6)
		}
		return false, wait, llm.ErrUnavailable
	}
	if apiErr.Response != nil {
		if s, err := strconv.Atoi(apiErr.Response.Header.Get("Retry-After")); err == nil && s >= 0 {
			wait = time.Duration(s) * time.Second
		}
	}
	switch code := apiErr.StatusCode; {
	case code == 429:
		return true, wait, llm.ErrRateLimited
	case code == 529:
		return true, wait, llm.ErrOverloaded
	case code == 400:
		return false, 0, llm.ErrBadRequest
	case code >= 500, code == 408, code == 409:
		return true, wait, llm.ErrUnavailable
	}
	return false, 0, llm.ErrUnavailable
}

// params is req as the SDK's request (D5):
//   - the system prefix as text blocks, in req's order, with the prompt
//     cache's breakpoint on the last, so the stable prefix is cached;
//   - output_config: the effort, and the op's schema, as the API takes it
//     (forAPI), as the JSON format;
//   - no sampling parameters, which the model doesn't take.
func params(req llm.Request) (anthropic.MessageNewParams, error) {
	p := anthropic.MessageNewParams{
		Model:     req.Model,
		MaxTokens: int64(req.MaxTokens),
	}
	for i, s := range req.System {
		b := anthropic.TextBlockParam{Text: s}
		if i == len(req.System)-1 {
			b.CacheControl = anthropic.NewCacheControlEphemeralParam()
		}
		p.System = append(p.System, b)
	}
	p.OutputConfig.Effort = anthropic.OutputConfigEffort(req.Effort)
	if len(req.Schema) > 0 {
		var schema map[string]any
		if err := json.Unmarshal(req.Schema, &schema); err != nil {
			return p, fmt.Errorf("the op's schema: %w", err)
		}
		p.OutputConfig.Format = anthropic.JSONOutputFormatParam{Schema: forAPI(schema)}
	}
	for _, t := range req.Tools {
		tp, err := toolParam(t)
		if err != nil {
			return p, err
		}
		p.Tools = append(p.Tools, anthropic.ToolUnionParam{OfTool: tp})
	}
	if len(req.Tools) > 0 {
		// auto: the model rejects a forced tool choice (D5).
		p.ToolChoice = anthropic.ToolChoiceUnionParam{OfAuto: &anthropic.ToolChoiceAutoParam{}}
	}
	for _, m := range req.Messages {
		if m.Role == llm.Assistant && len(m.Content) > 0 {
			// A response's own content goes back as it came, thinking
			// blocks and their signatures included (F10).
			var blocks []anthropic.ContentBlockUnion
			if err := json.Unmarshal(m.Content, &blocks); err != nil {
				return p, fmt.Errorf("an assistant turn's content: %w", err)
			}
			mp := anthropic.Message{Content: blocks}.ToParam()
			mp.Role = anthropic.MessageParamRoleAssistant
			p.Messages = append(p.Messages, mp)
			continue
		}
		var blocks []anthropic.ContentBlockParamUnion
		if m.Text != "" {
			blocks = append(blocks, anthropic.NewTextBlock(m.Text))
		}
		for _, u := range m.ToolUses {
			blocks = append(blocks, anthropic.NewToolUseBlock(u.ID, u.Input, u.Name))
		}
		for _, r := range m.ToolResults {
			blocks = append(blocks, anthropic.NewToolResultBlock(r.ToolUseID, r.Content, r.IsError))
		}
		role := anthropic.MessageParamRoleUser
		if m.Role == llm.Assistant {
			role = anthropic.MessageParamRoleAssistant
		}
		p.Messages = append(p.Messages, anthropic.MessageParam{Role: role, Content: blocks})
	}
	return p, nil
}

// asTool is p asking for structured output through a tool instead of
// output_config.format (R8.8, ADR 0007): the op's schema as one strict tool,
// answerTool, forced when the op has no tools of its own, and when it has
// (ask), any tool must be called, so the answer comes as answerTool's.
func asTool(p anthropic.MessageNewParams, req llm.Request) (anthropic.MessageNewParams, error) {
	if len(req.Schema) == 0 {
		return p, nil
	}
	p.OutputConfig.Format = anthropic.JSONOutputFormatParam{}
	tp, err := toolParam(llm.Tool{Name: answerTool, Description: "Give your answer, in this schema.", Schema: req.Schema})
	if err != nil {
		return p, err
	}
	p.Tools = append(p.Tools, anthropic.ToolUnionParam{OfTool: tp})
	if len(req.Tools) == 0 {
		p.ToolChoice = anthropic.ToolChoiceUnionParam{OfTool: &anthropic.ToolChoiceToolParam{Name: answerTool}}
	} else {
		p.ToolChoice = anthropic.ToolChoiceUnionParam{OfAny: &anthropic.ToolChoiceAnyParam{}}
	}
	return p, nil
}

// answered is r with answerTool's call taken as the op's output: its input
// is the structured output, and the turn ends there. Only a turn that ended
// on its own or for its tools gives one: a refusal, or a turn cut at its
// token limit, stays as it came, for the op's guards (18.1's review, L7).
func answered(r llm.Response) llm.Response {
	if r.StopReason != llm.StopToolUse && r.StopReason != llm.StopEndTurn {
		return r
	}
	for i, u := range r.ToolUses {
		if u.Name == answerTool {
			r.Output = u.Input
			r.ToolUses = append(r.ToolUses[:i:i], r.ToolUses[i+1:]...)
			r.StopReason = llm.StopEndTurn
			return r
		}
	}
	return r
}

// toolParam is t as the SDK's tool: strict, so the model's input always
// matches its schema (D5), with every keyword of the schema the API takes
// kept (forAPI).
func toolParam(t llm.Tool) (*anthropic.ToolParam, error) {
	var schema map[string]any
	if err := json.Unmarshal(t.Schema, &schema); err != nil {
		return nil, fmt.Errorf("tool %s's schema: %w", t.Name, err)
	}
	schema = forAPI(schema)
	in := anthropic.ToolInputSchemaParam{Properties: schema["properties"]}
	if req, ok := schema["required"].([]any); ok {
		for _, r := range req {
			s, ok := r.(string)
			if !ok {
				return nil, fmt.Errorf("tool %s's schema: required has %v", t.Name, r)
			}
			in.Required = append(in.Required, s)
		}
	}
	extra := map[string]any{}
	for k, v := range schema {
		if k != "type" && k != "properties" && k != "required" {
			extra[k] = v
		}
	}
	if len(extra) > 0 {
		in.ExtraFields = extra
	}
	tp := &anthropic.ToolParam{Name: t.Name, InputSchema: in, Strict: anthropic.Bool(true)}
	if t.Description != "" {
		tp.Description = anthropic.String(t.Description)
	}
	return tp, nil
}

// unsupported are the keywords the Messages API refuses anywhere in a
// structured output's schema or a strict tool's (Anthropic's structured
// outputs docs, §JSON Schema limitations, read 2026-11-09; ADR 0017's
// decision 6).
var unsupported = map[string]bool{
	"maxItems": true, "minLength": true, "maxLength": true,
	"minimum": true, "maximum": true, "multipleOf": true,
}

// forAPI is schema as the Messages API takes it: at every depth, without
// the unsupported keywords, a minItems other than 0 or 1, or an
// additionalProperties other than false (ADR 0017's decision 6). The op's
// guard (llm/guard) checks the answer against the full schema, so a limit
// left out here still holds. schema itself is left as it is.
func forAPI(schema map[string]any) map[string]any {
	out := make(map[string]any, len(schema))
	for k, v := range schema {
		switch {
		case unsupported[k]:
			continue
		case k == "minItems":
			if n, ok := v.(float64); !ok || (n != 0 && n != 1) {
				continue
			}
		case k == "additionalProperties":
			if v != false {
				continue
			}
		}
		out[k] = subschemas(k, v)
	}
	return out
}

// subschemas is v, the value of schema keyword k, with each schema in it
// as forAPI makes it: a property's name is never taken for a keyword.
func subschemas(k string, v any) any {
	switch k {
	case "properties", "$defs", "definitions", "patternProperties":
		m, ok := v.(map[string]any)
		if !ok {
			return v
		}
		out := make(map[string]any, len(m))
		for name, s := range m {
			out[name] = subschema(s)
		}
		return out
	case "items", "not":
		return subschema(v)
	case "prefixItems", "anyOf", "allOf", "oneOf":
		l, ok := v.([]any)
		if !ok {
			return v
		}
		out := make([]any, len(l))
		for i, s := range l {
			out[i] = subschema(s)
		}
		return out
	}
	return v
}

// subschema is v as forAPI makes it, if it's a schema.
func subschema(v any) any {
	if s, ok := v.(map[string]any); ok {
		return forAPI(s)
	}
	return v
}

// response is msg as kit/llm has it: the text blocks together are the
// structured output, and the tool_use blocks are the model's calls.
func response(msg *anthropic.Message) llm.Response {
	r := llm.Response{
		StopReason: string(msg.StopReason),
		Usage: llm.Usage{
			InputTokens:      msg.Usage.InputTokens,
			OutputTokens:     msg.Usage.OutputTokens,
			CacheReadTokens:  msg.Usage.CacheReadInputTokens,
			CacheWriteTokens: msg.Usage.CacheCreationInputTokens,
		},
	}
	var text strings.Builder
	raw := make([]json.RawMessage, 0, len(msg.Content))
	for _, b := range msg.Content {
		raw = append(raw, json.RawMessage(b.RawJSON()))
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
		case "tool_use":
			r.ToolUses = append(r.ToolUses, llm.ToolUse{ID: b.ID, Name: b.Name, Input: b.Input})
		}
	}
	if text.Len() > 0 {
		r.Output = json.RawMessage(text.String())
	}
	if len(raw) > 0 {
		r.Content, _ = json.Marshal(raw) // raw blocks re-marshal as they are
	}
	return r
}
