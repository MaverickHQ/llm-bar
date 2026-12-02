package config

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// NeedsOwner is the providers a's ops call whose terms a's profile hasn't
// accepted (phase 3's R7.5, ADR 0014's decision 17): they get no call, and
// their ops use their templates, until the owner accepts them in the
// profile's [llm] accepted; status, doctor and the page say so. It's the one
// place serve asks, for its ops and for status --json's needs_owner.
//
// The terms are the owner's to accept for the provider the profile file
// chooses itself (ChosenProvider). A provider that's the app's own default
// is its developer's choice, as its [ops.*] models are (D41): travel-bar's
// is No AI (R7.8), so any provider it calls is the owner's choice.
func NeedsOwner(a App) []string {
	p := a.ChosenProvider
	if p == "" || p == NoAI || TermsAccepted(a, p) {
		return nil
	}
	if !slices.ContainsFunc(a.Ops, func(op Op) bool { return op.Provider == p }) {
		return nil
	}
	return []string{p}
}

// TermsAccepted is whether a's profile has accepted provider's data terms:
// an entry of its [llm] accepted names it (R7.5, ADR 0014's decision 7).
func TermsAccepted(a App, provider string) bool {
	for _, e := range a.Profile.LLM.Accepted {
		if p, _, err := parseAccepted(e); err == nil && p == provider {
			return true
		}
	}
	return false
}

// parseAccepted reads one entry of the profile's [llm] accepted, as the
// setup page writes it, "<provider> <YYYY-MM-DD>": the provider whose data
// terms the owner accepted, and the day they did (R7.5, ADR 0014's decision
// 7).
func parseAccepted(s string) (provider string, day time.Time, err error) {
	f := strings.Fields(s)
	if len(f) == 2 {
		if day, err = time.Parse(time.DateOnly, f[1]); err == nil {
			return f[0], day, nil
		}
	}
	return "", time.Time{}, fmt.Errorf(`want "<provider> <YYYY-MM-DD>", the provider and the day its terms were accepted, such as "claude 2026-11-29"; got %q`, s)
}
