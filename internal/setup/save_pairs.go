package setup

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/MaverickHQ/llm-bar/packs/tfl"
)

// Phase 4's R12.2, D65: a stop pair, both sides of a road under one id,
// gives no arrivals of its own, so the page's stop save refuses a place
// whose stop is one, and names the pair's stops to choose from, as check
// --live does.

// stopInfoTool is the tfl pack's tool that says what TfL calls a stop.
const stopInfoTool = "tfl.stop_info"

// A pairStop is one of a stop pair's stops, as the save's refusal names it:
// its id, letter, towards and the 5-digit code on its sign, each as far as
// TfL says it.
type pairStop struct {
	ID      string `json:"id"`
	Letter  string `json:"letter"`
	Towards string `json:"towards"`
	Code    string `json:"code"`
}

// A stopPair is a place whose stop is a pair: the place's name, the pair's
// id and its stops.
type stopPair struct {
	Place string     `json:"place"`
	ID    string     `json:"id"`
	Stops []pairStop `json:"stops"`
}

// stopPairs are the draft's places whose stop TfL says is a pair, in the
// draft's order, each with the pair's stops. Only TfL's answer that a stop
// is a pair refuses it: a stop TfL can't say (no key, no network, a stop it
// doesn't know) is check's and serve's to find, as before, and the save
// goes on. TfL's text is untrusted here as in the search (design §Threat
// notes): each stop is cleaned as cleanStop cleans the search's.
func (s *Server) stopPairs(ctx context.Context, draft json.RawMessage) []stopPair {
	var d struct {
		Places []struct {
			Name string `json:"name"`
			Stop string `json:"tfl_stop"`
		} `json:"places"`
	}
	if json.Unmarshal(draft, &d) != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, searchTimeout)
	defer cancel()
	var pairs []stopPair
	for _, p := range d.Places {
		if !stopID.MatchString(p.Stop) {
			continue // check names it
		}
		var st tfl.Stop
		if s.callTool(ctx, stopInfoTool, map[string]any{"id": p.Stop}, &st) != nil || st.Type != tfl.StopPair {
			continue
		}
		pair := stopPair{Place: p.Name, ID: p.Stop, Stops: []pairStop{}}
		for _, c := range st.Children {
			if c.Code == "" {
				// TfL's answer for a pair has no codes; its answer for each
				// stop has the stop's on its top (D65).
				var own tfl.Stop
				if s.callTool(ctx, stopInfoTool, map[string]any{"id": c.ID}, &own) == nil {
					c.Code = own.Code
				}
			}
			if clean, ok := cleanStop(stop{ID: c.ID, Letter: c.Letter, Towards: c.Towards, Code: c.Code}); ok {
				pair.Stops = append(pair.Stops, pairStop{clean.ID, clean.Letter, clean.Towards, clean.Code})
			}
		}
		pairs = append(pairs, pair)
	}
	return pairs
}

// refusePairs answers a save whose places hold stop pairs: 422, as a draft
// check refuses, with each pair as a problem in the profile at path, which
// the page shows as it shows check's, and the pairs themselves, with their
// stops to choose from.
func refusePairs(w http.ResponseWriter, path string, pairs []stopPair) {
	problems := make([]string, len(pairs))
	for i, p := range pairs {
		problems[i] = p.problem(path)
	}
	writeJSON(w, http.StatusUnprocessableEntity, struct {
		Problems []string   `json:"problems"`
		Pairs    []stopPair `json:"pairs"`
	}{problems, pairs})
}

// problem is the pair as check's problem at the place's stop, in the
// profile at path, naming each of its stops.
func (p stopPair) problem(path string) string {
	var each []string
	for _, c := range p.Stops {
		var about []string
		if c.Letter != "" {
			about = append(about, "stop "+c.Letter)
		}
		if c.Towards != "" {
			about = append(about, "towards "+c.Towards)
		}
		if c.Code != "" {
			about = append(about, "code "+c.Code)
		}
		each = append(each, c.ID+" ("+strings.Join(about, ", ")+")")
	}
	return path + ": places." + p.Place + ".tfl_stop: a stop pair; choose one of its stops: " + strings.Join(each, ", ")
}
