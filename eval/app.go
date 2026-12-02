package eval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/llm/ledger"
)

// FromApp is how the app at path runs op: the model and effort of its
// [ops.<op>], its [prices] (D10) and its profile's timezone, on the board
// (BoardCaps). The app is
// checked first, by the config loader with the packs in reg, and any problem
// it has is an error, one file:line: field: problem line each. The Config it
// gives has no Client.
func FromApp(path, op string, reg *kit.Registry) (Config, error) {
	a, problems := config.Load(path, "", "", config.WithRegistry(reg))
	if len(problems) > 0 {
		errs := make([]error, len(problems))
		for i, p := range problems {
			errs[i] = errors.New(p.String())
		}
		return Config{}, errors.Join(errs...)
	}
	i := slices.IndexFunc(a.Ops, func(o config.Op) bool { return o.Name == op })
	if i < 0 {
		return Config{}, fmt.Errorf("%s: no [ops.%s]", path, op)
	}
	var cfg Config
	p := a.Ops[i].Params
	var err error
	if cfg.Model, err = p.String("model"); err != nil {
		return Config{}, fmt.Errorf("%s: ops.%s.%w", path, op, err)
	}
	if p.Has("effort") {
		if cfg.Effort, err = p.String("effort"); err != nil {
			return Config{}, fmt.Errorf("%s: ops.%s.%w", path, op, err)
		}
	}
	cfg.Timezone = a.Profile.Timezone
	cfg.Caps = BoardCaps.Clone()
	cfg.Prices = map[string]ledger.Price{}
	for model, p := range a.Prices {
		cfg.Prices[model] = ledger.Price(p)
	}
	if op == "triage" {
		if cfg.Input, err = triageInput(a, reg); err != nil {
			return Config{}, fmt.Errorf("%s: %w", path, err)
		}
	}
	return cfg, nil
}

// triageInput is how serve would give triage a case: its notice, as its
// source's API gave it (Case.Raw, with the case's text as its description;
// or else only that text), decoded by the app's source with triage = true,
// queried for the case's lines (and no tube lines: phase 2's R4.2), and
// made a candidate for triage by that source's processors (F18).
func triageInput(a config.App, reg *kit.Registry) (func(context.Context, Case, time.Time) (map[string]any, string, error), error) {
	i := slices.IndexFunc(a.Sources, func(s config.Source) bool { on, _ := s.Params["triage"].(bool); return on })
	if i < 0 {
		return nil, errors.New("no source has triage = true")
	}
	src := a.Sources[i]
	def, ok := reg.Source(src.Pack)
	if !ok || def.Poll == nil {
		return nil, fmt.Errorf("sources.%s: %q isn't a poll source in the packs", src.Name, src.Pack)
	}
	var procs []kit.Processor
	for _, p := range a.Processors {
		if from, _ := p.Params.String("from"); from != src.Name {
			continue
		}
		f, ok := reg.Processor(p.Use)
		if !ok {
			return nil, fmt.Errorf("processor %q isn't in the packs", p.Use)
		}
		proc, err := f(p.Params)
		if err != nil {
			return nil, fmt.Errorf("processor %s: %w", p.Use, err)
		}
		procs = append(procs, proc)
	}
	return func(ctx context.Context, c Case, at time.Time) (map[string]any, string, error) {
		item := map[string]any{}
		if len(c.Raw) > 0 {
			if err := json.Unmarshal(c.Raw, &item); err != nil {
				return nil, "", err
			}
		}
		item["description"] = c.Text
		body, err := json.Marshal([]any{item})
		if err != nil {
			return nil, "", err
		}
		params := maps.Clone(src.Params)
		lines := make([]any, len(c.Profile.Lines))
		for i, l := range c.Profile.Lines {
			lines[i] = l
		}
		params["lines"] = lines
		// The case's profile has its lines and no tube lines: the app's
		// example tube lines and station (phase 2's R4.2) aren't the case's.
		delete(params, "tube_lines")
		delete(params, "tube_station")
		poll, err := def.Poll(params, nil)
		if err != nil {
			return nil, "", err
		}
		sigs, err := poll.Decode(body, at)
		if err != nil {
			return nil, "", err
		}
		if len(sigs) != 1 {
			return nil, "", fmt.Errorf("the notice decoded to %d signals; want 1", len(sigs))
		}
		sig := sigs[0]
		sig.Source = src.Name
		for _, p := range procs {
			_, cands, err := p.Process(ctx, sig, nil)
			if err != nil {
				return nil, "", err
			}
			for _, cd := range cands {
				if cd.Op == "triage" {
					return cd.Facts, cd.Text, nil
				}
			}
		}
		return nil, "", fmt.Errorf("no processor of sources.%s proposed the notice for triage", src.Name)
	}, nil
}
