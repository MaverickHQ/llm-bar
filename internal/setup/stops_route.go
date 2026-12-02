package setup

import (
	"cmp"
	"context"
	"math"
	"net/http"
	"slices"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/packs/tfl"
)

// Phase 4's R14, D67: the stop search takes a route. A query of 1 to 5
// letters and digits that TfL knows as a bus line, and that isn't the
// 5-digit code on a stop's sign, gives the route's stops near home, through
// the tfl pack's line_stops; any other is a name or a code, searched as
// before.

// lineStopsTool is the tfl pack's tool that gives a route's stops.
const lineStopsTool = "tfl.line_stops"

// nearHome is how far from home a route's stops are offered, in metres
// (R14.1): 1 km.
const nearHome = 1000.0

// noHome is the route search's answer with no home to look near (R14.3).
const noHome = "Search for your stop by name or code first"

// mayBeRoute is whether q has a bus route's shape (routeName's), and isn't
// the code on a stop's sign, which TfL's name search takes: whether TfL is
// asked if it's a route.
func mayBeRoute(q string) bool {
	return routeName.MatchString(q) && !stopCode.MatchString(q)
}

// A placedStop is a stop the page may offer, and where it is.
type placedStop struct {
	stop
	lat, lon float64
}

// routeStops are route's stops the page may offer, cleaned as the name
// search's are, in TfL's order; and whether TfL knows route as a bus line:
// whether line_stops gives it a stop the page may offer at all. An error,
// such as TfL's 404 for a line it doesn't know, is that it doesn't.
func (s *Server) routeStops(ctx context.Context, route string) ([]placedStop, bool) {
	var all []tfl.Stop
	if s.callTool(ctx, lineStopsTool, map[string]any{"route": route}, &all) != nil {
		return nil, false
	}
	var out []placedStop
	for _, st := range all {
		clean, ok := cleanStop(stop{ID: st.ID, Name: st.Name, Letter: st.Letter, Towards: st.Towards, Routes: st.Lines, Code: st.Code})
		if !offered(clean, ok) || st.Lat == 0 && st.Lon == 0 {
			continue
		}
		out = append(out, placedStop{clean, st.Lat, st.Lon})
	}
	return out, len(out) > 0
}

// searchRoute answers a route search with found, the route's stops: those
// within 1 km of home, nearest first, as answerStops answers them; or no
// stops and noHome when the profile has no home place.
func (s *Server) searchRoute(ctx context.Context, w http.ResponseWriter, found []placedStop) {
	lat, lon, ok, err := s.homePosition(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, errNoTfL)
		return
	}
	if !ok {
		writeJSON(w, http.StatusOK, stopsAnswer{Stops: []stop{}, Hint: noHome})
		return
	}
	type near struct {
		stop
		m float64
	}
	var within []near
	for _, st := range found {
		if m := metresApart(lat, lon, st.lat, st.lon); m <= nearHome {
			within = append(within, near{st.stop, m})
		}
	}
	slices.SortStableFunc(within, func(a, b near) int { return cmp.Compare(a.m, b.m) })
	out := make([]stop, len(within))
	for i, n := range within {
		out[i] = n.stop
	}
	answerStops(w, out)
}

// homePosition is where home is, and whether the profile has a home place:
// the first of the places the profile file sets itself (the app's example
// place isn't the owner's, O-33). Its position is its own lat and lon, as
// the file sets them (the weather's place); else, as for a place the page
// made, its stop's, which TfL's stop_info gives. err is TfL's failing to.
func (s *Server) homePosition(ctx context.Context) (lat, lon float64, ok bool, err error) {
	own, rerr := readTOML(s.cfg.Profile)
	if rerr != nil {
		return 0, 0, false, nil
	}
	places, _ := own["places"].(map[string]any)
	if len(places) == 0 {
		return 0, 0, false, nil
	}
	a, _ := config.Load(s.cfg.App, s.cfg.Profile, s.cfg.Secrets, config.WithRegistry(s.cfg.Registry))
	if len(a.Profile.Places) == 0 {
		return 0, 0, false, nil
	}
	home := a.Profile.Places[0]
	table, _ := places[home.Name].(map[string]any)
	lat, hasLat := number(table["lat"])
	lon, hasLon := number(table["lon"])
	if hasLat && hasLon {
		return lat, lon, true, nil
	}
	if !stopID.MatchString(home.Stop) {
		return 0, 0, false, nil
	}
	var st tfl.Stop
	if err := s.callTool(ctx, stopInfoTool, map[string]any{"id": home.Stop}, &st); err != nil {
		return 0, 0, false, err
	}
	if st.Lat == 0 && st.Lon == 0 {
		return 0, 0, false, nil
	}
	return st.Lat, st.Lon, true, nil
}

// number is v, a TOML number, as a float64, and whether it is one.
func number(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int64:
		return float64(x), true
	}
	return 0, false
}

// metresApart is the distance between two positions, in metres, on a
// sphere the Earth's mean radius (haversine), as check --live measures it.
func metresApart(lat1, lon1, lat2, lon2 float64) float64 {
	const earth = 6371000.0
	rad := func(deg float64) float64 { return deg * math.Pi / 180 }
	dLat, dLon := rad(lat2-lat1), rad(lon2-lon1)
	h := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(rad(lat1))*math.Cos(rad(lat2))*math.Sin(dLon/2)*math.Sin(dLon/2)
	return 2 * earth * math.Asin(math.Sqrt(h))
}
