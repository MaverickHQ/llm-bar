package main

import (
	"fmt"
	"maps"
	"slices"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// pipelineApp is the pipeline's part of the app: its processors, made from
// reg, and its policy, windows and ceilings, as config.Load gave them typed
// and checked (the review's architecture item 3).
func pipelineApp(a config.App, reg *kit.Registry) (pipeline.App, error) {
	pa := pipeline.App{
		Registry:        reg,
		Expire:          maps.Clone(a.Expire),
		Policy:          map[kit.Class][]string{},
		Windows:         maps.Clone(a.Profile.Windows),
		Location:        a.Profile.Location,
		QuietHours:      a.Profile.QuietHours,
		Ceilings:        maps.Clone(a.Ceilings),
		MaxTonesPerHour: a.MaxTonesPerHour,
		Ops:             map[string]pipeline.Op{},
		LLM:             map[string]pipeline.SourceLLM{},
	}
	for _, s := range a.Sources {
		triage, _ := s.Params["triage"].(bool)
		pa.LLM[s.Name] = pipeline.SourceLLM{Deny: s.LLM != kit.LLMAllow, Triage: triage}
	}
	for class, exprs := range a.Policy {
		pa.Policy[class] = slices.Clone(exprs)
	}
	for _, p := range a.Processors {
		newProc, ok := reg.Processor(p.Use)
		if !ok {
			return pa, fmt.Errorf("processors: unknown %q", p.Use)
		}
		proc, err := newProc(p.Params)
		if err != nil {
			return pa, fmt.Errorf("processors: %s: %w", p.Use, err)
		}
		from, _ := p.Params.String("from")
		pa.Processors = append(pa.Processors, pipeline.Processor{From: from, Processor: proc})
	}
	return pa, nil
}

// setupOf is the setup every pager gets after its hello (R9.2): the app's
// [surface], and its credits: the app's own line ([app] credit), the credits
// of the packs the app's sources come from, in pack order (D13, R9.10), and
// the app's disclaimer ([app] disclaimer; phase 2's R14.2, checkpoint 11.2's
// F11).
func setupOf(a config.App, reg *kit.Registry) (protocol.Setup, error) {
	m := protocol.Setup{Screens: slices.Clone(a.Surface.Screens), Buttons: maps.Clone(a.Surface.Buttons)}
	if m.Screens == nil {
		return m, fmt.Errorf("surface: screens: missing")
	}
	if o := a.Surface.Offline; o != nil {
		off := protocol.Offline(*o)
		m.Offline = &off
	}
	// The look, by [surface] display = "${profile.display}" (phase 2's
	// R6.4, design §The profile, after the page). check has refused a theme
	// it doesn't know and a level outside 0–100.
	if disp := a.Surface.Display; disp != nil {
		m.Display = &protocol.Display{Theme: disp.Theme, Bright: disp.Bright, Dim: disp.Dim}
	}
	packs := map[string]bool{}
	for _, src := range a.Sources {
		packs[packOf(src.Pack)] = true
	}
	m.Credits = []string{}
	if a.Credit != "" {
		m.Credits = append(m.Credits, a.Credit)
	}
	for _, pack := range slices.Sorted(maps.Keys(packs)) {
		if c, ok := reg.Credit(pack); ok {
			m.Credits = append(m.Credits, c)
		}
	}
	if a.Disclaimer != "" {
		m.Credits = append(m.Credits, a.Disclaimer)
	}
	return m, nil
}
