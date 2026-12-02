package config

import (
	"cmp"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"time"
	"unicode"

	"github.com/MaverickHQ/llm-bar/kit"
)

// The shapes of a place's source text, the ones the setup page's search offers
// (internal/setup's cleanStop): a place's text goes into the ops' prompts
// and the offline fetch's URL, so a hand-written profile meets them too.
var (
	stopIDShape    = regexp.MustCompile(`^[0-9A-Za-z]{4,20}$`)
	routeNameShape = regexp.MustCompile(`^[0-9A-Za-z]{1,5}$`)
)

// hasControl reports whether s holds a control character, such as a line
// break.
func hasControl(s string) bool {
	return slices.ContainsFunc([]rune(s), unicode.IsControl)
}

// A Place is one of the profile's [places.<name>] (phase 2's R10.1): a stop,
// the walk to it, the direction the owner travels from it, and the routes to
// show there.
type Place struct {
	Name      string
	Stop      string
	Walk      time.Duration
	Direction string
	Routes    []string
}

// maxPlaces is how many places a profile may hold (R10.1).
const maxPlaces = 3

// placesOf checks the places of the merged profile prof, and gives them in
// order: the profile file's, by their lines there, then those only the app's
// [profile] has, by theirs. A place the profile file writes, which inFile
// holds, is checked there, by pc at places.<name>; any other in the app, by
// c at profile.places.<name>. check refuses a fourth place, the same stop
// twice, and a place with no routes. A profile with no routes at all is
// phase 1's form, whose places are only settings for ${…} references, and
// has none to refuse.
//
// When prof sets no lines, they default to the union of the places' routes
// (R10.4), in place order.
func placesOf(c, pc *checker, prof, inFile map[string]any) []Place {
	all := table(prof, "places")
	where := func(name string) (*checker, string) {
		if _, ok := inFile[name]; ok {
			return pc, join("places", name)
		}
		return c, join("profile.places", name)
	}
	order := func(name string) int {
		ch, path := where(name)
		if ch == c && pc != c {
			return 1<<20 + ch.ls.line(path)
		}
		return ch.ls.line(path)
	}
	names := slices.SortedFunc(maps.Keys(all), func(a, b string) int {
		return cmp.Or(cmp.Compare(order(a), order(b)), cmp.Compare(a, b))
	})
	anyRoutes := slices.ContainsFunc(names, func(n string) bool { return kit.Params(table(all, n)).Has("routes") })
	var places []Place
	var union []any
	stops := map[string]string{} // the first place with each stop
	for i, name := range names {
		ch, path := where(name)
		p := kit.Params(table(all, name))
		if i >= maxPlaces {
			ch.add(path, fmt.Sprintf("a fourth place: the profile holds at most three, and has %d", len(names)))
		}
		pl := Place{Name: name}
		pl.Stop, _ = p.String("tfl_stop")
		if pl.Stop != "" && !stopIDShape.MatchString(pl.Stop) {
			ch.add(join(path, "tfl_stop"), "a stop id is 4 to 20 letters and digits")
		}
		if first, dup := stops[pl.Stop]; dup && pl.Stop != "" {
			ch.add(join(path, "tfl_stop"), fmt.Sprintf("the same stop as places.%s", first))
		} else {
			stops[pl.Stop] = name
		}
		if p.Has("walk") {
			var err error
			if pl.Walk, err = p.Duration("walk"); err != nil {
				ch.addErr(path, err)
			}
		}
		pl.Direction, _ = p.String("direction")
		if hasControl(pl.Direction) {
			ch.add(join(path, "direction"), "the direction is one line: it has a control character, such as a line break")
		}
		switch routes, err := p.Strings("routes"); {
		case !p.Has("routes") && !anyRoutes:
		case !p.Has("routes") || err == nil && len(routes) == 0:
			ch.add(join(path, "routes"), "a place needs its routes, the ones to show from it")
		case err != nil:
			ch.addErr(path, err)
		default:
			pl.Routes = routes
			for _, r := range routes {
				if !routeNameShape.MatchString(r) {
					ch.add(join(path, "routes"), fmt.Sprintf("a route is 1 to 5 letters and digits, not %q", r))
					break
				}
			}
		}
		for _, r := range pl.Routes {
			if !slices.Contains(union, any(r)) {
				union = append(union, r)
			}
		}
		places = append(places, pl)
	}
	if _, ok := prof["lines"]; !ok && len(union) > 0 {
		prof["lines"] = union
	}
	return places
}
