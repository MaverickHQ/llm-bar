package weather

import (
	"fmt"
	"math"
	"slices"

	"github.com/MaverickHQ/llm-bar/kit"
)

// briefLine is weather.brief: the weather's line in a brief, over the next
// briefHours hours from now: "10-11C, rain 8% at 23:00", with the
// temperatures rounded and the highest chance of rain at its first hour, or
// "10C, dry". It writes C without a degree sign, which the device's fonts
// may not have.
type briefLine struct{}

// briefHours is how many hours the brief's weather covers, the current one
// first.
const briefHours = 3

func (briefLine) Type() string { return kit.CardBrief }

func (briefLine) Render(_ kit.Candidate, st kit.State) ([]string, error) {
	now := st.Now()
	var hours []kit.Signal
	for _, s := range st.Signals("") {
		if s.Kind == "weather.hourly" && s.Expires.After(now) {
			hours = append(hours, s)
		}
	}
	if len(hours) == 0 {
		return []string{"No weather"}, nil
	}
	slices.SortFunc(hours, func(a, b kit.Signal) int { return a.Expires.Compare(b.Expires) })
	hours = hours[:min(len(hours), briefHours)]

	lo, hi := math.Inf(1), math.Inf(-1)
	var rain int64
	var rainAt string
	for _, h := range hours {
		t := math.Round(number(h.Facts["temperature"])) + 0 // + 0: a rounding to zero from below is 0, not -0
		lo, hi = min(lo, t), max(hi, t)
		if p := int64(number(h.Facts["precipitation_probability"])); p > rain {
			rain = p
			rainAt, _ = h.Facts["time"].(string)
		}
	}
	temp := fmt.Sprintf("%.0fC", lo)
	switch {
	case hi != lo && lo < 0:
		temp = fmt.Sprintf("%.0f to %.0fC", lo, hi) // "-3 to -1C", not "-3--1C"
	case hi != lo:
		temp = fmt.Sprintf("%.0f-%.0fC", lo, hi)
	}
	if rain == 0 {
		return []string{temp + ", dry"}, nil
	}
	return []string{fmt.Sprintf("%s, rain %d%% at %s", temp, rain, clock(rainAt))}, nil
}

// number is a fact's number, whichever of Go's types it came as: the live
// decode's float64, or a replay's int64 for a whole one (ADR 0020; 18.1's
// review, P7). Anything else is 0.
func number(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case int:
		return float64(n)
	}
	return 0
}

// clock is the HH:MM of a local time as Open-Meteo writes it,
// "2026-10-31T23:00".
func clock(ts string) string {
	if len(ts) >= len("2006-01-02T15:04") {
		return ts[11:16]
	}
	return ts
}
