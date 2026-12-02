package weather_test

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// state is the kit.State a template reads: the clock's now and the live
// signals by key. It's the contract's input, built by hand.
type state struct {
	now  time.Time
	sigs map[string]kit.Signal
}

func (st state) Now() time.Time { return st.now }

func (st state) Get(key string) (kit.Signal, bool) {
	s, ok := st.sigs[key]
	return s, ok
}

func (st state) Signals(source string) []kit.Signal {
	var out []kit.Signal
	for _, k := range slices.Sorted(maps.Keys(st.sigs)) {
		if s := st.sigs[k]; source == "" || s.Source == source {
			out = append(out, s)
		}
	}
	return out
}

// TestWeatherTemplate (S1-3): the weather's line in a brief covers the next
// three hours from now: the temperatures, rounded, and the highest chance of
// rain with its hour, or "dry". Worked by hand from
// testdata/openmeteo/hourly.json.
func TestWeatherTemplate(t *testing.T) {
	sigs, _ := hourly(t, time.Date(2026, 10, 31, 23, 15, 0, 0, time.UTC))
	all := map[string]kit.Signal{}
	for _, s := range sigs {
		all[s.Key] = s
	}
	tmpl, ok := registry().Template("weather.brief")
	if !ok {
		t.Fatal("no template weather.brief registered")
	}
	if tmpl.Type() != kit.CardBrief {
		t.Errorf("weather.brief makes %q cards; want brief", tmpl.Type())
	}

	for _, tc := range []struct {
		now  time.Time
		sigs map[string]kit.Signal
		want string
	}{
		// 23:00 10.3 0%, 00:00 10.1 0%, 01:00 9.7 0%.
		{time.Date(2026, 10, 31, 23, 15, 0, 0, time.UTC), all, "10C, dry"},
		// 10:00 10.4, 11:00 10.9, 12:00 11.6, all 0%.
		{time.Date(2026, 11, 1, 10, 15, 0, 0, time.UTC), all, "10-12C, dry"},
		// 21:00 10.4 0%, 22:00 10.5 3%, 23:00 10.4 8%.
		{time.Date(2026, 11, 1, 21, 30, 0, 0, time.UTC), all, "10-11C, rain 8% at 23:00"},
		{time.Date(2026, 11, 1, 21, 30, 0, 0, time.UTC), nil, "No weather"},
	} {
		got, err := tmpl.Render(kit.Candidate{Template: "weather.brief"}, state{tc.now, tc.sigs})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, []string{tc.want}) {
			t.Errorf("at %v: %q; want [%q]", tc.now, got, tc.want)
		}
	}
}

// TestWeatherTemplateReadsEveryNumberAndSign (S1-3, R4.7, task 18.1's
// review, P7 and P9): a whole-degree temperature, which a replay gives as an
// int64 (ADR 0020's types), reads as its degrees, not 0; a rounding to zero
// from below reads 0, not -0; and a range with a degree below zero is
// written "lo to hi", not "-3--1". Hours written by hand.
func TestWeatherTemplateReadsEveryNumberAndSign(t *testing.T) {
	now := time.Date(2026, 11, 1, 12, 15, 0, 0, time.UTC)
	hours := func(temps ...any) map[string]kit.Signal {
		m := map[string]kit.Signal{}
		for i, temp := range temps {
			k := "weather:" + string(rune('a'+i))
			m[k] = kit.Signal{Key: k, Kind: "weather.hourly", Expires: now.Add(time.Duration(i+1) * time.Hour),
				Facts: map[string]any{"temperature": temp, "precipitation_probability": int64(0), "time": "2026-11-01T12:00"}}
		}
		return m
	}
	tmpl, _ := registry().Template("weather.brief")
	for _, tc := range []struct {
		sigs map[string]kit.Signal
		want string
	}{
		{hours(int64(12), int64(14), int64(11)), "11-14C, dry"},
		{hours(-0.3, 0.4, 1.2), "0-1C, dry"},
		{hours(-3.2, -1.4, -2.0), "-3 to -1C, dry"},
		{hours(-1.0, 2.0), "-1 to 2C, dry"},
	} {
		got, err := tmpl.Render(kit.Candidate{Template: "weather.brief"}, state{now, tc.sigs})
		if err != nil || !slices.Equal(got, []string{tc.want}) {
			t.Errorf("%v: %q (%v); want [%q]", tc.sigs, got, err, tc.want)
		}
	}
}
