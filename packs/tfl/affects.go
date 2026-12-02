package tfl

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/MaverickHQ/llm-bar/kit"
)

// affects is tfl.affects (R3.4): it tags each disruption with the line it
// was queried for, and proposes it for triage, which judges whether it
// touches the profile's stop or direction (R5.1).
//
// The disruptions source asks for all the profile's lines in one request,
// and TfL's answer doesn't say which line each disruption is on
// (affectedRoutes is empty). So the tag is the queried lines that the text
// names as a word of their own, in the order they were queried; a text that
// names none of them gets them all.
type affects struct{}

func newAffects(kit.Params) (kit.Processor, error) { return affects{}, nil }

func (affects) Name() string { return "tfl.affects" }

func (affects) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	if s.Kind != "tfl.disruptions" {
		return nil, nil, nil
	}
	lines := tag(s)
	facts := maps.Clone(s.Facts)
	facts["lines"] = lines
	facts["line"] = strings.Join(lines, "/")
	return nil, []kit.Candidate{{
		Key: s.Key, Source: s.Source, Template: "tfl.disruption", Class: kit.Show,
		Facts: facts, Text: s.Text, Op: "triage",
	}}, nil
}

// tag is the lines a disruption signal is tagged with: the queried lines its
// text names, in query order, or all of them if it names none. A tube line's
// disruptions name it ("Central Line: …"), so one that names no line
// isn't tagged with the tube lines (phase 2's R4.2).
func tag(s kit.Signal) []string {
	queried, _ := s.Facts["queried"].([]string)
	tube, _ := s.Facts["tube_lines"].([]string)
	var lines []string
	for _, l := range queried {
		if names(s.Text, l) {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		for _, l := range queried {
			if !slices.Contains(tube, l) {
				lines = append(lines, l)
			}
		}
	}
	return lines
}

// names is whether text names line as a word of its own, in any case: "88"
// is named by "Route 88," but not by "188", and "N18" by "n18". A tube line
// is named by its name too (lineTable), with "&" or "and": "Hammersmith &
// City" and "Hammersmith and City" both name hammersmith-city, whose id
// TfL's text never uses.
func names(text, line string) bool {
	if regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(line) + `\b`).MatchString(text) {
		return true
	}
	l, ok := lineTable[strings.ToLower(line)]
	if !ok {
		return false
	}
	parts := strings.Split(l.Name, " & ")
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	return regexp.MustCompile(`(?i)\b` + strings.Join(parts, `\s+(?:&|and)\s+`) + `\b`).MatchString(text)
}

func (affects) OnVerb(context.Context, kit.Verb, kit.State) ([]kit.Candidate, error) {
	return nil, nil
}
