package tests

import (
	"bytes"
	"encoding/json"
	"flag"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The confirm screen's strings (ui_demo.c's pair-confirm models): the longest Mac name the bar takes,
// APP_HOST_NAME_MAX's 64 characters, and the provisioning fixtures' host and device keys' full fingerprints
// (internal/link/testdata/provisioning/README.md), 50 characters each, APP_FP_MAX.
const (
	confirmMacName = "the-longest-mac-name-the-bar-takes-is-sixty-four-characters-long"
	confirmHostFP  = "SHA256:dsn3PXzY9otII88ZqYD/4URNANyDaFaYUI57pc+mMe0"
	confirmDevFP   = "SHA256://a7FlX9Y4t0WSS+W8ANyY4w+5+axSEVbGzNXp6txjY"
)

// The panel, in landscape pixels.
const panelW, panelH = 640, 172

// A uiObject is one object of `lcd349 tree --json`'s tree.
type uiObject struct {
	Path     string `json:"path"`
	Class    string `json:"class"`
	X        int    `json:"x"`
	Y        int    `json:"y"`
	W        int    `json:"w"`
	H        int    `json:"h"`
	Visible  bool   `json:"visible"`
	Text     string `json:"text"`
	TextCol  string `json:"text_color"`
	BgColor  string `json:"bg_color"`
	Children []uiObject
	Font     struct {
		Name string `json:"name"`
	} `json:"font"`
}

// labels are the visible labels under o, in the tree's order.
func (o uiObject) labels() []uiObject {
	var out []uiObject
	if !o.Visible {
		return nil
	}
	if o.Class == "label" {
		out = append(out, o)
	}
	for _, c := range o.Children {
		out = append(out, c.labels()...)
	}
	return out
}

// TestUIPairConfirmShowsWholeFingerprints (phase 3's 4.4a, the task's test_ui_pair_confirm_shows_whole_fingerprints;
// D51, R5.1): confirming a pairing with a 64-character Mac name and two 50-character fingerprints, the screen shows
// both fingerprints whole, in Montserrat 14, inside the panel, in each theme; the name is cut with an ellipsis.
//
// The confirm screen is phase 1's, in LVGL labels (device/main/ui/ui.c's draw_pair_confirm), which the host
// harness (S2-1) doesn't have: it has no LVGL. So this runs the UI demo in the emulator (S1-14) and reads the
// screen's object tree, `lcd349 tree --json`: each label's text, as LVGL shows it (a label cut to its width ends
// in "..."), its font, and its box. The UI logs a label it cuts (ADR 0020): only the name's is. Each theme's
// screen is also shot against its golden, goldens/pair-confirm-<theme>.png; with LLMBAR_WRITE_GOLDENS=1 a
// missing or different one is written, for review, in place of failing.
func TestUIPairConfirmShowsWholeFingerprints(t *testing.T) {
	if os.Getenv("LLMBAR_EMUTEST") != "1" {
		t.Skip("set LLMBAR_EMUTEST=1 to run the emulator")
	}
	inst, err := os.MkdirTemp("", "lbpair") // short, for the control socket (macOS's 104 bytes)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(inst) })
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, fetchURLVar+"=") && !strings.HasPrefix(kv, "LCD349_INSTANCES=") && !strings.HasPrefix(kv, "LLMBAR_UI_MODEL=") {
			env = append(env, kv)
		}
	}
	env = append(env, "LCD349_INSTANCES="+inst, "LLMBAR_UI_MODEL=pair-confirm-platform")
	const id = "llmbar-pairc"
	lcd349 := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("lcd349", args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("lcd349 %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	lcd349("run", "-C", ".", "--headless", "--detach", "--wipe", "--usb", "--clock", "2026-10-31T18:15:00Z", "--id", id)
	t.Cleanup(func() {
		// The test's environment: without LCD349_INSTANCES, stop misses the instance (cut_test.go).
		stop := exec.Command("lcd349", "stop", id)
		stop.Env = env
		stop.Run()
	})

	colours := map[string]string{} // each theme's background and ink, which must differ
	for i, theme := range []string{"platform", "tracker", "map"} {
		if i > 0 {
			lcd349("press", id, "boot", "--ms", "100")
		}
		lcd349("wait", id, "--log", "ui-demo: showing pair-confirm-"+theme+"$", "--timeout", "10000")
		var tree struct{ Tree uiObject }
		if err := json.Unmarshal([]byte(lcd349("tree", id, "--json")), &tree); err != nil {
			t.Fatalf("%s: the tree isn't JSON: %v", theme, err)
		}
		labels := tree.Tree.labels()
		find := func(prefix string) *uiObject {
			for i := range labels {
				if strings.HasPrefix(labels[i].Text, prefix) {
					return &labels[i]
				}
			}
			t.Errorf("%s: no label starts %q; the labels: %+v", theme, prefix, labels)
			return nil
		}
		for prefix, want := range map[string]string{"HOST ": "HOST " + confirmHostFP, "DEV ": "DEV " + confirmDevFP} {
			l := find(prefix)
			switch {
			case l == nil:
			case l.Text != want:
				t.Errorf("%s: the label shows %q; want the fingerprint whole, %q", theme, l.Text, want)
			case l.Font.Name != "montserrat_14":
				t.Errorf("%s: %q is in %s; want montserrat_14", theme, l.Text, l.Font.Name)
			}
		}
		if l := find("PAIR WITH "); l != nil && (!strings.HasSuffix(l.Text, "...") || strings.Contains(l.Text, confirmMacName)) {
			t.Errorf("%s: the name's label shows %q; want the 64-character name cut, ending in an ellipsis", theme, l.Text)
		}
		for _, l := range labels {
			if l.X < 0 || l.Y < 0 || l.X+l.W > panelW || l.Y+l.H > panelH {
				t.Errorf("%s: %q's box %d,%d %dx%d isn't inside the %dx%d panel", theme, l.Text, l.X, l.Y, l.W, l.H, panelW, panelH)
			}
		}
		if len(labels) > 0 {
			colours[labels[0].BgColor+" "+labels[0].TextCol] = theme
		}
		checkGolden(t, lcd349, id, "pair-confirm-"+theme)
	}
	if len(colours) != 3 {
		t.Errorf("the three themes drew the screen in %d sets of colours, %v; want each its own", len(colours), colours)
	}
	// Each showing cut one label, the name's, in its 616 px (12 px off each side), and nothing else.
	if logs := lcd349("logs", id, "-n", "400"); strings.Count(logs, "ui: line cut, ") != 3 || strings.Count(logs, " px over 616 px") != 3 {
		t.Errorf("want three cuts logged, the name's in each theme, and no other:\n%s", logs)
	}
}

// updateGoldens is -update, as LLMBAR_WRITE_GOLDENS=1.
var updateGoldens = flag.Bool("update", false, "write goldens that are missing or differ, for review, in place of failing")

// checkGolden shoots the instance's screen and compares it with goldens/<name>.png, pixel by pixel. With
// LLMBAR_WRITE_GOLDENS=1 or -update it writes the golden when it's missing or differs, for review, in place of
// failing. Without, what it shot is left in build-emu/got/<name>.png when it differs.
func checkGolden(t *testing.T, lcd349 func(...string) string, id, name string) {
	t.Helper()
	shot := filepath.Join(t.TempDir(), name+".png")
	lcd349("shot", id, "-o", shot)
	got, err := os.ReadFile(shot)
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("goldens", name+".png")
	want, err := os.ReadFile(golden)
	if err == nil && samePixels(t, got, want) {
		return
	}
	if *updateGoldens || os.Getenv("LLMBAR_WRITE_GOLDENS") == "1" {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("wrote %s: look at it before it's evidence", golden)
		return
	}
	dir := filepath.Join("build-emu", "got")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, name+".png"), got, 0o644)
	t.Errorf("%s: the screen isn't its golden (%v); what was shot is in %s", golden, err, dir)
}

// samePixels reports whether two PNGs have the same size and pixels.
func samePixels(t *testing.T, a, b []byte) bool {
	t.Helper()
	ia, err := png.Decode(bytes.NewReader(a))
	if err != nil {
		t.Fatalf("the shot isn't a PNG: %v", err)
	}
	ib, err := png.Decode(bytes.NewReader(b))
	if err != nil || ia.Bounds() != ib.Bounds() {
		return false
	}
	r := ia.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if !sameColour(ia, ib, x, y) {
				return false
			}
		}
	}
	return true
}

func sameColour(a, b image.Image, x, y int) bool {
	r1, g1, b1, a1 := a.At(x, y).RGBA()
	r2, g2, b2, a2 := b.At(x, y).RGBA()
	return r1 == r2 && g1 == g2 && b1 == b2 && a1 == a2
}
