package main

import (
	"github.com/MaverickHQ/llm-bar/core/proc"
	"github.com/MaverickHQ/llm-bar/packs/agents"
	"github.com/MaverickHQ/llm-bar/packs/tfl"
	"github.com/MaverickHQ/llm-bar/packs/weather"
)

// The packs this binary has, and the core's processors (design D3). Each is
// registered here once: a name registered twice panics. A new pack adds its
// Register here (plugin/skills/llm-bar/SKILL.md).
//
// The kit's session controls, packs/session (phase 2's R3, R3.5), are the
// binary's too, for every app with a [session]. They name no source,
// processor, template, tool or credit, so they have nothing to put in the
// registry: serve gives them the app's session and puts their off card,
// strip and verbs in the pipeline's session hooks (serve_session.go's
// gateApp).
func init() {
	packRegisters = append(packRegisters, proc.Register, tfl.Register, weather.Register, agents.Register)
}
