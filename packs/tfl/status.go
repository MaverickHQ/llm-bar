package tfl

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// status is the tfl.status poll source: the status of the profile's lines,
// none or more.
type status struct {
	base, key string
	lines     []string
}

// minStatusEvery is how often, at most, the status source fetches (phase
// 2's R4.4).
const minStatusEvery = time.Minute

func newStatus(p kit.Params, secrets map[string]string) (kit.Poll, error) {
	// No lines is a choice, the setup page's "None, thanks" for tube lines:
	// the source then fetches nothing.
	lines, err := p.Strings("lines")
	if err != nil {
		return nil, err
	}
	if len(lines) > 0 {
		if lines, err = lineIDs(p); err != nil {
			return nil, err
		}
	}
	// The runtime fetches every `every`, or every 30 s without one, and a
	// response can only make it wait longer (R2.4). So R4.4 holds only with
	// an `every` of a minute or more.
	every, err := p.Duration("every")
	if err != nil {
		return nil, err
	}
	if every < minStatusEvery {
		return nil, &kit.FieldError{Field: "every", Err: fmt.Errorf("want %v or more: TfL's line status is fetched at most once a minute: %v", minStatusEvery, every)}
	}
	base, err := baseURL(p)
	if err != nil {
		return nil, err
	}
	return &status{base: base, key: appKey(secrets), lines: lines}, nil
}

// Request asks for the lines' status, or is kit.ErrNoFetch with no lines.
func (s *status) Request(ctx context.Context) (*http.Request, error) {
	if len(s.lines) == 0 {
		return nil, kit.ErrNoFetch
	}
	return http.NewRequestWithContext(ctx, http.MethodGet, keyed(s.base+"/Line/"+linePath(s.lines)+"/Status", s.key), nil)
}

// A lineStatusJSON is one of a line's statuses in /Line/{ids}/Status: the
// fields the pack uses.
type lineStatusJSON struct {
	Severity    int64  `json:"statusSeverity"`
	Description string `json:"statusSeverityDescription"`
	Reason      string `json:"reason"`
	Validity    []struct {
		From time.Time `json:"fromDate"`
		To   time.Time `json:"toDate"`
	} `json:"validityPeriods"`
}

// goodService is TfL's severity for Good Service: every other status is a
// disruption of some kind.
const goodService = 10

// inForce is whether st is in force at at, and until when: it has no
// validity period, as a Good Service has none, and holds until the next
// poll says otherwise (the zero time); or at is in one of them, and it
// holds until that period's end (F30). TfL's isNow is left alone: it's true
// at TfL's own clock, not at the fetch.
func (st lineStatusJSON) inForce(at time.Time) (bool, time.Time) {
	if len(st.Validity) == 0 {
		return true, time.Time{}
	}
	for _, v := range st.Validity {
		if !at.Before(v.From) && at.Before(v.To) {
			return true, v.To
		}
	}
	return false, time.Time{}
}

// current is a line's status at at (phase 2's R4.1), and when it ends (the
// zero time for none): of those in force, the first that isn't Good
// Service, in TfL's order, or else the first. It's false when none is in
// force.
func current(statuses []lineStatusJSON, at time.Time) (lineStatusJSON, time.Time, bool) {
	first := -1
	var firstEnds time.Time
	for i, st := range statuses {
		ok, ends := st.inForce(at)
		if !ok {
			continue
		}
		if st.Severity != goodService {
			return st, ends, true
		}
		if first < 0 {
			first, firstEnds = i, ends
		}
	}
	if first < 0 {
		return lineStatusJSON{}, time.Time{}, false
	}
	return statuses[first], firstEnds, true
}

// Decode gives a signal for each line with a status in force at at (its
// current status), keyed tfl:status:<line>: the line, TfL's name for it,
// the status and its severity, and the line's place in the source's lines
// (order, the profile's order; TfL answers in its own), as facts; and TfL's
// reason as the untrusted text. A status with validity periods holds only
// within one, and its signal expires at that period's end (F30); one with
// none holds until the next poll says otherwise. A line with no status in
// force gives none.
func (s *status) Decode(body []byte, at time.Time) ([]kit.Signal, error) {
	var lines []struct {
		ID       string           `json:"id"`
		Name     string           `json:"name"`
		Statuses []lineStatusJSON `json:"lineStatuses"`
	}
	if err := json.Unmarshal(body, &lines); err != nil {
		return nil, fmt.Errorf("tfl.status: %w", err)
	}
	var sigs []kit.Signal
	for _, l := range lines {
		st, expires, ok := current(l.Statuses, at)
		if l.ID == "" || !ok {
			continue
		}
		order := slices.Index(s.lines, l.ID)
		if order < 0 {
			order = len(s.lines)
		}
		sigs = append(sigs, kit.Signal{
			Kind: "tfl.status", Key: "tfl:status:" + l.ID, At: at, Expires: expires, Sensitivity: kit.Public,
			Facts: map[string]any{
				"line": l.ID, "name": l.Name, "status": st.Description, "severity": st.Severity,
				"order": int64(order),
			},
			Text: st.Reason,
		})
	}
	return sigs, nil
}
