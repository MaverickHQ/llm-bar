package protocol_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// sceneDir is phase 2's scenes (testdata/screens/README.md).
const sceneDir = "../../testdata/screens"

// The screens phase 2's task 1.5 names, one scene each.
var scenes = []string{
	"off", "start", "board", "board-selected", "leave", "follow", "tube", "notice",
	"brief", "answer", "warn", "confirm", "offline", "credits", "pairing", "stale",
}

// A sceneEvent is a scene's own line, which no host sends: the harness turns
// it into the core's input (testdata/screens/README.md).
type sceneEvent struct {
	T      string   `json:"t"`
	Event  string   `json:"event"`
	MS     int      `json:"ms"`
	X      int      `json:"x"`
	Y      int      `json:"y"`
	Button string   `json:"button"`
	State  string   `json:"state"`
	Rows   []string `json:"rows"`
}

// TestScenesAreValidProtocol checks the scenes (phase 2's R7.8, seam S1-0):
// there's one for each screen, the README names each, each begins with a
// setup that names a theme, and every line of every scene decodes with the
// Go codec as a line to the device, or is one of the scene's own events
// that the README lists.
func TestScenesAreValidProtocol(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	readme, err := os.ReadFile(filepath.Join(sceneDir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	files, err := filepath.Glob(filepath.Join(sceneDir, "*.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range files {
		names = append(names, strings.TrimSuffix(filepath.Base(f), ".ndjson"))
	}
	slices.Sort(names)
	// Every screen has its scene; a further scene (such as ADR 0021's long
	// lines) is checked like the rest, and the README must name it too.
	for _, s := range scenes {
		if !slices.Contains(names, s) {
			t.Errorf("no scene for the screen %s; scenes %v", s, names)
		}
	}
	for _, name := range names {
		if !bytes.Contains(readme, []byte("`"+name+".ndjson`")) {
			t.Errorf("README.md doesn't name %s.ndjson", name)
		}
		data, err := os.ReadFile(filepath.Join(sceneDir, name+".ndjson"))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasSuffix(data, []byte("\n")) {
			t.Errorf("%s doesn't end in \\n", name)
		}
		for i, line := range bytes.Split(bytes.TrimSuffix(data, []byte("\n")), []byte("\n")) {
			at := fmt.Sprintf("%s.ndjson:%d", name, i+1)
			var head struct {
				T string `json:"t"`
			}
			if err := json.Unmarshal(line, &head); err != nil {
				t.Errorf("%s isn't a JSON object: %v", at, err)
				continue
			}
			if head.T == "scene" {
				if i == 0 {
					t.Errorf("%s: a scene begins with its setup, not an event", at)
				}
				checkEvent(t, at, line)
				continue
			}
			m, err := protocol.Decode(line)
			if err != nil {
				t.Errorf("%s: %v", at, err)
				continue
			}
			switch m := m.(type) {
			case protocol.Setup:
				if i == 0 && (m.Display == nil || m.Display.Theme == "") {
					t.Errorf("%s: the setup names no theme", at)
				}
			case protocol.Time, protocol.CardMsg, protocol.Clear:
				if i == 0 {
					t.Errorf("%s: a scene begins with its setup, not a %s", at, m.Type())
				}
			default:
				t.Errorf("%s is a %s, which the host doesn't send", at, m.Type())
			}
		}
	}
}

// checkEvent checks one of a scene's own events against the README.
func checkEvent(t *testing.T, at string, line []byte) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(line))
	dec.DisallowUnknownFields()
	var e sceneEvent
	if err := dec.Decode(&e); err != nil {
		t.Errorf("%s: %v", at, err)
		return
	}
	ok := false
	switch e.Event {
	case "wait":
		ok = e.MS >= 1 && e.MS <= 600000
	case "tap":
		ok = e.X >= 0 && e.X < 160 && e.Y >= 0 && e.Y < 43
	case "press":
		ok = e.Button == "BOOT" || e.Button == "PWR"
	case "link":
		ok = e.State == "down"
	case "fetch":
		ok = len(e.Rows) >= 1 && len(e.Rows) <= 8
		for _, r := range e.Rows {
			ok = ok && r != "" && len(r) <= protocol.MaxLineLen
		}
	case "unpaired":
		ok = true
	}
	if !ok {
		t.Errorf("%s: %s isn't a scene event as the README gives them", at, line)
	}
}
