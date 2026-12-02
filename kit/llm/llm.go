// Package llm is the contract at the LLM boundary (design D5, D8): one call
// to the model, as the ops make it. Lane llm's Anthropic adapter
// (llm/client) and the fake, internal/fakellm, both implement Client, so ops,
// the pipeline and the tests share one shape.
//
// A Request is one Messages API call. Ask's tool loop is the op's: when the
// model calls tools, Do returns them, and the op runs them and calls Do again
// with their results.
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

// A Client makes one model call.
type Client interface {
	Do(ctx context.Context, req Request) (Response, error)
}

// A Request is one call. Its JSON form, field by field in this order, is
// what the fake keys its script on (internal/fakellm).
type Request struct {
	Op        string `json:"op"`     // triage, brief or ask
	Model     string `json:"model"`  // such as claude-opus-5-5
	Effort    string `json:"effort"` // low, medium or high: output_config.effort
	MaxTokens int    `json:"max_tokens"`
	// System is the stable prefix, in order: the op's system prompt, the
	// pack's instructions, the profile (D5). The adapter caches it.
	System []string `json:"system"`
	// Messages is the conversation, oldest first. Volatile data, such as the
	// signals and the time, goes last.
	Messages []Message `json:"messages"`
	// Schema is the op's output schema: output_config.format.
	Schema json.RawMessage `json:"schema"`
	// Tools are ask's read-only tools, sent strict with tool_choice auto.
	Tools []Tool `json:"tools,omitempty"`
}

// Roles of a Message.
const (
	User      = "user"
	Assistant = "assistant"
)

// A Message is one turn: the user's text or tool results, or the assistant's
// tool calls.
//
// An assistant turn that came from a Response carries its Content, which a
// client sends back as it is, in place of Text and ToolUses: the model's
// thinking blocks must go back unchanged in a tool loop (F10).
type Message struct {
	Role        string          `json:"role"`
	Text        string          `json:"text,omitempty"`
	ToolUses    []ToolUse       `json:"tool_uses,omitempty"`
	ToolResults []ToolResult    `json:"tool_results,omitempty"`
	Content     json.RawMessage `json:"content,omitempty"`
}

// A Tool is how a tool is offered to the model.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema"` // its input's JSON schema
}

// A ToolUse is the model calling a tool.
type ToolUse struct {
	ID    string          `json:"id"`
	Name  string          `json:"name"`
	Input json.RawMessage `json:"input"`
}

// A ToolResult answers one ToolUse.
type ToolResult struct {
	ToolUseID string `json:"tool_use_id"`
	Content   string `json:"content"`
	IsError   bool   `json:"is_error,omitempty"`
}

// Stop reasons.
const (
	StopEndTurn   = "end_turn"
	StopToolUse   = "tool_use"
	StopRefusal   = "refusal"
	StopMaxTokens = "max_tokens"
)

// A Response is the model's answer to one call.
type Response struct {
	// StopReason is end_turn, tool_use, refusal or max_tokens. A refusal is a
	// guard failure (R8.3).
	StopReason string
	// Output is the structured output, at end_turn: JSON in the op's schema,
	// not yet checked.
	Output json.RawMessage
	// ToolUses are the model's calls, at tool_use.
	ToolUses []ToolUse
	// Content is the response's content blocks as the API sent them, opaque:
	// thinking, text and tool_use alike. An op's next turn sends it back in
	// its assistant Message (F10). A fake may leave it nil.
	Content json.RawMessage
	Usage   Usage
}

// Usage is what a call cost, in tokens; the ledger prices it (D10).
type Usage struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
}

// The classes of a failed call, after the client's own retries. Errors from
// a Client wrap one of these.
var (
	ErrRateLimited = errors.New("llm: rate limited") // 429
	ErrOverloaded  = errors.New("llm: overloaded")   // 529
	ErrBadRequest  = errors.New("llm: bad request")  // 400: never retried
	ErrUnavailable = errors.New("llm: unavailable")  // anything else: 5xx, a timeout, the network
	// ErrNetwork is the network failing before the API answered, such as a
	// refused connection: one kind of ErrUnavailable, which errors.Is still
	// finds, that a brief tries again later (R6.6, ADR 0020's decision 8).
	ErrNetwork = fmt.Errorf("%w: the network", ErrUnavailable)
)
