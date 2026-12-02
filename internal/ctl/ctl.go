// Package ctl is the control socket between the CLI and a running serve
// (design D12, R11.5): ~/.local/state/llm-bar/ctl.sock, in a 0700
// directory, with one NDJSON request and one reply per connection.
//
// This file holds the request and reply types, which notify, ask, status and
// serve share, and in phase 2 on, off and setup. The server and client are
// lane sources' (task 8.4).
package ctl

import "time"

// Request types.
const (
	TypeNotify = "notify"
	TypeAsk    = "ask"
	TypeStatus = "status"
	// Phase 2: sessions (R1.2, used by llm-bar on and off, and the setup
	// page, R12.10), and reloading the profile after the page saves it
	// (R12.9, design D32).
	TypeOn     = "on"
	TypeOff    = "off"
	TypeReload = "reload"
	// Phase 3: the demo morning on the bar (R15, design D54), used by
	// llm-bar demo. Request.Demo says what to do.
	TypeDemo = "demo"
)

// The demo's actions, in Request.Demo.
const (
	DemoStart = "start" // put the demo morning on the bar
	DemoEnd   = "end"   // give the bar back to the app
)

// A Request is the one line a client sends. T is notify, ask, status, on,
// off, reload or demo.
type Request struct {
	T string `json:"t"`
	// notify: one signal for a push source (R2.5).
	Source string `json:"source,omitempty"`
	Key    string `json:"key,omitempty"`
	Text   string `json:"text,omitempty"`
	// ask: the owner's question (R7.1).
	Question string `json:"question,omitempty"`
	// on: the session's length, in Go's duration syntax as [session] writes
	// it ("90m", "1h"). Empty means the app's session.default; serve refuses
	// one over session.max (phase 2's R1.2).
	For string `json:"for,omitempty"`
	// demo: DemoStart or DemoEnd (R15). Tour, with DemoStart, steps through
	// the screens until a tap (R15.2).
	Demo string `json:"demo,omitempty"`
	Tour bool   `json:"tour,omitempty"`
}

// A Reply is the one line serve sends back. When OK is false, Error says why.
type Reply struct {
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	// Problems are reload's: what check found in the profile it refused,
	// each as check prints it (phase 2's R12.9).
	Problems []string `json:"problems,omitempty"`
	// Lines is ask's answer.
	Lines []string `json:"lines,omitempty"`
	// Status is status's report.
	Status *Status `json:"status,omitempty"`
}

// LLM states in Status.
const (
	LLMOK           = "ok"
	LLMPausedBudget = "paused-budget"
)

// Status is serve's health (R2.6, R8.4, N5, design §Operations).
type Status struct {
	Sources []SourceStatus `json:"sources"`
	// LLM is ok, or paused-budget once the day's spend reaches the cap.
	LLM     string         `json:"llm"`
	Devices []DeviceStatus `json:"devices"`
	Spend   []OpSpend      `json:"spend"`
	// SnoozedUntil is when the owner's snooze ends, in the profile's
	// timezone, while one is in force (R4.9); nil otherwise.
	SnoozedUntil *time.Time `json:"snoozed_until,omitempty"`
	// Session is the app's session (phase 2's R1.2), nil for an app with
	// no [session], which is always on.
	Session *SessionStatus `json:"session,omitempty"`
	// Reload is the latest reload's outcome (phase 2's R12.9), nil until
	// one is asked for.
	Reload *ReloadStatus `json:"reload,omitempty"`
	// Demo is whether the demo has the bar (phase 3's R15): llm-bar demo
	// waits while it does.
	Demo bool `json:"demo,omitempty"`
	// NeedsOwner are the providers the app's ops name whose terms the
	// profile hasn't accepted (phase 3's R7.5, ADR 0014's decision 17):
	// they get no call, and their ops use their templates, until the owner
	// accepts them. Always a list, empty for none.
	NeedsOwner []string `json:"needs_owner"`
}

// ReloadStatus is the latest reload: when it was asked for, whether serve
// runs the profile it read, and if not, why it kept the running config.
type ReloadStatus struct {
	OK       bool      `json:"ok"`
	At       time.Time `json:"at"`
	Problems []string  `json:"problems,omitempty"`
}

// SessionStatus is the app's session: whether one is running and, while it
// is, when it started and when it ends.
type SessionStatus struct {
	On      bool       `json:"on"`
	Started *time.Time `json:"started,omitempty"`
	Ends    *time.Time `json:"ends,omitempty"`
}

// SourceStatus is one source's health. LastSuccess is zero if it has never
// succeeded. Error is why its latest fetch failed, "" when OK (F27).
type SourceStatus struct {
	Name        string    `json:"name"`
	OK          bool      `json:"ok"`
	AgeS        int64     `json:"age_s"` // seconds since LastSuccess
	LastSuccess time.Time `json:"last_success"`
	Error       string    `json:"error,omitempty"`
	// Stale is whether its last success is older than twice its interval
	// (R2.6, ADR 0020's decision 9).
	Stale bool `json:"stale"`
}

// DeviceStatus is one paired device.
type DeviceStatus struct {
	Name      string `json:"name"`
	Connected bool   `json:"connected"`
	// FW is its firmware's version, from its hello, while it's connected
	// (phase 3's 1.6: doctor's firmware check and the page's Flash station).
	FW string `json:"fw,omitempty"`
	// BoardSent is when serve first sent it a board card since it linked,
	// nil until then (phase 3's 1.6: the page's First board, R9.1).
	BoardSent *time.Time `json:"board_sent,omitempty"`
}

// OpSpend is one op's use of the LLM today.
type OpSpend struct {
	Op           string  `json:"op"`
	Calls        int     `json:"calls"`
	InputTokens  int64   `json:"input_tokens"`
	OutputTokens int64   `json:"output_tokens"`
	USD          float64 `json:"usd"`
}
