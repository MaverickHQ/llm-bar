package weather_test

import (
	"slices"
	"testing"
)

// TestWeatherCredit (S1-3): the weather pack declares Open-Meteo's credit,
// which its CC BY 4.0 licence requires wherever its data is shown (D13,
// R9.10), and registers its source and template.
func TestWeatherCredit(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r := registry()
	if c, _ := r.Credit("weather"); c != "Weather: Open-Meteo, CC BY 4.0" { // phase 2's R14.2 (11.2's F11)
		t.Errorf("credit %q; want \"Weather: Open-Meteo, CC BY 4.0\"", c)
	}
	for _, tc := range []struct {
		what      string
		got, want []string
	}{
		{"credits", r.Credits(), []string{"weather"}},
		{"sources", r.Sources(), []string{"weather.hourly"}},
		{"templates", r.Templates(), []string{"weather.brief"}},
		{"processors", r.Processors(), nil},
		{"tools", r.Tools(), nil},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Errorf("%s: %q; want %q", tc.what, tc.got, tc.want)
		}
	}
}
