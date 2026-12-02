package tests

import "testing"

// TestUIMapTheme: the start, board and leave scenes in the map theme against their goldens, drawn with
// Montserrat 20 and 14 (D28), and a tap at each action's centre giving its verb in the serial log (task 3.7,
// seam S1-14).
func TestUIMapTheme(t *testing.T) {
	runScenario(t, "map.scenario.yaml")
}

// TestUIDrawsOnlyOnChange: a scene held still draws one frame, and a blink draws once a second for 10 s, then
// stops, by the "ui: frame" lines (task 3.8, R7.7, N7).
func TestUIDrawsOnlyOnChange(t *testing.T) {
	runScenario(t, "draws.scenario.yaml")
}

// TestUIActionStrip: the off card's four buttons and the session strip's three are drawn, and a tap at each
// one's centre gives its verb in the serial log, in place of the kit's lint, which can't see a canvas (task 3.9,
// D25).
func TestUIActionStrip(t *testing.T) {
	runScenario(t, "strip.scenario.yaml")
}
