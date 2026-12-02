package protocol_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// fixtureDir is the protocol's examples (testdata/protocol/README.md).
const fixtureDir = "../../testdata/protocol"

// The message types each way (design §Protocol).
var (
	toDevice = []string{"setup", "time", "card", "clear", "pong"}
	toHost   = []string{"hello", "verb", "status", "ping"}
)

// TestProtocolFixturesRoundTrip checks the codec against the fixtures (seam
// S1-0, R9.1): every valid line decodes, as the type its name and directory
// say, and encodes back to the same bytes; every invalid line, the 4,097-byte
// lines among them, is rejected. It also checks that every message has a
// valid and an invalid example each way, and that the README lists every
// file.
func TestProtocolFixturesRoundTrip(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	readme, err := os.ReadFile(filepath.Join(fixtureDir, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{} // "<dir>/<valid|invalid>/<type>"
	err = filepath.WalkDir(fixtureDir, func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() || e.Name() == "README.md" {
			return err
		}
		rel, _ := filepath.Rel(fixtureDir, path)
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) != 3 || !strings.HasSuffix(e.Name(), ".ndjson") {
			t.Errorf("%s: want <to-device|to-host>/<valid|invalid>/<name>.ndjson", rel)
			return nil
		}
		way, kind, name := parts[0], parts[1], e.Name()
		if !bytes.Contains(readme, []byte("`"+name+"`")) {
			t.Errorf("README.md doesn't list %s", rel)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.HasSuffix(data, []byte("\n")) || bytes.Count(data, []byte("\n")) != 1 {
			t.Errorf("%s isn't one line ending in \\n", rel)
			return nil
		}
		line := data[:len(data)-1]
		if strings.Contains(name, "4097-bytes") && len(line) != 4097 {
			t.Errorf("%s is %d bytes; want 4097", rel, len(line))
		}

		types := toDevice
		if way == "to-host" {
			types = toHost
		}
		typ, _, _ := strings.Cut(strings.TrimSuffix(name, ".ndjson"), "-")
		if slices.Contains(types, typ) {
			seen[way+"/"+kind+"/"+typ] = true
		}

		switch kind {
		case "valid":
			m, err := protocol.Decode(line)
			if err != nil {
				t.Errorf("%s: %v", rel, err)
				return nil
			}
			if m.Type() != typ || !slices.Contains(types, typ) {
				t.Errorf("%s decoded as %q; want %q, one of %v", rel, m.Type(), typ, types)
			}
			out, err := protocol.Encode(m)
			if err != nil {
				t.Errorf("%s: encoding it again: %v", rel, err)
			} else if !bytes.Equal(out, line) {
				t.Errorf("%s encodes again as\n%s\nwant\n%s", rel, out, line)
			}
		case "invalid":
			if m, err := protocol.Decode(line); err == nil {
				t.Errorf("%s decoded as %#v; want it rejected", rel, m)
			} else {
				t.Logf("%s: %v", rel, err)
			}
		default:
			t.Errorf("%s: %q isn't valid or invalid", rel, kind)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for way, types := range map[string][]string{"to-device": toDevice, "to-host": toHost} {
		for _, typ := range types {
			for _, kind := range []string{"valid", "invalid"} {
				if !seen[way+"/"+kind+"/"+typ] {
					t.Errorf("%s/%s has no example of %s", way, kind, typ)
				}
			}
		}
	}
}

// TestHelloCarriesWidthAndAdvances (S1-0, R9.1, ADR 0020's decision 1, task
// 17.4b): the board's hello decodes with each line's width and the body
// font's 95 advances, 0x20 to 0x7E, as the fixture gives them: 'W' (0x57)
// is 23 px, 'a' (0x61) 12 and the space 5, worked by hand from
// lv_font_montserrat_20.c's adv_w of 360, 191 and 86 sixteenths. Each new
// invalid hello is refused, its error naming the field that's wrong.
func TestHelloCarriesWidthAndAdvances(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	read := func(rel string) []byte {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(fixtureDir, rel))
		if err != nil {
			t.Fatal(err)
		}
		return bytes.TrimSuffix(data, []byte("\n"))
	}
	m, err := protocol.Decode(read("to-host/valid/hello.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	h, ok := m.(protocol.Hello)
	if !ok {
		t.Fatalf("hello.ndjson decoded as %T", m)
	}
	if !slices.Equal(h.Caps.Chars, []int{26, 26, 26}) || !slices.Equal(h.Caps.WidthPx, []int{616, 616, 616}) {
		t.Errorf("caps chars %v, width_px %v; want [26 26 26] and [616 616 616]", h.Caps.Chars, h.Caps.WidthPx)
	}
	if n := len(h.Caps.Advances); n != 95 {
		t.Fatalf("%d advances; want 95", n)
	}
	for _, c := range []struct {
		r    rune
		want int
	}{{'W', 23}, {'a', 12}, {' ', 5}} {
		if got := h.Caps.Advances[c.r-0x20]; got != c.want {
			t.Errorf("the advance of %q is %d; want %d", c.r, got, c.want)
		}
	}

	for file, field := range map[string]string{
		"hello-advances-94.ndjson":            "advances",
		"hello-width-without-advances.ndjson": "advances",
		"hello-width-count-mismatch.ndjson":   "width_px",
		"hello-advance-zero.ndjson":           "advances",
	} {
		_, err := protocol.Decode(read("to-host/invalid/" + file))
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("%s: %v; want it refused, naming %s", file, err, field)
		}
	}
}
