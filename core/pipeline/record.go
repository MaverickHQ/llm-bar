package pipeline

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// record is one line of a recording: an event and the clock's time when it
// was fed.
type record struct {
	At time.Time `json:"at"`
	Event
}

// Record makes p write every event it's fed to w, from now on: one JSON line
// each, with the clock's time (R11.1). Replay feeds a recording back.
//
// The recording holds what the events hold, text included. Redacting
// private sources' text (R11.6) is the caller's, before the events are fed
// or in w.
func (p *Pipeline) Record(w io.Writer) {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	p.rec = enc
}

// record writes e to the recording, if there is one.
func (p *Pipeline) record(e Event) error {
	if p.rec == nil {
		return nil
	}
	if err := p.rec.Encode(record{At: p.clock.Now(), Event: e}); err != nil {
		return fmt.Errorf("pipeline: recording: %w", err)
	}
	return nil
}

// replayClock reads each recorded event's time.
type replayClock struct{ now time.Time }

func (c *replayClock) Now() time.Time { return c.now }

// Replay feeds the events recorded in r, in order, to a new pipeline for app,
// whose ops hold their clients, on a clock that reads each event's recorded
// time. It writes
// the card stream to w as WriteStream does (R4.7).
//
// app must be fresh, as processors may keep state: two replays of one
// recording, each with its own app and the same fake LLM, write the same
// bytes.
func Replay(ctx context.Context, r io.Reader, app App, w io.Writer) error {
	clk := &replayClock{}
	p, err := New(app, clk)
	if err != nil {
		return err
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, 1<<20)
	for n := 1; sc.Scan(); n++ {
		var rec record
		if err := UnmarshalRecord(sc.Bytes(), &rec); err != nil {
			return fmt.Errorf("pipeline: replay: line %d: %w", n, err)
		}
		SourceTypes(&rec.Event)
		clk.now = rec.At
		outs, err := p.Feed(ctx, rec.Event)
		if err != nil {
			return fmt.Errorf("pipeline: replay: line %d: %w", n, err)
		}
		if err := WriteStream(w, outs); err != nil {
			return err
		}
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("pipeline: replay: %w", err)
	}
	return nil
}

// UnmarshalRecord decodes one line of a recording into v, keeping JSON's
// numbers as json.Number, for SourceTypes.
func UnmarshalRecord(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	return dec.Decode(v)
}

// SourceTypes gives e's signal's facts, decoded by UnmarshalRecord, the
// types the live sources gave them, at every depth (R4.7, ADR 0020, task
// 17.4j): an integral number as int64, another as float64, and a list of
// strings as []string, so a processor or template reads a replay as it read
// the live run.
func SourceTypes(e *Event) {
	if e.Signal != nil {
		for k, v := range e.Signal.Facts {
			e.Signal.Facts[k] = sourceType(v)
		}
	}
}

func sourceType(v any) any {
	switch v := v.(type) {
	case json.Number:
		if i, err := v.Int64(); err == nil && !strings.ContainsAny(v.String(), ".eE") {
			return i
		}
		f, _ := v.Float64()
		return f
	case []any:
		strs := make([]string, 0, len(v))
		for i, e := range v {
			v[i] = sourceType(e)
			if s, ok := v[i].(string); ok {
				strs = append(strs, s)
			}
		}
		if len(v) > 0 && len(strs) == len(v) {
			return strs
		}
		return v
	case map[string]any:
		for k, e := range v {
			v[k] = sourceType(e)
		}
		return v
	}
	return v
}

// WriteStream writes outs to w as the lines the pager would get: a card or a
// clear message of the protocol (design §Protocol), one per line. A card
// below show is left out, as serve logs it and never sends it (R5.3).
func WriteStream(w io.Writer, outs []Out) error {
	for _, o := range outs {
		if o.Card != nil && o.Card.Class < kit.Show {
			continue
		}
		var m protocol.Message = protocol.Clear{ID: o.Clear}
		if o.Card != nil {
			m = protocol.CardMsg{Card: o.Card.Wire()}
		}
		line, err := protocol.Encode(m)
		if err != nil {
			return fmt.Errorf("pipeline: card stream: %w", err)
		}
		if _, err := w.Write(append(line, '\n')); err != nil {
			return fmt.Errorf("pipeline: card stream: %w", err)
		}
	}
	return nil
}
