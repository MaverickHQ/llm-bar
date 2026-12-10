package tfl

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Phase 4's D65: what TfL says of a stop, so that a stop pair, which gives
// no arrivals, is refused where a stop is chosen (check --live, the setup
// page's stop save), and a route's stops, for a route that doesn't call at
// a place's stop and for the page's search by route (D67). Both are the
// pack's tools, stop_info and line_stops, so the page reaches them as it
// reaches stop_search, with the app's base_url and key (settings).

// StopPair is TfL's type of a stop pair: both sides of a road under one id,
// which gives no arrivals of its own. Its children are its stops.
const StopPair = "NaptanOnstreetBusCoachStopPair"

// stopCluster is TfL's type of a cluster of stops, which, like a pair, only
// groups them.
const stopCluster = "NaptanOnstreetBusCoachStopCluster"

// busStop is TfL's type of a bus stop, as a pair's or a cluster's children
// are, among others' (phase 6's D77).
const busStop = "NaptanPublicBusCoachTram"

// A Stop is a stop, or a stop pair, as stop_info and line_stops give it
// (D65): its NaPTAN id, TfL's type, its name, its letter, the way it's
// towards and its compass point (TfL's Towards and CompassPoint), the
// 5-digit code on its sign (TfL's smsCode, where the answer has one), its
// routes, its position, and a pair's stops.
type Stop struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Name     string   `json:"name"`
	Letter   string   `json:"letter"`
	Towards  string   `json:"towards"`
	Compass  string   `json:"compass"`
	Code     string   `json:"code"`
	Lines    []string `json:"routes"`
	Lat      float64  `json:"lat"`
	Lon      float64  `json:"lon"`
	Children []Stop   `json:"children,omitempty"`
}

// A naptanStop is a stop in TfL's StopPoint answers: the fields a Stop
// takes.
type naptanStop struct {
	NaptanID   string    `json:"naptanId"`
	StopType   string    `json:"stopType"`
	CommonName string    `json:"commonName"`
	StopLetter string    `json:"stopLetter"`
	SMSCode    string    `json:"smsCode"`
	Lat        float64   `json:"lat"`
	Lon        float64   `json:"lon"`
	Lines      []lineRef `json:"lines"`
	Props      []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"additionalProperties"`
	Children []naptanStop `json:"children"`
}

// stop is n as a Stop, with its children.
func (n naptanStop) stop() Stop {
	st := Stop{
		ID: n.NaptanID, Type: n.StopType, Name: n.CommonName, Letter: n.StopLetter, Code: n.SMSCode,
		Lines: routes(n.Lines), Lat: n.Lat, Lon: n.Lon,
	}
	for _, p := range n.Props {
		switch p.Key {
		case "Towards":
			st.Towards = cmp.Or(st.Towards, p.Value)
		case "CompassPoint":
			st.Compass = cmp.Or(st.Compass, p.Value)
		}
	}
	for _, c := range n.Children {
		st.Children = append(st.Children, c.stop())
	}
	return st
}

// The shapes of what the two tools ask TfL for, so that what they're given,
// the model's input among it, can't add a stop or a path to the GET: a stop
// id is 4 to 20 letters and digits, as a profile's is (core/config); a line
// is letters, digits and hyphens, as TfL's line ids are.
var (
	stopIDShape = regexp.MustCompile(`^[0-9A-Za-z]{4,20}$`)
	lineIDShape = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z-]{0,39}$`)
)

// StopInfo is what TfL says of the stop id, from GET /StopPoint/{id} (D65).
// TfL answers a stop's id with the stop's parent pair, the stop among its
// children, and puts the stop's code on the answer's top. So: if the
// answer is the id asked, it's given as it is, a pair with its stops;
// otherwise it's the child whose id was asked, with that code. An id TfL
// doesn't know, or whose answer doesn't hold it, is an error naming it.
func (s *settings) StopInfo(ctx context.Context, id string) (Stop, error) {
	if !stopIDShape.MatchString(id) {
		return Stop{}, fmt.Errorf("stop_info: %q isn't a stop id: 4 to 20 letters and digits", id)
	}
	body, err := s.get(ctx, "/StopPoint/"+url.PathEscape(id), nil)
	if err != nil {
		return Stop{}, fmt.Errorf("stop_info: stop %s: %w", id, err)
	}
	var n naptanStop
	if err := json.Unmarshal(body, &n); err != nil {
		return Stop{}, fmt.Errorf("stop_info: stop %s: %w", id, err)
	}
	if strings.EqualFold(n.NaptanID, id) {
		return n.stop(), nil
	}
	for _, c := range n.Children {
		if strings.EqualFold(c.NaptanID, id) {
			st := c.stop()
			st.Code = cmp.Or(st.Code, n.SMSCode)
			return st, nil
		}
	}
	return Stop{}, fmt.Errorf("stop_info: stop %s isn't in TfL's answer for it", id)
}

// LineStops are the stops of route, from GET /Line/{route}/StopPoints
// (D65), in TfL's order: the stops only, as TfL lists the route's stop
// pairs and clusters too, which group stops the route calls at and stops it
// doesn't. A route TfL doesn't know, or that has no stops, is an error
// naming it.
func (s *settings) LineStops(ctx context.Context, route string) ([]Stop, error) {
	if !lineIDShape.MatchString(route) {
		return nil, fmt.Errorf("line_stops: %q isn't a route: letters, digits and hyphens", route)
	}
	body, err := s.get(ctx, "/Line/"+url.PathEscape(route)+"/StopPoints", nil)
	if err != nil {
		return nil, fmt.Errorf("line_stops: route %s: %w", route, err)
	}
	var ns []naptanStop
	if err := json.Unmarshal(body, &ns); err != nil {
		return nil, fmt.Errorf("line_stops: route %s: %w", route, err)
	}
	var out []Stop
	for _, n := range ns {
		if n.StopType == StopPair || n.StopType == stopCluster {
			continue
		}
		out = append(out, n.stop())
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("line_stops: route %s: TfL gives it no stops", route)
	}
	return out, nil
}

// stopInfoTool is StopInfo as the pack's tool stop_info.
func (s *settings) stopInfoTool(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	var x struct {
		ID string `json:"id"`
	}
	if err := decodeInput("stop_info", in, &x, "id"); err != nil {
		return nil, err
	}
	st, err := s.StopInfo(ctx, x.ID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(st)
}

// lineStopsTool is LineStops as the pack's tool line_stops.
func (s *settings) lineStopsTool(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	var x struct {
		Route string `json:"route"`
	}
	if err := decodeInput("line_stops", in, &x, "route"); err != nil {
		return nil, err
	}
	stops, err := s.LineStops(ctx, x.Route)
	if err != nil {
		return nil, err
	}
	return json.Marshal(stops)
}
