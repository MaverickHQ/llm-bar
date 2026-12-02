package tfl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// A prediction is one entry of /StopPoint/{id}/Arrivals: the fields the pack
// uses.
type prediction struct {
	VehicleID       string `json:"vehicleId"`
	NaptanID        string `json:"naptanId"`
	PlatformName    string `json:"platformName"` // a bus stop's letter, such as "RC"
	LineName        string `json:"lineName"`
	DestinationName string `json:"destinationName"`
	ExpectedArrival string `json:"expectedArrival"`
	TimeToStation   int64  `json:"timeToStation"`
}

// arrivals is the tfl.arrivals poll source: the predictions at one stop, or
// with places (phase 2's R10.2, D36) at each place's stop, one GET each,
// merged (placeArrivals): the live TfL answers a list of stops,
// /StopPoint/{a},{b}/Arrivals, with 404 (checkpoint 11.2's F9).
type arrivals struct {
	base, stop, key string
	// stops are the places' stops, in their names' order; nil with stop.
	stops []string
}

// placeArrivals is arrivals with places: a kit.Fanout, one GET a place.
type placeArrivals struct{ *arrivals }

func newArrivals(p kit.Params, secrets map[string]string) (kit.Poll, error) {
	base, err := baseURL(p)
	if err != nil {
		return nil, err
	}
	a := &arrivals{base: base, key: appKey(secrets)}
	if p.Has("places") {
		places, err := placesOf(p)
		if err != nil {
			return nil, err
		}
		for _, pl := range places {
			a.stops = append(a.stops, pl.stop)
		}
		return placeArrivals{a}, nil
	}
	if a.stop, err = p.String("stop"); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *arrivals) Request(ctx context.Context) (*http.Request, error) {
	return a.request(ctx, a.stop)
}

func (a *arrivals) request(ctx context.Context, stop string) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, keyed(a.base+"/StopPoint/"+url.PathEscape(stop)+"/Arrivals", a.key), nil)
}

// Request isn't how a poll of places fetches: the runtime calls Requests.
func (placeArrivals) Request(context.Context) (*http.Request, error) {
	return nil, errors.New("tfl.arrivals: a poll of places makes one request a place")
}

// Requests are one GET for each place's stop, in the places' order.
func (a placeArrivals) Requests(ctx context.Context) ([]*http.Request, error) {
	reqs := make([]*http.Request, 0, len(a.stops))
	for _, stop := range a.stops {
		req, err := a.request(ctx, stop)
		if err != nil {
			return nil, err
		}
		reqs = append(reqs, req)
	}
	return reqs, nil
}

// DecodeAll is the places' predictions, merged in the places' order, as
// Decode gives them.
func (a placeArrivals) DecodeAll(bodies [][]byte, at time.Time) ([]kit.Signal, error) {
	var all []prediction
	for _, body := range bodies {
		var ps []prediction
		if err := json.Unmarshal(body, &ps); err != nil {
			return nil, fmt.Errorf("tfl.arrivals: %w", err)
		}
		all = append(all, ps...)
	}
	return a.decode(all, at)
}

func (a *arrivals) Decode(body []byte, at time.Time) ([]kit.Signal, error) {
	var ps []prediction
	if err := json.Unmarshal(body, &ps); err != nil {
		return nil, fmt.Errorf("tfl.arrivals: %w", err)
	}
	return a.decode(ps, at)
}

// decode is the predictions ps, fetched at at, as signals.
func (a *arrivals) decode(ps []prediction, at time.Time) ([]kit.Signal, error) {
	sigs := make([]kit.Signal, 0, len(ps))
	for _, p := range ps {
		if p.VehicleID == "" {
			continue // it can't be keyed; the rest of the poll stands (F30)
		}
		stop := a.stop
		if a.stops != nil {
			// Several stops: each prediction names its own.
			if !slices.Contains(a.stops, p.NaptanID) {
				return nil, fmt.Errorf("tfl.arrivals: a prediction at %q, not one of the places' stops", p.NaptanID)
			}
			stop = p.NaptanID
		}
		sigs = append(sigs, kit.Signal{
			Kind:        "tfl.arrivals",
			Key:         arrivalPrefix + stop + ":" + p.VehicleID,
			At:          at,
			Sensitivity: kit.Public,
			Facts: map[string]any{
				"vehicleId":       p.VehicleID,
				"platformName":    letter(p.PlatformName),
				"lineName":        p.LineName,
				"destinationName": p.DestinationName,
				"expectedArrival": p.ExpectedArrival,
				"timeToStation":   p.TimeToStation,
			},
		})
	}
	if a.stops != nil {
		sigs = append(sigs, pollSignal(a.stops, at, len(ps)))
	}
	return sigs, nil
}

// letter is a stop's letter from a prediction's platformName: "" for TfL's
// "null", which it sends at a stop with no letter (checkpoint 11.2's F6).
func letter(platformName string) string {
	if platformName == "null" {
		return ""
	}
	return platformName
}

// pollPrefix is the key prefix of a poll's signal, tfl:poll:<stops>.
const pollPrefix = "tfl:poll:"

// pollSignal is the signal that ends a poll of stops at at, which gave n
// predictions. With places, the arrivals source gives it after the poll's
// arrivals: the pipeline takes a poll's signals one at a time, so leave_by
// weighs the board's rows once it has them all (phase 2's R10.3). It's the
// poll's end (kit.Signal.PollEnd), so a row the next poll doesn't propose is
// cleared then (ADR 0021's decision 4).
func pollSignal(stops []string, at time.Time, n int) kit.Signal {
	return kit.Signal{
		Kind: "tfl.poll", Key: pollPrefix + strings.Join(stops, ","), At: at, Sensitivity: kit.Public,
		Facts: map[string]any{"arrivals": int64(n)}, PollEnd: true,
	}
}

// appKey is the TfL app_key in the pack's secrets, or "" (R2.10, D14).
func appKey(secrets map[string]string) string { return secrets["app_key"] }

// keyed is u with key, if there is one, as its app_key query parameter, the
// way TfL takes it. Nothing may print the URL it makes.
func keyed(u, key string) string {
	if key == "" {
		return u
	}
	sep := "?"
	if strings.Contains(u, "?") {
		sep = "&"
	}
	return u + sep + "app_key=" + url.QueryEscape(key)
}

// baseURL is the source's base_url, or the pack's default, with no slash at
// the end.
func baseURL(p kit.Params) (string, error) {
	if !p.Has("base_url") {
		return DefaultBaseURL, nil
	}
	s, err := p.String("base_url")
	if err != nil {
		return "", err
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", &kit.FieldError{Field: "base_url", Err: fmt.Errorf("want an http or https URL: %q", s)}
	}
	return strings.TrimRight(s, "/"), nil
}
