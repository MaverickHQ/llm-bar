package setup_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/tools/dotfont"
)

// The preview's parity (seam S2-3, phase 2's D33, N9): the page's painter,
// internal/setup/web/painter.js, run under Node by parity.mjs over every
// scene, against the firmware's host goldens (S2-1's).

// repoRoot is the repository's root, from this package's directory.
var repoRoot = filepath.Join("..", "..")

// TestPageDotFontInSync checks the page's dot fonts (S2-3, D26): the
// embedded dotfont.json is tools/dotfont's output from the font sources,
// device/main/ui/fonts/*.txt, byte for byte, as the firmware's tables are.
func TestPageDotFontInSync(t *testing.T) {
	set, err := dotfont.Load(filepath.Join(repoRoot, dotfont.FontsDir))
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join("web", "dotfont.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, set.JSON()) {
		t.Errorf("internal/setup/web/dotfont.json isn't tools/dotfont's output from %s: run go run ./tools/dotfont/cmd/dotfont -json internal/setup/web/dotfont.json",
			dotfont.FontsDir)
	}
}

// parity runs parity.mjs under Node, and gives what it printed: by theme,
// then by scene, the scene's dot text.
func parity(t *testing.T) map[string]map[string]string {
	t.Helper()
	cmd := exec.Command("node", "parity.mjs")
	cmd.Dir = "web"
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("node parity.mjs: %v\n%s", err, stderr.String())
	}
	var got map[string]map[string]string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("node parity.mjs printed %.200q: %v", out, err)
	}
	return got
}

// targets are a dot text's target lines.
func targets(dotText string) string {
	var b strings.Builder
	for _, line := range strings.SplitAfter(dotText, "\n") {
		if strings.HasPrefix(line, "target: ") {
			b.WriteString(line)
		}
	}
	return b.String()
}

// firstDiff is the first line where got and want differ, numbered from 1,
// with both.
func firstDiff(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			return fmt.Sprintf("line %d:\n  got  %s\n  want %s", i+1, gl, wl)
		}
	}
	return "none"
}

// TestPreviewMatchesFirmware checks the preview against the firmware (S2-3,
// N9): for every scene in testdata/screens, parity.mjs prints the same dot
// text as device/test_host/goldens/<theme>/<scene>.txt in platform and
// tracker, and the same touch targets in all three themes. Map has no dot
// text (its painter is LVGL's), so its targets are compared with
// platform's golden.
func TestPreviewMatchesFirmware(t *testing.T) {
	scenes, err := filepath.Glob(filepath.Join(repoRoot, "testdata", "screens", "*.ndjson"))
	if err != nil || len(scenes) == 0 {
		t.Fatalf("no scenes in testdata/screens (%v)", err)
	}
	got := parity(t)
	for _, path := range scenes {
		scene := strings.TrimSuffix(filepath.Base(path), ".ndjson")
		goldens := map[string]string{}
		for _, theme := range []string{"platform", "tracker"} {
			b, err := os.ReadFile(filepath.Join(repoRoot, "device", "test_host", "goldens", theme, scene+".txt"))
			if err != nil {
				t.Fatal(err)
			}
			goldens[theme] = string(b)
			text, ok := got[theme][scene]
			if !ok {
				t.Errorf("parity.mjs printed no %s in %s", scene, theme)
				continue
			}
			if text != goldens[theme] {
				t.Errorf("%s in %s: the page's painter differs from the firmware's golden, first at %s", scene, theme, firstDiff(text, goldens[theme]))
			}
		}
		for _, theme := range []string{"platform", "tracker", "map"} {
			if text, ok := got[theme][scene]; !ok {
				t.Errorf("parity.mjs printed no %s in %s", scene, theme)
			} else if targets(text) != targets(goldens["platform"]) {
				t.Errorf("%s in %s: the page's touch targets\n%s; want the firmware's\n%s", scene, theme, targets(text), targets(goldens["platform"]))
			}
		}
	}
}
