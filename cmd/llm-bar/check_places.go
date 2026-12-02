package main

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/tfl"
)

// The tfl pack's tools check --live asks of each place's stop (phase 4's
// D65).
const (
	stopInfoTool  = "tfl.stop_info"
	lineStopsTool = "tfl.line_stops"
)

// nearby is how far from a place's stop check --live looks for the stops
// of a route that doesn't call there (R12.3): 1 km.
const nearby = 1000.0

// checkPlaces asks TfL, through the tfl pack's stop_info, what each of the
// profile's places' stops is, and prints a line for each (phase 4's R12,
// D65):
//   - a stop pair gives no arrivals of its own, so it's refused, with each
//     of its stops, its direction and the code on its sign, to choose from;
//   - a route the stop's routes don't hold is a warning, naming the stops
//     within 1 km of it that have the route, nearest first (line_stops);
//   - a stop TfL can't say is refused too.
//
// It's whether every place's stop can give arrivals: a warning isn't a
// refusal. An app with no places, or a binary with no tfl pack, has nothing
// to ask.
func checkPlaces(w io.Writer, a config.App, reg *kit.Registry) bool {
	info, registered := reg.Tool(stopInfoTool)
	if !registered || !slices.ContainsFunc(a.Profile.Places, func(p config.Place) bool { return p.Stop != "" }) {
		return true
	}
	fmt.Fprintln(w, "Each place's stop, asked of TfL:")
	allGive := true // whether every place's stop can give arrivals
	for _, p := range a.Profile.Places {
		if p.Stop == "" {
			continue
		}
		field := "places." + p.Name
		var st tfl.Stop
		if err := callTool(info, map[string]string{"id": p.Stop}, &st); err != nil {
			allGive = false
			fmt.Fprintf(w, "  %s.tfl_stop: %s: %v\n", field, p.Stop, err)
			continue
		}
		if st.Type == tfl.StopPair {
			allGive = false
			fmt.Fprintf(w, "  %s.tfl_stop: a stop pair; choose one of its stops: %s\n", field, pairStops(info, st))
			continue
		}
		fmt.Fprintf(w, "  %s  %s  %s\n", p.Name, p.Stop, stopText(st))
		for _, route := range p.Routes {
			if !slices.ContainsFunc(st.Lines, func(l string) bool { return strings.EqualFold(l, route) }) {
				routeElsewhere(w, reg, field, route, st)
			}
		}
	}
	return allGive
}

// pairStops are the pair's stops, each with its direction and its code, as
// D65's refusal names them: TfL's answer for a pair has no codes, but its
// answer for each stop does, so each stop is asked for by its own id. A
// stop whose code TfL won't say is named without one.
func pairStops(info kit.Tool, pair tfl.Stop) string {
	var each []string
	for _, c := range pair.Children {
		if c.Code == "" {
			var own tfl.Stop
			if callTool(info, map[string]string{"id": c.ID}, &own) == nil {
				c.Code = own.Code
			}
		}
		var about []string
		if c.Compass != "" {
			about = append(about, "->"+c.Compass)
		}
		if c.Towards != "" {
			about = append(about, "towards "+c.Towards)
		}
		if c.Code != "" {
			about = append(about, "code "+c.Code)
		}
		each = append(each, c.ID+" ("+strings.Join(about, ", ")+")")
	}
	return strings.Join(each, ", ")
}

// routeElsewhere warns that route doesn't call at the place's stop st, and
// names the stops within 1 km of st that have it, nearest first, one a
// line, from line_stops.
func routeElsewhere(w io.Writer, reg *kit.Registry, field, route string, st tfl.Stop) {
	head := fmt.Sprintf("  %s.routes: warning: %s doesn't call at %s", field, route, st.ID)
	stopsOf, ok := reg.Tool(lineStopsTool)
	if !ok {
		fmt.Fprintln(w, head)
		return
	}
	var all []tfl.Stop
	if err := callTool(stopsOf, map[string]string{"route": route}, &all); err != nil {
		fmt.Fprintf(w, "%s, and TfL can't say where it does: %v\n", head, err)
		return
	}
	if st.Lat == 0 && st.Lon == 0 {
		fmt.Fprintf(w, "%s, and TfL gives the stop no position to look near\n", head)
		return
	}
	type near struct {
		tfl.Stop
		m float64
	}
	var within []near
	for _, s := range all {
		if strings.EqualFold(s.ID, st.ID) || s.Lat == 0 && s.Lon == 0 {
			continue
		}
		if m := metresApart(st.Lat, st.Lon, s.Lat, s.Lon); m <= nearby {
			within = append(within, near{s, m})
		}
	}
	if len(within) == 0 {
		fmt.Fprintf(w, "%s, and no stop within 1 km has it\n", head)
		return
	}
	slices.SortStableFunc(within, func(a, b near) int { return cmp.Compare(a.m, b.m) })
	fmt.Fprintf(w, "%s; the stops within 1 km that have it, nearest first:\n", head)
	for _, s := range within {
		fmt.Fprintf(w, "    %s  %s, %.0f m\n", s.ID, stopText(s.Stop), s.m)
	}
}

// stopText is a stop as check --live names it: its name, its letter, its
// compass point and the way it's towards, as far as TfL says them.
func stopText(st tfl.Stop) string {
	parts := []string{strings.Join(strings.Fields(st.Name), " ")} // TfL's names hold doubled spaces
	if st.Letter != "" {
		parts = append(parts, "stop "+st.Letter)
	}
	if st.Compass != "" {
		parts = append(parts, "->"+st.Compass)
	}
	if st.Towards != "" {
		parts = append(parts, "towards "+st.Towards)
	}
	return strings.Join(parts, ", ")
}

// callTool calls tool with in, within liveTimeout, and decodes its answer
// into out.
func callTool(tool kit.Tool, in, out any) error {
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveTimeout)
	defer cancel()
	res, err := tool.Call(ctx, b)
	if err != nil {
		return err
	}
	return json.Unmarshal(res, out)
}

// metresApart is the distance between two positions, in metres, on a
// sphere the Earth's mean radius (haversine).
func metresApart(lat1, lon1, lat2, lon2 float64) float64 {
	const earth = 6371000.0
	rad := func(deg float64) float64 { return deg * math.Pi / 180 }
	dLat, dLon := rad(lat2-lat1), rad(lon2-lon1)
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(rad(lat1))*math.Cos(rad(lat2))*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * earth * math.Asin(math.Sqrt(h))
}
