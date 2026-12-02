// Package demo is the demo morning (phase 3's R15, design D54): the made-up
// morning `llm-bar demo` shows the paired bar through the running serve.
// It's the scenes' sample (testdata/screens/README.md §The morning): Monday
// 2 November 2026 at 07:42, the 453 to Marylebone and the 88 to Camden
// Town at the example's stop, the Victoria good and the Central with minor
// delays.
//
// serve runs the app's example on it: its sources fetch from a Server, on
// 127.0.0.1, which answers TfL's and Open-Meteo's paths from memory, as
// internal/fixturesrv answers them from files; and its ops ask Script's
// fake LLM. So the demo makes no request beyond loopback, spends nothing,
// and reads and writes no file (N8).
package demo

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"
)

// Morning is the demo's clock at its start: 07:42 on Monday 2 November
// 2026, in loc, the app's timezone (UTC if nil). In London that's 07:42
// GMT, the scenes' time 1793605320.
func Morning(loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	return time.Date(2026, time.November, 2, 7, 42, 0, 0, loc)
}

// script is the demo's fake LLM (internal/fakellm's JSONL): each op's one
// answer, for any input.
//
//go:embed llm.jsonl
var script []byte

// Script is the demo's fake LLM script, for internal/fakellm's Parse.
func Script() []byte { return append([]byte(nil), script...) }

// A route is one of the morning's bus routes at the stop: its buses come
// every every from first after the morning's start, to its destination.
type route struct {
	line, destination, plate string
	first, every             time.Duration
}

// routes are the morning's buses (the scenes' board): at 07:42 the 453 is
// due in 8 min and, with the example's walk of 4 min and margin of 1, leaves
// in 3; the 88 is due in 14 and leaves in 9. Each is half a minute past the
// minute, so the board reads so for half a minute.
var routes = []route{
	{line: "453", destination: "Marylebone", plate: "LTZ", first: 8*time.Minute + 30*time.Second, every: 10 * time.Minute},
	{line: "88", destination: "Camden Town", plate: "BD", first: 14*time.Minute + 30*time.Second, every: 12 * time.Minute},
}

// ahead is how far ahead the stop's predictions go, as TfL's do.
const ahead = 30 * time.Minute

// span is how long after the morning's start the buses run.
const span = 4 * time.Hour

// A Server answers the demo's sources on 127.0.0.1 until Close.
type Server struct {
	// URL is where it listens, http://127.0.0.1:<port>, with no slash at
	// the end: the demo app's sources' base_url.
	URL string

	start time.Time        // the morning's start
	now   func() time.Time // the demo's clock
	srv   *http.Server
}

// Start serves the morning that starts at start, read at now, the demo's
// clock, on 127.0.0.1 at a free port.
func Start(start time.Time, now func() time.Time) (*Server, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("demo: %w", err)
	}
	s := &Server{URL: "http://" + l.Addr().String(), start: start, now: now}
	s.srv = &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second}
	go s.srv.Serve(l)
	return s, nil
}

// Close stops the server.
func (s *Server) Close() { s.srv.Close() }

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "demo: GET only", http.StatusMethodNotAllowed)
		return
	}
	body, err := s.answer(r.URL.Path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(body)
}

// errNotFound is a path the demo has no answer for.
var errNotFound = errors.New("demo: no such path")

// answer is the body for path, at the demo's clock now.
func (s *Server) answer(path string) ([]byte, error) {
	now := s.now()
	parts := strings.Split(strings.Trim(path, "/"), "/")
	switch {
	case len(parts) == 3 && parts[0] == "StopPoint" && parts[2] == "Arrivals":
		return json.Marshal(s.arrivals(parts[1], now))
	case len(parts) == 3 && parts[0] == "Line" && parts[2] == "Status":
		return json.Marshal(lineStatuses(strings.Split(parts[1], ",")))
	case len(parts) == 3 && parts[0] == "Line" && parts[2] == "Disruption":
		return json.Marshal(disruptions(strings.Split(parts[1], ",")))
	case len(parts) == 3 && parts[0] == "Vehicle" && parts[2] == "Arrivals":
		return []byte("[]"), nil
	case path == "/v1/forecast":
		return json.Marshal(s.forecast())
	}
	return nil, errNotFound
}

// A prediction is one of TfL's arrivals, as the tfl pack reads it.
type prediction struct {
	VehicleID       string `json:"vehicleId"`
	NaptanID        string `json:"naptanId"`
	PlatformName    string `json:"platformName"`
	LineName        string `json:"lineName"`
	DestinationName string `json:"destinationName"`
	ExpectedArrival string `json:"expectedArrival"`
	TimeToStation   int64  `json:"timeToStation"`
}

// arrivals are the stop's predictions at now: each route's buses expected
// from now to ahead.
func (s *Server) arrivals(stop string, now time.Time) []prediction {
	ps := []prediction{}
	for _, rt := range routes {
		for i, at := 0, s.start.Add(rt.first); at.Before(s.start.Add(span)); i, at = i+1, at.Add(rt.every) {
			due := at.Sub(now)
			if due < 0 || due > ahead {
				continue
			}
			ps = append(ps, prediction{
				VehicleID:       fmt.Sprintf("%s%04d", rt.plate, 1200+i),
				NaptanID:        stop,
				PlatformName:    "RC",
				LineName:        rt.line,
				DestinationName: rt.destination,
				ExpectedArrival: at.UTC().Format(time.RFC3339),
				TimeToStation:   int64(due / time.Second),
			})
		}
	}
	return ps
}

// A lineStatus is one tube line's status, as TfL's /Line/{ids}/Status
// gives it.
type lineStatus struct {
	ID       string            `json:"id"`
	Name     string            `json:"name"`
	Statuses []lineStatusEntry `json:"lineStatuses"`
}

// A lineStatusEntry is one of a lineStatus's statuses.
type lineStatusEntry struct {
	Severity    int64  `json:"statusSeverity"`
	Description string `json:"statusSeverityDescription"`
	Reason      string `json:"reason,omitempty"`
}

// goodService is the status of a tube line that tube doesn't hold.
var goodService = lineStatusEntry{Severity: 10, Description: "Good Service"}

// tube are the morning's tube lines that aren't good: the Central's minor
// delays (the scenes' tube row). Any other line asked for has goodService.
var tube = map[string]lineStatusEntry{
	"central": {9, "Minor Delays", "Central Line: Minor delays due to an earlier signal failure at Holborn. GOOD SERVICE on the rest of the line."},
}

// A disruption is one of TfL's /Line/{ids}/Disruption, as the tfl pack reads
// it.
type disruption struct {
	Category    string `json:"category"`
	Type        string `json:"type"`
	Description string `json:"description"`
	Created     string `json:"created"`
	LastUpdate  string `json:"lastUpdate"`
}

// disruptions are the morning's disruptions on ids: the Central's minor
// delays, if it's asked for, which the demo's script triages as the scenes'
// notice ("Central: minor delays"), so the demo's triage runs, on its
// script (6a.4's review). The buses have none.
func disruptions(ids []string) []disruption {
	out := []disruption{}
	for _, id := range ids {
		if st, ok := tube[id]; ok {
			out = append(out, disruption{
				Category: "RealTime", Type: "routeInfo", Description: st.Reason,
				Created: "2026-11-02T06:58:00Z", LastUpdate: "2026-11-02T07:31:00Z",
			})
		}
	}
	return out
}

// lineStatuses are ids' statuses on the morning.
func lineStatuses(ids []string) []lineStatus {
	out := make([]lineStatus, 0, len(ids))
	for _, id := range ids {
		st, ok := tube[id]
		if !ok {
			st = goodService
		}
		out = append(out, lineStatus{ID: id, Name: titled(id), Statuses: []lineStatusEntry{st}})
	}
	return out
}

// titled is a line's id as its name: "victoria" is "Victoria",
// "waterloo-city" "Waterloo City".
func titled(id string) string {
	words := strings.Split(id, "-")
	for i, w := range words {
		if w != "" {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// A forecastJSON is Open-Meteo's hourly forecast, as the weather pack reads
// it.
type forecastJSON struct {
	Timezone  string `json:"timezone"`
	UTCOffset int    `json:"utc_offset_seconds"`
	Hourly    struct {
		Time []string  `json:"time"`
		Temp []float64 `json:"temperature_2m"`
		Rain []int64   `json:"precipitation_probability"`
	} `json:"hourly"`
}

// forecast is the morning's day and the next, hour by hour, in its
// timezone: 9 to 10 °C, and rain likely from 17:00 (the scenes' brief, "9-10C,
// rain 80% at 17:00").
func (s *Server) forecast() forecastJSON {
	var f forecastJSON
	f.Timezone = s.start.Location().String()
	_, f.UTCOffset = s.start.Zone()
	day := time.Date(s.start.Year(), s.start.Month(), s.start.Day(), 0, 0, 0, 0, s.start.Location())
	for h := range 48 {
		at := day.Add(time.Duration(h) * time.Hour)
		hour := h % 24
		temp, rain := 9.0, int64(10)
		if hour >= 10 && hour < 20 {
			temp = 10
		}
		if hour >= 17 && hour < 22 {
			rain = 80
		}
		f.Hourly.Time = append(f.Hourly.Time, at.Format("2006-01-02T15:04"))
		f.Hourly.Temp = append(f.Hourly.Temp, temp)
		f.Hourly.Rain = append(f.Hourly.Rain, rain)
	}
	return f
}
