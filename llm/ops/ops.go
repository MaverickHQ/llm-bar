// Package ops holds what the three ops (triage, brief and ask) share: the
// owner's profile as the ops see it, and the fallback an op gives when its
// output can't be used and the template stands in (design D2, R8).
package ops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/MaverickHQ/llm-bar/kit/llm"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
	"github.com/MaverickHQ/llm-bar/llm/guard"
	"github.com/MaverickHQ/llm-bar/llm/ledger"
)

// A Profile is what the ops know of the owner (R5.1): their timezone, their
// lines, their stop and direction, and their windows by name.
type Profile struct {
	// Timezone is an IANA name, such as Europe/London.
	Timezone  string
	Lines     []string
	Stop      string
	Direction string
	// Windows are the profile's named periods, such as "commute", each as
	// the config writes it: "Mon-Fri 07:30-09:00".
	Windows map[string]string
}

// String is the profile as the ops' stable prefix gives it (D5): the same
// profile always gives the same bytes, so the API's prompt cache holds.
func (p Profile) String() string {
	var b strings.Builder
	b.WriteString("The owner's profile:\n")
	fmt.Fprintf(&b, "- timezone: %s\n", oneLine(p.Timezone))
	fmt.Fprintf(&b, "- lines: %s\n", oneLine(strings.Join(p.Lines, ", ")))
	fmt.Fprintf(&b, "- stop: %s\n", oneLine(p.Stop))
	fmt.Fprintf(&b, "- direction: %s\n", oneLine(p.Direction))
	for _, name := range slices.Sorted(maps.Keys(p.Windows)) {
		fmt.Fprintf(&b, "- window %s: %s\n", oneLine(name), oneLine(p.Windows[name]))
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// controls is a run of control characters, such as a line break, with the
// spaces around it.
var controls = regexp.MustCompile(`\s*\p{Cc}[\s\p{Cc}]*`)

// oneLine is s with each run of control characters, and the spaces around
// it, made one space: a value can't start a line of the prompt of its own,
// where it would read as the owner's words (R13.6).
func oneLine(s string) string {
	return strings.TrimSpace(controls.ReplaceAllString(s, " "))
}

// System is an op's stable prefix in D5's order: the op's own prompt, the
// pack's instructions, then the profile. Instructions of "" are left out,
// since the API refuses an empty text block.
func System(prompt, instructions string, p Profile) []string {
	system := []string{prompt}
	if instructions != "" {
		system = append(system, instructions)
	}
	return append(system, p.String())
}

// LineChars is how many characters a line may have (ADR 0017's decision 1,
// ADR 0018's decision 3): the surface's first line's caps, or with no caps,
// or caps over it, the protocol's most. When the caps have advances, it's
// how many characters of typical text fill the first line's width (ADR
// 0020's decision 1): ⌊width_px × 63 / the sum of the advances of a–z,
// A–Z, 0–9 and the space⌋, 48 on the board.
func LineChars(caps protocol.Caps) int {
	if len(caps.Advances) == protocol.NAdvances && len(caps.WidthPx) > 0 {
		if sum := guard.Width(typical, caps.Advances); sum > 0 {
			return min(caps.WidthPx[0]*len(typical)/sum, protocol.MaxLineLen)
		}
	}
	if chars := caps.Chars; len(chars) > 0 && chars[0] > 0 {
		return min(chars[0], protocol.MaxLineLen)
	}
	return protocol.MaxLineLen
}

// typical is the 63 characters whose mean advance LineChars takes as a
// character's width.
const typical = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789 "

// lineMargin is how many characters under LineChars an op's prompt asks
// for (ADR 0018's decision 3 revised), so a line the model writes slightly
// long still fits.
const lineMargin = 4

// LineBudget is the line's length an op's prompt asks for: LineChars less
// a margin: 44 on the board's width (48 less 4), 34 on caps of 38 characters
// only, and 124 with no caps. Fits enforces
// LineChars itself.
func LineBudget(caps protocol.Caps) int {
	return LineChars(caps) - lineMargin
}

// LinePattern is the keyword a line's string schema gains in an op's
// request, after a comma (ADR 0018's decision 3 revised): printable ASCII,
// all the board's fonts draw, with no length bound. The API decodes to it,
// so it sends only characters the bar can draw. A bounded repetition
// ({1,N}) won't compile in an array's items, and cut triage's lines
// mid-word (17.3's third run), so the length is the prompt's to ask for
// and Fits's to enforce. An op's guards check its answer against the
// schema without it, and Fits checks printable ASCII locally too.
const LinePattern = `,"pattern":"^[ -~]+$"`

// Decode checks the model's answer against the refusal guard, then the
// schema guard (R8.3), then that it holds no control character (F25), and
// decodes its output into v. It gives the fallback
// of the first guard that fails, or nil.
func Decode(resp llm.Response, schema string, v any) *Fallback {
	if err := guard.Answered(resp); err != nil {
		return &Fallback{Reason: ReasonRefusal, Err: err}
	}
	if err := guard.Valid(json.RawMessage(schema), resp.Output); err != nil {
		return &Fallback{Reason: ReasonSchema, Err: err}
	}
	if err := guard.Printable(resp.Output); err != nil {
		return &Fallback{Reason: ReasonControl, Err: err, Rejected: resp.Output}
	}
	if err := json.Unmarshal(resp.Output, v); err != nil {
		return &Fallback{Reason: ReasonSchema, Err: err}
	}
	return nil
}

// Do makes one call on client, and gives up when ctx is done even if the
// client hasn't answered, so an op falls back on time (R6.3, R8.3). A call
// given up on finishes in the background, and its answer is dropped.
func Do(ctx context.Context, client llm.Client, req llm.Request) (llm.Response, error) {
	type answer struct {
		resp llm.Response
		err  error
	}
	ch := make(chan answer, 1)
	go func() {
		resp, err := client.Do(ctx, req)
		ch <- answer{resp, err}
	}()
	select {
	case a := <-ch:
		return a.resp, a.err
	case <-ctx.Done():
		return llm.Response{}, fmt.Errorf("%s: no answer in time: %w", req.Op, ctx.Err())
	}
}

// Allowed asks led whether op may call the model now (R8.4), and gives the
// fallback if it may not. It's the one place an op is refused before its
// call: at the daily cap, past its hour, and with No AI (phase 3's D43).
func Allowed(led *ledger.Ledger, op string) *Fallback {
	switch err := led.Allow(op); {
	case err == nil:
		return nil
	case errors.Is(err, ledger.ErrHourly):
		return &Fallback{Reason: ReasonHourly, Err: err}
	case errors.Is(err, ledger.ErrOff):
		return &Fallback{Reason: ReasonOff, Err: err}
	default:
		return &Fallback{Reason: ReasonBudget, Err: err}
	}
}

// A Fallback is why an op's output can't be used, so the caller uses its
// template instead (R8). An op gives either its output or a Fallback.
type Fallback struct {
	// Reason is the guard that failed, or what stopped the call.
	Reason Reason
	// Err is the detail.
	Err error
	// Rejected is the output a guard rejected, for the log (R7.3); nil when
	// there was none.
	Rejected json.RawMessage
}

// A Reason is why an op fell back.
type Reason string

// Reasons.
const (
	ReasonError     Reason = "error"     // the client's call failed
	ReasonGrounding Reason = "grounding" // a number or a time isn't in the facts (R8.1)
	ReasonFit       Reason = "fit"       // a line is longer than the surface's caps (R8.2)
	ReasonSchema    Reason = "schema"    // the output isn't in the op's schema (R8.3)
	ReasonRefusal   Reason = "refusal"   // the model refused: stop_reason refusal (R8.3)
	ReasonControl   Reason = "control"   // the output holds a control character (F25)
	ReasonTools     Reason = "tools"     // ask wanted more than its 4 tool calls (R7.1)
	ReasonBudget    Reason = "budget"    // the day's spend is at budget.daily_usd (R8.4)
	ReasonHourly    Reason = "hourly"    // the op made ops.<op>.per_hour calls in the past hour (R8.5)
	ReasonOff       Reason = "off"       // the op calls no provider: No AI (phase 3's D43)
)

func (f *Fallback) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "fallback: %s", f.Reason)
	if f.Err != nil {
		fmt.Fprintf(&b, ": %v", f.Err)
	}
	return b.String()
}

func (f *Fallback) Unwrap() error { return f.Err }

// ByGuard is whether a guard rejected the model's answer (refusal, schema,
// grounding, fit), as against the call not being made or failing. Only
// such a fallback is a result worth caching.
func (f *Fallback) ByGuard() bool {
	switch f.Reason {
	case ReasonRefusal, ReasonSchema, ReasonGrounding, ReasonFit, ReasonControl:
		return true
	}
	return false
}
