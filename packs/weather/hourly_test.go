package weather_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/weather"
)

// registry is a registry holding the weather pack.
func registry() *kit.Registry {
	var r kit.Registry
	weather.Register(&r)
	return &r
}

// hourly fetches the weather.hourly source once from fixturesrv, which
// answers /v1/forecast with the recorded Open-Meteo forecast, and decodes it
// at at, from source "weather".
func hourly(t *testing.T, at time.Time) ([]kit.Signal, []fixturesrv.Request) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	srv, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	srv.Script("/v1/forecast", fixturesrv.Reply{File: "openmeteo/hourly.json"})

	def, ok := registry().Source("weather.hourly")
	if !ok {
		t.Fatal("no source weather.hourly registered")
	}
	if def.Kind != kit.KindPoll || def.Poll == nil || def.Ceiling != kit.Show {
		t.Fatalf("weather.hourly: kind %q, ceiling %v; want a poll source, ceiling show", def.Kind, def.Ceiling)
	}
	// lat and lon as TOML gives the example app's: floats.
	src, err := def.Poll(kit.Params{"lat": 51.515, "lon": -0.141, "base_url": srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	req, err := src.Request(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %s, %v", req.URL, resp.Status, err)
	}
	sigs, err := src.Decode(body, at)
	if err != nil {
		t.Fatal(err)
	}
	for i := range sigs {
		sigs[i].Source = "weather"
	}
	return sigs, srv.Requests()
}

// TestWeatherSourceEmitsHourlySignals (S1-2): the weather source asks
// Open-Meteo for the place's hourly temperature and chance of rain, and
// gives one signal for each hour that hasn't ended, which expires when the
// hour does. From testdata/openmeteo/hourly.json, by hand: 48 hours from
// 2026-10-31 00:00 in Europe/London (GMT that day), so at 23:15 the hours
// from 23:00 on are 25; the first is 10.3 °C and 0%, the last (1 November
// 23:00) 10.4 °C and 8%.
func TestWeatherSourceEmitsHourlySignals(t *testing.T) {
	at := time.Date(2026, 10, 31, 23, 15, 0, 0, time.UTC)
	sigs, reqs := hourly(t, at)

	if len(reqs) != 1 || reqs[0].Method != "GET" || reqs[0].Path != "/v1/forecast" {
		t.Fatalf("fixturesrv saw %+v; want one GET /v1/forecast", reqs)
	}
	q, err := url.ParseQuery(reqs[0].Query)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"latitude": "51.515", "longitude": "-0.141",
		"hourly":   "temperature_2m,precipitation_probability",
		"timezone": "auto", "forecast_days": "2",
	} {
		if q.Get(k) != v {
			t.Errorf("query %s is %q; want %q (the query: %s)", k, q.Get(k), v, reqs[0].Query)
		}
	}

	if len(sigs) != 25 {
		t.Fatalf("%d signals; want 25, 23:00 on 31 October to 23:00 on 1 November", len(sigs))
	}
	keys := map[string]bool{}
	for _, s := range sigs {
		if s.Kind != "weather.hourly" || !s.At.Equal(at) || s.Sensitivity != kit.Public || keys[s.Key] {
			t.Errorf("%s: kind %q at %v, %q; want weather.hourly at %v, public, a key of its own", s.Key, s.Kind, s.At, s.Sensitivity, at)
		}
		keys[s.Key] = true
	}
	for _, w := range []struct {
		i       int
		time    string
		temp    float64
		rain    int64
		expires time.Time
	}{
		{0, "2026-10-31T23:00", 10.3, 0, time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)},
		{23, "2026-11-01T22:00", 10.5, 3, time.Date(2026, 11, 1, 23, 0, 0, 0, time.UTC)},
		{24, "2026-11-01T23:00", 10.4, 8, time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)},
	} {
		s := sigs[w.i]
		if s.Facts["time"] != w.time || s.Facts["temperature"] != w.temp || s.Facts["precipitation_probability"] != w.rain || !s.Expires.Equal(w.expires) {
			t.Errorf("signal %d: facts %v, expires %v; want time %s, %v °C, %d%%, expires %v", w.i, s.Facts, s.Expires, w.time, w.temp, w.rain, w.expires)
		}
	}
}
