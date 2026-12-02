package e2e

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/tools/dotfont"
)

// Phase 2's firmware draws every screen but a pairing's confirmation on one
// canvas (D22), so the kit's `lcd349 wait --text` and its lint can't see what
// it shows (D25). These helpers read the screen as the host tests do, as dots
// (design §The dot text): a screenshot in a dot theme is 160 × 43 dots of
// 4 × 4 px, and text is found in it by drawing the string in the dot fonts
// (device/main/ui/fonts, the approved mockup's glyphs) and looking for it. The
// fonts are read with tools/dotfont, not the firmware's layout, so what the
// screen says is checked by a second reading of the glyphs, not by the code
// that drew them.

// The screen in dots.
const (
	dotsW  = 160
	dotsH  = 43
	dotPx  = 4
	panelW = dotsW * dotPx
	panelH = dotsH * dotPx
)

// A dotScreen is a screenshot read as dots: lit[y][x], and each lit dot's
// colour as the panel shows it.
type dotScreen struct {
	lit [dotsH][dotsW]bool
	rgb [dotsH][dotsW]uint32
}

// readDots reads a dot theme's screenshot. A lit dot fills its 4 × 4 but its
// corners, and an unlit one shows the background at its edges and the
// theme's unlit colour in its middle 2 × 2 (D27): so a dot is lit when the
// pixel at its left edge, one down, is the same as the one beside it.
func readDots(img image.Image) (*dotScreen, error) {
	b := img.Bounds()
	if b.Dx() != panelW || b.Dy() != panelH {
		return nil, fmt.Errorf("the screenshot is %v, not %d × %d", b, panelW, panelH)
	}
	px := func(x, y int) uint32 {
		r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
		return (r>>8)<<16 | (g>>8)<<8 | bl>>8
	}
	s := &dotScreen{}
	for y := range dotsH {
		for x := range dotsW {
			edge, mid := px(x*dotPx, y*dotPx+1), px(x*dotPx+1, y*dotPx+1)
			s.lit[y][x] = edge == mid
			if s.lit[y][x] {
				s.rgb[y][x] = mid
			}
		}
	}
	return s, nil
}

// String is the screen as dot text, each colour a letter, for a failure's
// message.
func (s *dotScreen) String() string {
	letters := map[uint32]byte{}
	var legend []string
	var b strings.Builder
	for y := range dotsH {
		for x := range dotsW {
			if !s.lit[y][x] {
				b.WriteByte('.')
				continue
			}
			c, ok := letters[s.rgb[y][x]]
			if !ok {
				c = byte('a' + len(letters)%26)
				letters[s.rgb[y][x]] = c
				legend = append(legend, fmt.Sprintf("%c=#%06x", c, s.rgb[y][x]))
			}
			b.WriteByte(c)
		}
		b.WriteByte('\n')
	}
	return "legend: " + strings.Join(legend, " ") + "\n" + b.String()
}

// A spot is where a text is on the screen, in dots.
type spot struct{ x, y, w, h int }

// centre is the spot's middle in panel pixels, for `lcd349 touch tap`.
func (p spot) centre() (int, int) {
	return dotPx*(p.x+p.w/2) + dotPx/2, dotPx*(p.y+p.h/2) + dotPx/2
}

var (
	fontsOnce sync.Once
	fonts     *dotfont.Set
	fontsErr  error
)

func dotFonts(t *testing.T) *dotfont.Set {
	t.Helper()
	fontsOnce.Do(func() { fonts, fontsErr = dotfont.Load(filepath.Join("..", dotfont.FontsDir)) })
	if fontsErr != nil {
		t.Fatal(fontsErr)
	}
	return fonts
}

// A drawn text is a string set in one of the dot fonts, at a scale (2 for
// huge): which dots its glyphs light, and which they leave dark inside the
// cap.
type drawn struct {
	w, cap int
	on     [][2]int // lit by a glyph
	off    [][2]int // dark between and inside glyphs, within the cap
}

// draw sets text in f at scale k, as the dot painter does: each glyph from the
// cap's top, then the font's gap.
func draw(f *dotfont.Font, text string, k int) drawn {
	d := drawn{cap: f.Cap * k}
	x := 0
	for i, r := range []rune(text) {
		if f.Upper && r >= 'a' && r <= 'z' {
			r -= 'a' - 'A'
		}
		g, ok := f.Glyphs[r]
		if !ok {
			g = f.Glyphs[f.Fallback]
		}
		for j, row := range g.Rows {
			for c := range g.W {
				for dy := range k {
					for dx := range k {
						at := [2]int{x + c*k + dx, j*k + dy}
						if row[c] == '#' {
							d.on = append(d.on, at)
						} else if j < f.Cap {
							d.off = append(d.off, at)
						}
					}
				}
			}
		}
		x += g.W * k
		if i < len([]rune(text))-1 {
			for c := range f.Gap * k {
				for j := range d.cap {
					d.off = append(d.off, [2]int{x + c, j})
				}
			}
			x += f.Gap * k
		}
	}
	d.w = x
	return d
}

// at is whether d is drawn with its top-left at (x, y), lit on dark, or cut
// out of a lit block (a badge, a primary button), with a dark or a lit
// column either side of it in its cap. That's only the font's gap, which a
// button's label may have to its outline, so a text can be found as the end
// of a longer word: look for whole words.
func (s *dotScreen) at(d drawn, x, y int, cut bool) bool {
	is := func(dx, dy int, lit bool) bool {
		px, py := x+dx, y+dy
		if px < 0 || py < 0 || px >= dotsW || py >= dotsH {
			return !lit // off the screen is dark
		}
		return s.lit[py][px] == lit
	}
	for _, p := range d.on {
		if !is(p[0], p[1], !cut) {
			return false
		}
	}
	for _, p := range d.off {
		if !is(p[0], p[1], cut) {
			return false
		}
	}
	for j := range d.cap {
		if !is(-1, j, cut) || !is(d.w, j, cut) {
			return false
		}
	}
	return true
}

// A style is a dot font at a scale.
type style struct {
	f *dotfont.Font
	k int
}

// find gives every spot text is drawn at, in the small, big or huge font,
// lit or cut out.
func (s *dotScreen) find(t *testing.T, text string) []spot {
	t.Helper()
	fs := dotFonts(t)
	return s.findIn(text, style{fs.Small, 1}, style{fs.Big, 1}, style{fs.Big, 2})
}

// findSmall gives every spot text is drawn at in the small dot font, as a
// title is, and since ADR 0021's decision 1 a notice's, brief's or answer's
// lines.
func (s *dotScreen) findSmall(t *testing.T, text string) []spot {
	t.Helper()
	return s.findIn(text, style{dotFonts(t).Small, 1})
}

// findIn gives every spot text is drawn at in the styles, lit or cut out.
func (s *dotScreen) findIn(text string, styles ...style) []spot {
	var found []spot
	for _, style := range styles {
		d := draw(style.f, text, style.k)
		for y := 0; y+d.cap <= dotsH; y++ {
			for x := 0; x+d.w <= dotsW; x++ {
				for _, cut := range []bool{false, true} {
					if s.at(d, x, y, cut) {
						found = append(found, spot{x, y, d.w, d.cap})
					}
				}
			}
		}
	}
	return found
}

// shot takes a screenshot.
func (e *emu) shot(t *testing.T) image.Image {
	t.Helper()
	dir, err := os.MkdirTemp("", "lbdots")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "shot.png")
	e.must(t, "shot", e.id, "-o", path)
	return readPNG(t, path)
}

// readPNG decodes the PNG at path.
func readPNG(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return img
}

// shotDots takes a screenshot and reads it as dots.
func (e *emu) shotDots(t *testing.T) *dotScreen {
	t.Helper()
	s, err := readDots(e.shot(t))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The three themes (phase 2's R6.1), platform first: it's the default.
var themes = []string{"platform", "tracker", "map"}

// themeOf names the theme a screenshot is drawn in, by the approved mockup's
// palettes (design D29; mockup/assets/bar.js): map's paper is light
// (#f6f4ee); the dot themes' backgrounds are near black, and their unlit
// dots, the middle of a dot no glyph lights, are warm in platform (#21160a,
// amber's dark) and grey in tracker (#171717). The unlit colour is the most
// common middle of an unlit dot, so what the screen shows doesn't sway it;
// the panel's RGB565 rounds each colour, so channels are compared with a
// margin, never exactly.
func themeOf(img image.Image) string {
	b := img.Bounds()
	rgb := func(x, y int) [3]uint32 {
		r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
		return [3]uint32{r >> 8, g >> 8, bl >> 8}
	}
	if c := rgb(0, 0); c[0] > 200 && c[1] > 200 && c[2] > 200 {
		return "map"
	}
	count := map[[3]uint32]int{}
	var unlit [3]uint32
	for y := range dotsH {
		for x := range dotsW {
			edge, mid := rgb(x*dotPx, y*dotPx+1), rgb(x*dotPx+1, y*dotPx+1)
			if edge != mid {
				count[mid]++
				if count[mid] > count[unlit] {
					unlit = mid
				}
			}
		}
	}
	if unlit[0] > unlit[2]+8 {
		return "platform"
	}
	return "tracker"
}

// waitTheme waits until the screen is drawn in theme, and fails the test if
// it isn't within d.
func (e *emu) waitTheme(t *testing.T, theme string, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		got := themeOf(e.shot(t))
		if got == theme {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("the screen is drawn in %s, not %s, after %v", got, theme, d)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// waitGone waits until none of texts shows on the screen, in a dot theme, and
// fails the test with the screen's dots if one still does after d.
func (e *emu) waitGone(t *testing.T, d time.Duration, texts ...string) {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		s := e.shotDots(t)
		var shown []string
		for _, text := range texts {
			if len(s.find(t, text)) > 0 {
				shown = append(shown, strconv.Quote(text))
			}
		}
		if len(shown) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s still showed after %v; the screen's dots:\n%s", strings.Join(shown, ", "), d, s)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// waitShown waits until every text shows on the screen at once, in a dot
// theme, and gives the screen. It fails the test with the last screen's dots
// if they don't within d.
func (e *emu) waitShown(t *testing.T, d time.Duration, texts ...string) *dotScreen {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		s := e.shotDots(t)
		var missing []string
		for _, text := range texts {
			if len(s.find(t, text)) == 0 {
				missing = append(missing, strconv.Quote(text))
			}
		}
		if len(missing) == 0 {
			return s
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s didn't show within %v; the screen's dots:\n%s", strings.Join(missing, ", "), d, s)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// waitUnpaired waits for the unpaired screen, "pair via usb" in the big font
// (R9.7, herdr-pager's behaviour, adapted; the pairing scene's golden).
func (e *emu) waitUnpaired(t *testing.T) {
	t.Helper()
	e.waitShown(t, 20*time.Second, "pair via usb")
}

// once gives where text is on the screen, and fails the test with the
// screen's dots unless it shows exactly once: a tap's target must be
// unambiguous.
func (s *dotScreen) once(t *testing.T, text string) spot {
	t.Helper()
	found := s.find(t, text)
	if len(found) != 1 {
		t.Fatalf("%q shows %d times on the screen, not once: %v; the screen's dots:\n%s", text, len(found), found, s)
	}
	return found[0]
}

// between is whether text shows on the line left and right show on, after
// left and before right: drawn from the same top dot, in any of the fonts.
// It tells a row's digit from the same digit elsewhere, as in the clock.
func (s *dotScreen) between(t *testing.T, left, text, right string) bool {
	t.Helper()
	for _, l := range s.find(t, left) {
		for _, r := range s.find(t, right) {
			for _, m := range s.find(t, text) {
				if m.y == l.y && r.y == l.y && m.x > l.x+l.w && m.x+m.w < r.x {
					return true
				}
			}
		}
	}
	return false
}

// tapText taps the middle of text, which must show once on the screen, once
// the display is idle.
func (e *emu) tapText(t *testing.T, text string) {
	t.Helper()
	e.must(t, "wait", e.id, "--idle", "300", "--timeout", "5000")
	x, y := e.shotDots(t).once(t, text).centre()
	e.must(t, "touch", e.id, "tap", strconv.Itoa(x), strconv.Itoa(y))
}
