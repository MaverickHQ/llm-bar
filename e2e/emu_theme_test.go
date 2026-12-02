package e2e

import (
	"fmt"
	"image"
	"testing"
	"time"
)

// TestEmuThemeSwitch (S1-10, R6.4): the device shows the off screen in
// platform, the profile's theme. The profile's theme changes to map, and
// `ctl reload`, as the setup page does after a save (D32), has serve send
// the device a setup naming it. The firmware redraws in map within 1 s of
// the reload, without a restart: the screen is the map's paper (#f6f4ee),
// where it was platform's dark background and amber's unlit dots.
//
// The time runs from the reload's request to the first screenshot drawn in
// map, so it holds serve's reload, the line's way to the device and its
// redraw, and up to one screenshot's time over.
func TestEmuThemeSwitch(t *testing.T) {
	e, r := pairedOffServing(t, func(r *rig) []string { return []string{"--profile", r.emuProfile(t, "platform")} })
	if got := themeOf(e.shot(t)); got != "platform" {
		t.Fatalf("before the reload, the screen is drawn in %s; want platform, the profile's", got)
	}

	at := r.setTheme(t, "map")
	for themeOf(e.shot(t)) != "map" {
		if time.Since(at) > 5*time.Second {
			t.Fatalf("5 s after the reload with theme map, the screen isn't drawn in map")
		}
	}
	took := time.Since(at)
	if took > time.Second {
		t.Errorf("the reload with theme map took %v to redraw in map; want at most 1 s (R6.4)", took)
	}
	t.Logf("redrawn in map %v after the reload", took)
}

// TestEmuMapPaintsButtons (S1-10; R6.2, R6.3, R7.5): the shipped firmware,
// in map, paints the start screen's buttons, as the map painter's header
// says (paint_map.c): a primary button is a block of the primary ink, its
// label in the paper's colour, and any other is an outline in the button
// ink, 2 px wide, round-cornered, 2 px inside its target. Map's primary and
// button inks are both #1b1b22, and its paper #f6f4ee (theme.c, the
// approved mockup's palette).
//
// The targets are the start scene's, the same in every theme
// (device/test_host/goldens/platform/start.txt): 30 min, the primary, at dot
// (12, 29), 41 × 14; 1 h at (55, 29), 30 × 14. So, in panel pixels, 30 min's
// block runs from x 50, and 1 h's outline from x 222 to 223, each over y 118
// to 169; at y 144, the middle, x 58 is in 30 min's block, left of its
// label, x 222 is 1 h's outline, and x 230 is paper inside it.
//
// The shipped sdkconfig.defaults leaves LVGL's complex drawing off
// (CONFIG_LV_DRAW_SW_COMPLEX), to save flash for N6, and without it LVGL
// draws neither a round corner nor a border, so the painter mustn't ask for
// either.
func TestEmuMapPaintsButtons(t *testing.T) {
	e, r := pairedOffServing(t, func(r *rig) []string { return []string{"--profile", r.emuProfile(t, "platform")} })
	at := r.setTheme(t, "map")
	e.waitTheme(t, "map", 5*time.Second)
	time.Sleep(time.Until(at.Add(creditsFor)))
	e.must(t, "wait", e.id, "--idle", "300", "--timeout", "5000")
	// The reload's setup can reach the device a little after the reload was
	// asked for, and its credits hold the screen for 3 s from then, so
	// screenshots are taken until one shows the buttons, for at most 5 s, as
	// matchGolden does; the last one's checks are the test's.
	var failed []string
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		if failed = mapButtons(e.shot(t)); len(failed) == 0 || time.Now().After(deadline) {
			break
		}
	}
	for _, f := range failed {
		t.Error(f)
	}
}

// mapButtons checks a screenshot of the map's start screen at
// TestEmuMapPaintsButtons' points, and gives what each it fails is.
func mapButtons(img image.Image) []string {
	px := func(x, y int) (uint32, uint32, uint32) {
		r, g, b, _ := img.At(img.Bounds().Min.X+x, img.Bounds().Min.Y+y).RGBA()
		return r >> 8, g >> 8, b >> 8
	}
	ink := func(x, y int) bool { r, g, b := px(x, y); return r < 0x40 && g < 0x40 && b < 0x40 }
	paper := func(x, y int) bool { r, g, b := px(x, y); return r > 200 && g > 200 && b > 200 }
	var failed []string
	for _, c := range []struct {
		what string
		x, y int
		want func(x, y int) bool
		is   string
	}{
		{"30 min's block, left of its label", 58, 144, ink, "the primary ink"},
		{"1 h's outline, on its left", 222, 144, ink, "the button ink"},
		{"inside 1 h's outline", 230, 144, paper, "paper"},
	} {
		if !c.want(c.x, c.y) {
			r, g, b := px(c.x, c.y)
			failed = append(failed, fmt.Sprintf("at (%d, %d), %s, the map's start screen is #%02x%02x%02x; want %s", c.x, c.y, c.what, r, g, b, c.is))
		}
	}
	return failed
}
