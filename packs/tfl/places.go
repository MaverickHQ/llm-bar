package tfl

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// A place is one of the profile's [places.<name>] (phase 2's R10.1, D36):
// a stop, the walk to it, and the routes to show from it.
type place struct {
	name, stop string
	walk       time.Duration
	routes     []string
}

// placesOf is p's places, "${profile.places}": a table of tables by name,
// each with tfl_stop, walk and routes, in the names' order. The profile's
// check refuses a fourth place, a stop twice and a place with no routes
// (core/config); this reads what a place needs.
func placesOf(p kit.Params) ([]place, error) {
	tables, ok := p["places"].(map[string]any)
	if !ok || len(tables) == 0 {
		return nil, &kit.FieldError{Field: "places", Err: fmt.Errorf("want a table of places, such as \"${profile.places}\"")}
	}
	var out []place
	for _, name := range slices.Sorted(maps.Keys(tables)) {
		t, ok := tables[name].(map[string]any)
		if !ok {
			return nil, &kit.FieldError{Field: "places", Err: fmt.Errorf("%s: want a table", name)}
		}
		tp := kit.Params(t)
		pl := place{name: name}
		var err error
		if pl.stop, err = tp.String("tfl_stop"); err == nil && pl.stop == "" {
			err = &kit.FieldError{Field: "tfl_stop", Err: fmt.Errorf("want a stop's id")}
		}
		if err == nil {
			pl.walk, err = tp.Duration("walk")
		}
		if err == nil {
			pl.routes, err = tp.Strings("routes")
		}
		if err != nil {
			return nil, &kit.FieldError{Field: "places", Err: fmt.Errorf("%s: %w", name, err)}
		}
		out = append(out, pl)
	}
	return out, nil
}
