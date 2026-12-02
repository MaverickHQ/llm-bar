package weather

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// hourly is the weather.hourly poll source: a place's forecast, hour by
// hour, for today and tomorrow: temperature and the chance of rain.
type hourly struct {
	base, lat, lon string
}

func newHourly(p kit.Params, _ map[string]string) (kit.Poll, error) {
	lat, err := p.Float("lat")
	if err != nil {
		return nil, err
	}
	if lat < -90 || lat > 90 {
		return nil, &kit.FieldError{Field: "lat", Err: fmt.Errorf("want a latitude from -90 to 90: %v", lat)}
	}
	lon, err := p.Float("lon")
	if err != nil {
		return nil, err
	}
	if lon < -180 || lon > 180 {
		return nil, &kit.FieldError{Field: "lon", Err: fmt.Errorf("want a longitude from -180 to 180: %v", lon)}
	}
	base, err := baseURL(p)
	if err != nil {
		return nil, err
	}
	return &hourly{
		base: base,
		lat:  strconv.FormatFloat(lat, 'f', -1, 64),
		lon:  strconv.FormatFloat(lon, 'f', -1, 64),
	}, nil
}

// Request asks for the place's own timezone (auto), so the forecast's hours
// are its local hours.
func (h *hourly) Request(ctx context.Context) (*http.Request, error) {
	q := url.Values{
		"latitude":      {h.lat},
		"longitude":     {h.lon},
		"hourly":        {"temperature_2m,precipitation_probability"},
		"timezone":      {"auto"},
		"forecast_days": {"2"},
	}
	return http.NewRequestWithContext(ctx, http.MethodGet, h.base+"/v1/forecast?"+q.Encode(), nil)
}

// Decode gives a signal for each hour that hasn't ended at at, which expires
// when the hour ends. Its facts are the local time as Open-Meteo gives it
// ("2026-10-31T23:00"), the temperature in °C and the chance of rain in %.
// The local times are read in the timezone the answer names, so an hour
// either side of a clock change is still the right hour.
func (h *hourly) Decode(body []byte, at time.Time) ([]kit.Signal, error) {
	var r struct {
		Timezone  string `json:"timezone"`
		UTCOffset int    `json:"utc_offset_seconds"`
		Hourly    struct {
			Time []string   `json:"time"`
			Temp []*float64 `json:"temperature_2m"`
			Rain []*int64   `json:"precipitation_probability"`
		} `json:"hourly"`
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return nil, fmt.Errorf("weather.hourly: %w", err)
	}
	hr := r.Hourly
	if len(hr.Temp) != len(hr.Time) || len(hr.Rain) != len(hr.Time) {
		return nil, fmt.Errorf("weather.hourly: %d times, %d temperatures and %d chances of rain", len(hr.Time), len(hr.Temp), len(hr.Rain))
	}
	loc, err := time.LoadLocation(r.Timezone)
	if err != nil || r.Timezone == "" {
		loc = time.FixedZone(r.Timezone, r.UTCOffset)
	}
	var sigs []kit.Signal
	for i, ts := range hr.Time {
		start, err := time.ParseInLocation("2006-01-02T15:04", ts, loc)
		if err != nil {
			return nil, fmt.Errorf("weather.hourly: time %q: %w", ts, err)
		}
		end := start.Add(time.Hour)
		if !end.After(at) || hr.Temp[i] == nil || hr.Rain[i] == nil {
			continue
		}
		sigs = append(sigs, kit.Signal{
			Kind: "weather.hourly", Key: "weather:hourly:" + h.lat + "," + h.lon + ":" + ts,
			At: at, Expires: end.UTC(), Sensitivity: kit.Public,
			Facts: map[string]any{"time": ts, "temperature": *hr.Temp[i], "precipitation_probability": *hr.Rain[i]},
		})
	}
	return sigs, nil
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
