package measure

import (
	"debug/elf"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const (
	heapMin = 30 * 1024        // N4's 30 KB, read as 30 KiB, the stricter
	heapFor = 10 * time.Minute // task 16.4
)

// statusLine is exec.c's log of the status line the device sends every 60 s
// while the link is up (task 15.5): the line as sent, which holds no secret.
var statusLine = regexp.MustCompile(`exec: status (\{.*\})$`)

// TestBoardHeapAtLeast30KB is N4 on the board (task 16.4): with the link up
// and a card every 30 s from the fixed serve (each a new leave-now card with
// its tone, as task 16.3's), the free internal heap in every status line over
// 10 minutes stays at least 30 KB, and the link stays up.
func TestBoardHeapAtLeast30KB(t *testing.T) {
	Require(t)
	s := ToneServe(t, "heap_30kb", 26) // cards for 13 minutes from the session's start
	end := time.Now().Add(heapFor)
	var heaps []int
	for {
		l, ok := s.WaitFor(`exec: status \{|@L \d+ link down$`, time.Until(end))
		if !ok {
			break
		}
		m := statusLine.FindStringSubmatch(l.Text)
		if m == nil {
			t.Fatalf("the link went down after %d status lines: %q (the serial log is %s)", len(heaps), l.Text, s.LogPath())
		}
		var st struct {
			Heap *int `json:"heap"`
		}
		if err := json.Unmarshal([]byte(m[1]), &st); err != nil || st.Heap == nil {
			t.Fatalf("a status line without a heap: %q (%v)", m[1], err)
		}
		heaps = append(heaps, *st.Heap)
	}
	t.Logf("link up: %s", Heap(t, s))
	if len(heaps) < 9 {
		t.Fatalf("%d status lines in %v; want one a minute (the serial log is %s)", len(heaps), heapFor, s.LogPath())
	}
	t.Logf("%d status lines over %v, free internal heap in bytes: %v; lowest %d (the serial log is %s)", len(heaps), heapFor, heaps, slices.Min(heaps), s.LogPath())
	for i, h := range heaps {
		if h < heapMin {
			t.Errorf("status line %d: the free internal heap is %d bytes; want at least %d", i+1, h, heapMin)
		}
	}
}

const (
	canvasFor    = 10 * time.Minute // as task 16.4's
	canvasToggle = 30 * time.Second // a session on, then off, each a whole new frame on the canvas
	canvasSym    = "s_px"           // ui.c's canvas: its pixels, 640 x 172 in RGB565
	canvasBytes  = 640 * 172 * 2
	canvasSect   = ".ext_ram.bss" // PSRAM's zeroed statics (EXT_RAM_BSS_ATTR)
	// The ESP32-S3's external RAM, as the data bus maps it (ESP-IDF's
	// SOC_EXTRAM_DATA_LOW and SOC_EXTRAM_DATA_HIGH).
	extRAMLow, extRAMHigh = 0x3C000000, 0x3E000000
)

var (
	boardLine = regexp.MustCompile(`@L \d+ board status (0x[0-9a-f]+) touch (on|off)$`)
	frameLine = regexp.MustCompile(`ui: frame$`)
)

// TestBoardHeapWithCanvas is task 10.2's second slice (N4 and N8, phase 2's
// N4 again): with the canvas in PSRAM and touch on, the free internal heap
// stays at least 30 KB.
//   - The canvas in PSRAM: in the test build's ELF, ui.c's canvas pixels,
//     s_px, 220,160 bytes, lie in external RAM.
//   - Touch on: the kit reports its touch up (`@T board`).
//   - Then for 10 minutes the check turns a session on and off every 30 s,
//     so the board and the start screen take turns on the canvas, and reads
//     the `heap` of every status line (one a minute while the link is up):
//     each at least 30 KiB, at least 9 of them, and the link stays up.
func TestBoardHeapWithCanvas(t *testing.T) {
	Require(t)
	s, r := PairAndServe(t, "heap_canvas", fixtureTime, nil)
	addr, size, sect := Symbol(t, FlashTest(t, Port(t)), canvasSym)
	t.Logf("the canvas, %s: %d bytes at 0x%08x, in %s", canvasSym, size, addr, sect)
	if err := canvasPlace(addr, size, sect); err != nil {
		t.Fatal(err)
	}
	s.Send("@T board")
	l := s.Wait(`@L \d+ board status `, 5*time.Second)
	if m := boardLine.FindStringSubmatch(l.Text); m == nil || m[2] != "on" {
		t.Fatalf("touch isn't on: %q (the serial log is %s)", l.Text, s.LogPath())
	}
	t.Logf("link up, touch on, before the sessions: %s", Heap(t, s))
	s.Send("@T heapreset") // the tasks' internal RAM at its most is counted from here (task 12.1)
	s.Wait(`@L \d+ heapreset `, 5*time.Second)

	var heaps []int
	frames, toggles, on := 0, 0, false
	end, toggle := time.Now().Add(canvasFor), time.Now()
	for time.Now().Before(end) {
		if !time.Now().Before(toggle) {
			if on {
				r.Session("off")
			} else {
				r.Session("on", "--for", "1h")
			}
			on, toggles, toggle = !on, toggles+1, time.Now().Add(canvasToggle)
		}
		l, ok := s.WaitFor(`exec: status \{|@L \d+ link down$|ui: frame$`, min(time.Until(toggle), time.Until(end)))
		if !ok {
			continue
		}
		if frameLine.MatchString(l.Text) {
			frames++
			continue
		}
		m := statusLine.FindStringSubmatch(l.Text)
		if m == nil {
			t.Fatalf("the link went down after %d status lines: %q (the serial log is %s)", len(heaps), l.Text, s.LogPath())
		}
		var st struct {
			Heap *int `json:"heap"`
		}
		if err := json.Unmarshal([]byte(m[1]), &st); err != nil || st.Heap == nil {
			t.Fatalf("a status line without a heap: %q (%v)", m[1], err)
		}
		heaps = append(heaps, *st.Heap)
	}
	t.Logf("after %d sessions turned on or off and %d frames: %s", toggles, frames, Heap(t, s))
	t.Logf("the internal RAM each task held, now and when they held the most at once since the sessions began:\n%s", HeapTasks(t, s))
	if len(heaps) < 9 {
		t.Fatalf("%d status lines in %v; want one a minute (the serial log is %s)", len(heaps), canvasFor, s.LogPath())
	}
	if frames < toggles {
		t.Errorf("%d frames for %d sessions turned on or off; want a frame for each at least", frames, toggles)
	}
	t.Logf("%d status lines over %v, free internal heap in bytes: %v; lowest %d (the serial log is %s)", len(heaps), canvasFor, heaps, slices.Min(heaps), s.LogPath())
	for i, h := range heaps {
		if h < heapMin {
			t.Errorf("status line %d: the free internal heap is %d bytes; want at least %d (N4, N8)", i+1, h, heapMin)
		}
	}
}

// canvasPlace is N8's condition on the canvas, from the test build's ELF: its
// pixels, size bytes at addr in the ELF's section, are the whole canvas, in
// external RAM's zeroed statics, the section EXT_RAM_BSS_ATTR names. The
// address range alone isn't enough: on the ESP32-S3, flash's read-only data
// shares it (lane board's review, finding 5).
func canvasPlace(addr, size uint64, section string) error {
	if size != canvasBytes || addr < extRAMLow || addr+size > extRAMHigh || section != canvasSect {
		return fmt.Errorf("the canvas, %s, is %d bytes at 0x%08x in %s; want %d bytes in %s, in external RAM, 0x%08x to 0x%08x (N8)", canvasSym, size, addr, section, canvasBytes, canvasSect, extRAMLow, extRAMHigh)
	}
	return nil
}

// TestCanvasPlace is lane board's review's finding 5 (task 12.1), with no
// board: the canvas check's condition, for 10.2's run and for canvases
// planted where N8 doesn't want them.
func TestCanvasPlace(t *testing.T) {
	for _, c := range []struct {
		why        string
		addr, size uint64
		section    string
		ok         bool
	}{
		{"10.2's run: PSRAM's zeroed statics", 0x3c1f9d04, canvasBytes, ".ext_ram.bss", true},
		{"flash's read-only data, which shares PSRAM's address range on the ESP32-S3", 0x3c1f9d04, canvasBytes, ".flash.rodata", false},
		{"internal RAM", 0x3fc9a000, canvasBytes, ".dram0.bss", false},
		{"half the canvas", 0x3c1f9d04, canvasBytes / 2, ".ext_ram.bss", false},
	} {
		err := canvasPlace(c.addr, c.size, c.section)
		if c.ok && err != nil {
			t.Errorf("%s: %v; want it taken", c.why, err)
		}
		if !c.ok && err == nil {
			t.Errorf("%s: %d bytes at 0x%08x in %s was taken as the canvas in PSRAM; want an error", c.why, c.size, c.addr, c.section)
		}
	}
}

// Symbol gives the address, size and section of the one symbol name the ELF
// at path defines, failing t if it defines none or several.
func Symbol(t testing.TB, path, name string) (addr, size uint64, section string) {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, s := range syms {
		if s.Name != name || s.Section == elf.SHN_UNDEF || int(s.Section) >= len(f.Sections) {
			continue
		}
		n++
		addr, size, section = s.Value, s.Size, f.Sections[s.Section].Name
	}
	if n != 1 {
		t.Fatalf("%s defines %s %d times; want once", path, name, n)
	}
	return addr, size, section
}

// HeapTasks asks the test hooks for the internal RAM each task holds (task
// 12.1): the "heappeak" line, the most held at once since "@T heapreset" and
// when, then a "heaptask <name> <bytes now> <bytes at the most>" line for
// each task, as the board logged them.
func HeapTasks(t testing.TB, s *Serial) string {
	t.Helper()
	s.Send("@T heaptasks")
	l := s.Wait(`@L \d+ heappeak `, 5*time.Second)
	out := []string{l.Text[strings.Index(l.Text, "heappeak "):]}
	for {
		l, ok := s.WaitFor(`@L \d+ heaptask `, time.Second)
		if !ok {
			return strings.Join(out, "\n")
		}
		out = append(out, l.Text[strings.Index(l.Text, "heaptask "):])
	}
}

// Heap asks the test hooks for the board's memory: "heap <internal free>
// <largest block> <lowest since reset> <PSRAM free>", in bytes.
func Heap(t testing.TB, s *Serial) string {
	t.Helper()
	s.Send("@T heap")
	l := s.Wait(`@L \d+ heap \d+ \d+ \d+ \d+$`, 5*time.Second)
	return l.Text[strings.Index(l.Text, "heap "):]
}
