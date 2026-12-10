package tfl

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// settings are what the pack's tools share with its sources: the base URL
// the runtime made the pack's sources with (R2.9), and the app_key from the
// pack's secrets (R2.10). A Registry takes a tool as it is, with no config of
// its own, so a tool reaches the API that the app gives the pack's sources,
// with the same key; if the app gives them different base URLs, the last
// source made wins.
//
// Follow asks no API: the vehicles source fetches a followed vehicle's
// arrivals (ADR 0021's decision 10).
type settings struct {
	mu        sync.Mutex
	base, key string
}

// track wraps a source's factory so that making the source records its
// base_url and the app_key for the tools.
func (s *settings) track(f kit.PollFactory) kit.PollFactory {
	return func(p kit.Params, secrets map[string]string) (kit.Poll, error) {
		poll, err := f(p, secrets)
		if err != nil {
			return nil, err
		}
		base, err := baseURL(p)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.base, s.key = base, appKey(secrets)
		s.mu.Unlock()
		return poll, nil
	}
}

// client is the tools' HTTP client. It waits at most 4 s for TfL, which
// answers in well under a second, so one stalled call can't hold a typed
// question past N3's 10 s; the model hears only that the tool is
// unavailable (ADR 0018 §After the fourth run, task 17.2h).
var client = &http.Client{Timeout: 4 * time.Second}

// get GETs path (already escaped) with query from the API, with the app_key
// if there is one, and gives the body of a 200. It's the only request a tool
// makes (R7.4). Its errors name the path, never the URL, which may hold the
// key (R2.10).
func (s *settings) get(ctx context.Context, path string, query url.Values) ([]byte, error) {
	// PathEscape leaves "." and "..", so an input of either would move the
	// GET up TfL's paths (18.1's review, P8).
	for seg := range strings.SplitSeq(path, "/") {
		if seg == "." || seg == ".." {
			return nil, fmt.Errorf("tfl: GET %s: bad request", path)
		}
	}
	s.mu.Lock()
	u, key := s.base+path, s.key
	s.mu.Unlock()
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, keyed(u, key), nil)
	if err != nil {
		return nil, fmt.Errorf("tfl: GET %s: bad request", path)
	}
	req.Header.Set("User-Agent", kit.UserAgent()) // TfL refuses Go's own (17.2a)
	resp, err := client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return nil, fmt.Errorf("tfl: GET %s: %w", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tfl: GET %s: %s", path, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

// A tool is one of ask's read-only tools (R7.1, R7.4).
type tool struct {
	name, schema string
	call         func(ctx context.Context, in json.RawMessage) (json.RawMessage, error)
}

func (t tool) Name() string            { return t.name }
func (t tool) Schema() json.RawMessage { return json.RawMessage(t.schema) }
func (t tool) Call(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	return t.call(ctx, in)
}

// decodeInput reads a tool's input into v, refusing unknown fields, and
// checks that each of required is a non-empty string.
func decodeInput(name string, in json.RawMessage, v any, required ...string) error {
	dec := json.NewDecoder(strings.NewReader(string(in)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: input: %w", name, err)
	}
	var m map[string]any
	_ = json.Unmarshal(in, &m)
	for _, f := range required {
		if s, _ := m[f].(string); s == "" {
			return fmt.Errorf("%s: input: %q is required", name, f)
		}
	}
	return nil
}

func (s *settings) tools() []tool {
	return []tool{
		{
			name:   "arrivals",
			schema: `{"type":"object","properties":{"stop":{"type":"string","description":"A NaPTAN stop id, such as the profile's stop"}},"required":["stop"],"additionalProperties":false}`,
			call:   s.arrivalsTool,
		},
		{
			name:   "stop_search",
			schema: `{"type":"object","properties":{"query":{"type":"string","description":"A stop or place name to search bus stops for"}},"required":["query"],"additionalProperties":false}`,
			call:   s.stopSearchTool,
		},
		{
			name:   "stop_details",
			schema: `{"type":"object","properties":{"ids":{"type":"array","items":{"type":"string"},"description":"NaPTAN stop ids, such as the profile's stop"}},"required":["ids"],"additionalProperties":false}`,
			call:   s.stopDetailsTool,
		},
		{
			name:   "stop_info",
			schema: `{"type":"object","properties":{"id":{"type":"string","description":"A NaPTAN stop id, such as the profile's stop, or a stop pair's"}},"required":["id"],"additionalProperties":false}`,
			call:   s.stopInfoTool, // phase 4's D65, in stopinfo.go
		},
		{
			name:   "line_stops",
			schema: `{"type":"object","properties":{"route":{"type":"string","description":"A bus route, such as \"453\""}},"required":["route"],"additionalProperties":false}`,
			call:   s.lineStopsTool, // phase 4's D65, in stopinfo.go
		},
		{
			name:   "status",
			schema: `{"type":"object","properties":{"lines":{"type":"array","items":{"type":"string"},"description":"Bus line ids, such as \"88\""}},"required":["lines"],"additionalProperties":false}`,
			call:   s.statusTool,
		},
		{
			name:   "journey",
			schema: `{"type":"object","properties":{"from":{"type":"string","description":"A stop id, place name or postcode"},"to":{"type":"string","description":"A stop id, place name or postcode"}},"required":["from","to"],"additionalProperties":false}`,
			call:   s.journeyTool,
		},
	}
}

// arrivalsTool gives the predictions at a stop, soonest first.
func (s *settings) arrivalsTool(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	var x struct {
		Stop string `json:"stop"`
	}
	if err := decodeInput("arrivals", in, &x, "stop"); err != nil {
		return nil, err
	}
	body, err := s.get(ctx, "/StopPoint/"+url.PathEscape(x.Stop)+"/Arrivals", nil)
	if err != nil {
		return nil, err
	}
	var ps []prediction
	if err := json.Unmarshal(body, &ps); err != nil {
		return nil, fmt.Errorf("arrivals: %w", err)
	}
	slices.SortStableFunc(ps, func(a, b prediction) int { return cmp.Compare(a.TimeToStation, b.TimeToStation) })
	type out struct {
		LineName        string `json:"lineName"`
		DestinationName string `json:"destinationName"`
		ExpectedArrival string `json:"expectedArrival"`
		TimeToStation   int64  `json:"timeToStation"`
	}
	res := make([]out, len(ps))
	for i, p := range ps {
		res[i] = out{p.LineName, p.DestinationName, p.ExpectedArrival, p.TimeToStation}
	}
	return json.Marshal(res)
}

// stopSearchTool searches bus stops by name, or by the 5-digit code on a
// stop's sign (TfL's search takes either; phase 2's D34), and gives each
// match as stop_details gives a stop: its id, name, letter, towards and
// routes, as far as the search says them.
func (s *settings) stopSearchTool(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	var x struct {
		Query string `json:"query"`
	}
	if err := decodeInput("stop_search", in, &x, "query"); err != nil {
		return nil, err
	}
	body, err := s.get(ctx, "/StopPoint/Search/"+url.PathEscape(x.Query), url.Values{"modes": {"bus"}})
	if err != nil {
		return nil, err
	}
	var res struct {
		Matches []struct {
			ID         string    `json:"id"`
			Name       string    `json:"name"`
			StopLetter string    `json:"stopLetter"`
			Towards    string    `json:"towards"`
			Lines      []lineRef `json:"lines"`
		} `json:"matches"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("stop_search: %w", err)
	}
	out := make([]stopOut, len(res.Matches))
	for i, m := range res.Matches {
		out[i] = stopOut{ID: m.ID, Name: m.Name, Letter: m.StopLetter, Towards: m.Towards, Routes: routes(m.Lines)}
	}
	return json.Marshal(out)
}

// A stopOut is a stop as stop_search and stop_details give it (phase 2's
// R12.3, D34): its id, name, letter, towards and routes; and, from
// stop_details, a stop pair's or cluster's stops (phase 6's D77).
type stopOut struct {
	ID      string    `json:"id"`
	Name    string    `json:"name"`
	Letter  string    `json:"letter"`
	Towards string    `json:"towards"`
	Routes  []string  `json:"routes"`
	Stops   []stopOut `json:"stops,omitempty"`
}

// A lineRef is one of a stop's lines in TfL's answers.
type lineRef struct {
	Name string `json:"name"`
}

// routes are refs' names.
func routes(refs []lineRef) []string {
	out := make([]string, len(refs))
	for i, l := range refs {
		out[i] = l.Name
	}
	return out
}

// A stopPoint is one stop of /StopPoint/{ids}: the fields the pack uses.
type stopPoint struct {
	NaptanID   string    `json:"naptanId"`
	StopType   string    `json:"stopType"`
	CommonName string    `json:"commonName"`
	StopLetter string    `json:"stopLetter"`
	Indicator  string    `json:"indicator"`
	Lines      []lineRef `json:"lines"`
	Props      []struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	} `json:"additionalProperties"`
	Children []stopPoint `json:"children"`
}

// asOut is st as stop_details gives it, with letter as its letter: its id,
// name, towards (its Towards property) and routes.
func (st stopPoint) asOut(letter string) stopOut {
	o := stopOut{ID: st.NaptanID, Name: st.CommonName, Letter: letter, Routes: routes(st.Lines)}
	for _, p := range st.Props {
		if p.Key == "Towards" {
			o.Towards = p.Value
			break
		}
	}
	return o
}

// groupStops are a stop pair's or a stop cluster's stops, as stop_details
// gives them (phase 6's D77): its children that are bus stops, in TfL's
// order, each with its letter, or else its indicator. Any other stop has
// none.
func (st stopPoint) groupStops() []stopOut {
	if st.StopType != StopPair && st.StopType != stopCluster {
		return nil
	}
	var out []stopOut
	for _, c := range st.Children {
		if c.StopType == busStop {
			out = append(out, c.asOut(cmp.Or(c.StopLetter, c.Indicator)))
		}
	}
	return out
}

// maxStopIDs is the most stops TfL's /StopPoint/{ids} takes in one GET: it
// answers 21 with 400 (checkpoint 11.2's F7).
const maxStopIDs = 20

// stopDetailsTool gives each of the stops asked for, by id, in the order
// asked, from /StopPoint/{ids}, asked maxStopIDs at a time: its name, its
// letter, the way it's towards (its Towards property) and its routes; and,
// for a stop pair or cluster, its stops (groupStops), from the same answer.
func (s *settings) stopDetailsTool(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	var x struct {
		IDs []string `json:"ids"`
	}
	if err := decodeInput("stop_details", in, &x); err != nil {
		return nil, err
	}
	if len(x.IDs) == 0 || slices.Contains(x.IDs, "") {
		return nil, fmt.Errorf("stop_details: input: \"ids\" is required")
	}
	var stops []stopPoint
	for batch := range slices.Chunk(x.IDs, maxStopIDs) {
		some, err := s.stopPoints(ctx, batch)
		if err != nil {
			return nil, err
		}
		stops = append(stops, some...)
	}
	out := make([]stopOut, 0, len(stops))
	for _, id := range x.IDs {
		i := slices.IndexFunc(stops, func(st stopPoint) bool { return st.NaptanID == id })
		if i < 0 {
			continue
		}
		o := stops[i].asOut(stops[i].StopLetter)
		o.Stops = stops[i].groupStops()
		out = append(out, o)
	}
	return json.Marshal(out)
}

// stopPoints are the stops /StopPoint/{ids} gives for ids, in TfL's order.
func (s *settings) stopPoints(ctx context.Context, ids []string) ([]stopPoint, error) {
	body, err := s.get(ctx, "/StopPoint/"+linePath(ids), nil)
	if err != nil {
		return nil, err
	}
	var stops []stopPoint
	if err := json.Unmarshal(body, &stops); err != nil {
		// TfL answers a single stop as an object, not a list.
		var one stopPoint
		if json.Unmarshal(body, &one) != nil {
			return nil, fmt.Errorf("stop_details: %w", err)
		}
		stops = []stopPoint{one}
	}
	return stops, nil
}

// statusTool gives the lines' status.
func (s *settings) statusTool(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	var x struct {
		Lines []string `json:"lines"`
	}
	if err := decodeInput("status", in, &x); err != nil {
		return nil, err
	}
	if len(x.Lines) == 0 {
		return nil, fmt.Errorf("status: input: \"lines\" is required")
	}
	ids := make([]string, len(x.Lines))
	for i, l := range x.Lines {
		ids[i] = url.PathEscape(l)
	}
	body, err := s.get(ctx, "/Line/"+strings.Join(ids, ",")+"/Status", nil)
	if err != nil {
		return nil, err
	}
	// Only what ask needs of each status: the line, the status, why, and
	// when it holds (F16).
	type period struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	type status struct {
		Line   string   `json:"line"`
		Status string   `json:"status"`
		Reason string   `json:"reason,omitempty"`
		Valid  []period `json:"valid,omitempty"`
	}
	var lines []struct {
		ID       string `json:"id"`
		Statuses []struct {
			Description string `json:"statusSeverityDescription"`
			Reason      string `json:"reason"`
			Validity    []struct {
				From string `json:"fromDate"`
				To   string `json:"toDate"`
			} `json:"validityPeriods"`
		} `json:"lineStatuses"`
	}
	if err := json.Unmarshal(body, &lines); err != nil {
		return nil, fmt.Errorf("status: %w", err)
	}
	out := []status{}
	for _, l := range lines {
		for _, st := range l.Statuses {
			s := status{Line: l.ID, Status: st.Description, Reason: st.Reason}
			for _, v := range st.Validity {
				s.Valid = append(s.Valid, period{v.From, v.To})
			}
			out = append(out, s)
		}
	}
	return json.Marshal(out)
}

// journeyTool plans a journey.
func (s *settings) journeyTool(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	var x struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := decodeInput("journey", in, &x, "from", "to"); err != nil {
		return nil, err
	}
	body, err := s.get(ctx, "/Journey/JourneyResults/"+url.PathEscape(x.From)+"/to/"+url.PathEscape(x.To), nil)
	if err != nil {
		return nil, err
	}
	var res struct {
		Journeys []struct {
			Start    string `json:"startDateTime"`
			Arrive   string `json:"arrivalDateTime"`
			Duration int    `json:"duration"`
			Legs     []struct {
				Duration    int `json:"duration"`
				Instruction struct {
					Summary string `json:"summary"`
				} `json:"instruction"`
				Departure string `json:"departureTime"`
				Arrival   string `json:"arrivalTime"`
				From      struct {
					Name string `json:"commonName"`
				} `json:"departurePoint"`
				To struct {
					Name string `json:"commonName"`
				} `json:"arrivalPoint"`
				Mode struct {
					Name string `json:"name"`
				} `json:"mode"`
			} `json:"legs"`
		} `json:"journeys"`
	}
	if err := json.Unmarshal(body, &res); err != nil {
		return nil, fmt.Errorf("journey: %w", err)
	}
	type leg struct {
		Mode      string `json:"mode"`
		Summary   string `json:"summary"`
		From      string `json:"from"`
		To        string `json:"to"`
		Departure string `json:"departure"`
		Arrival   string `json:"arrival"`
		Duration  int    `json:"duration"`
	}
	type journey struct {
		Start    string `json:"start"`
		Arrive   string `json:"arrive"`
		Duration int    `json:"duration"`
		Legs     []leg  `json:"legs"`
	}
	out := make([]journey, 0, len(res.Journeys))
	for _, j := range res.Journeys {
		legs := make([]leg, 0, len(j.Legs))
		for _, l := range j.Legs {
			legs = append(legs, leg{l.Mode.Name, l.Instruction.Summary, l.From.Name, l.To.Name, l.Departure, l.Arrival, l.Duration})
		}
		out = append(out, journey{j.Start, j.Arrive, j.Duration, legs})
	}
	return json.Marshal(out)
}
