// Package weather is the Open-Meteo pack: the hourly forecast for a place
// (design §Architecture).
package weather

import "github.com/MaverickHQ/llm-bar/kit"

// Register adds the pack's source, templates and credit to r (R10.4).
func Register(r *kit.Registry) {
	r.AddSource("weather.hourly", kit.SourceDef{
		Kind: kit.KindPoll, Ceiling: kit.Show, Sensitivity: kit.Public, LLM: kit.LLMAllow, Poll: newHourly,
	})
	r.AddTemplate("weather.brief", briefLine{})
	// Open-Meteo's data is CC BY 4.0, which requires this credit wherever
	// it's shown (D13, R9.10), naming the licence (phase 2's R14.2, in the
	// approved mockup's words; checkpoint 11.2's F11).
	r.AddCredit("weather", "Weather: Open-Meteo, CC BY 4.0")
}
