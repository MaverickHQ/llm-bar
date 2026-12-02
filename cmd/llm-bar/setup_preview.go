package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/internal/setup"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// The setup page's preview (phase 2's R12.2, D33): the cards the packs
// would send for a profile on a sample morning, built as serve builds them.

// previewOf is the preview of the app at app with the secrets file at
// secrets: serve's own assembly of the app, the profile and the binary's
// packs (config.Load, pipelineApp and setupOf), fed a sample morning's
// arrivals. It calls no LLM and fetches nothing, so it has no ops, and no
// session: the preview shows the board as a session would.
func previewOf(app, secrets string) setup.PreviewFunc {
	return func(ctx context.Context, profile string) (setup.Preview, error) {
		reg := registry()
		a, problems := config.Load(app, profile, secrets, config.WithRegistry(reg))
		if len(problems) > 0 {
			return setup.Preview{}, problemsError{fmt.Sprint(problems[0])}
		}
		pa, err := pipelineApp(a, reg)
		if err != nil {
			return setup.Preview{}, err
		}
		st, err := setupOf(a, reg)
		if err != nil {
			return setup.Preview{}, err
		}
		at := sampleMorning(pa.Location)
		p, err := pipeline.New(pa, previewClock(at))
		if err != nil {
			return setup.Preview{}, err
		}
		var cards previewCards
		for _, src := range a.Sources {
			body := sampleBody(src, a.Profile.Places, at)
			if body == nil {
				continue
			}
			def, ok := reg.Source(src.Pack)
			if !ok || def.Poll == nil {
				continue
			}
			poll, err := def.Poll(src.Params, a.Secrets[packOf(src.Pack)])
			if err != nil {
				return setup.Preview{}, fmt.Errorf("sources.%s: %w", src.Name, err)
			}
			sigs, err := poll.Decode(body, at)
			if err != nil {
				return setup.Preview{}, fmt.Errorf("sources.%s: the sample morning: %w", src.Name, err)
			}
			for _, sig := range sigs {
				sig.Source = src.Name // as the poll runtime does
				outs, err := p.Feed(ctx, pipeline.Event{Signal: &sig})
				if err != nil {
					return setup.Preview{}, err
				}
				cards.take(outs)
			}
		}
		return setup.Preview{Setup: st, Cards: cards.wire(), At: at.Unix()}, nil
	}
}

// sampleMorning is the preview's time: 08:00 on a Tuesday, in the
// profile's timezone.
func sampleMorning(loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	return time.Date(2026, time.November, 3, 8, 0, 0, 0, loc)
}

// A previewClock stays at the sample morning.
type previewClock time.Time

func (c previewClock) Now() time.Time { return time.Time(c) }

// sampleBody is TfL's answer for src on the sample morning, as the pack's
// own decoder reads it, or nil for a source with no sample. A tfl.arrivals
// source gets, at each place's stop, two buses of each of its routes: the
// first due 4 minutes after the walk, and 4 minutes later for each route
// after the first and 2 for each place after the first; the second 10
// minutes after the first. Each is bound for the place's direction.
func sampleBody(src config.Source, places []config.Place, at time.Time) []byte {
	if src.Pack != "tfl.arrivals" {
		return nil
	}
	type prediction struct {
		VehicleID       string `json:"vehicleId"`
		NaptanID        string `json:"naptanId"`
		LineName        string `json:"lineName"`
		DestinationName string `json:"destinationName"`
		ExpectedArrival string `json:"expectedArrival"`
		TimeToStation   int64  `json:"timeToStation"`
	}
	ps := []prediction{}
	for i, pl := range places {
		towards := strings.TrimPrefix(pl.Direction, "towards ")
		for j, route := range pl.Routes {
			first := pl.Walk.Truncate(time.Minute) + time.Duration(4+4*j+2*i)*time.Minute
			for k, due := range []time.Duration{first, first + 10*time.Minute} {
				ps = append(ps, prediction{
					VehicleID:       fmt.Sprintf("sample-%d-%d-%d", i, j, k),
					NaptanID:        pl.Stop,
					LineName:        route,
					DestinationName: towards,
					ExpectedArrival: at.Add(due).UTC().Format(time.RFC3339),
					TimeToStation:   int64(due / time.Second),
				})
			}
		}
	}
	b, _ := json.Marshal(ps)
	return b
}

// previewCards are the cards a pipeline has sent and not cleared, in the
// order each was first sent.
type previewCards []kit.Card

// take applies outs, a pipeline's output, to c.
func (c *previewCards) take(outs []pipeline.Out) {
	for _, o := range outs {
		at := -1
		for i, cd := range *c {
			if o.Card != nil && cd.ID == o.Card.ID || o.Clear != "" && cd.ID == o.Clear {
				at = i
			}
		}
		switch {
		case o.Card != nil && at >= 0:
			(*c)[at] = *o.Card
		case o.Card != nil:
			*c = append(*c, *o.Card)
		case at >= 0:
			*c = append((*c)[:at], (*c)[at+1:]...)
		}
	}
}

// wire is c as the protocol carries it, as serve sends each card.
func (c previewCards) wire() []protocol.Card {
	out := make([]protocol.Card, 0, len(c))
	for _, cd := range c {
		out = append(out, cd.Wire()) // the one function serve and replay use
	}
	return out
}
