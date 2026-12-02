package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// testdata is the repository's fixtures, which capture records.
const testdata = "../../testdata"

// readArray reads a fixture that is one JSON array of objects.
func readArray(t *testing.T, file string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(testdata, file))
	if err != nil {
		t.Fatal(err)
	}
	var entries []map[string]any
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatalf("%s isn't a JSON array of objects: %v", file, err)
	}
	return entries
}

// TestFixturesHaveFields checks that the recorded fixtures have the fields
// the packs rely on (seam S1-0): every arrivals entry has its vehicle, its
// expected arrival, its time to the stop, its line and its destination;
// every disruption has a description; and the Countdown feed is one JSON
// array per line, as the firmware's parser reads it.
//
// Phase 2's (its task 1.3): every tube line's status has its severity's
// description and its validity periods; every stop's details have its
// letter, which way it's towards and its lines; every prediction for a
// vehicle has its stop and its time to it; and the line colours are design
// §Line colours' 13 lines and buses.
func TestFixturesHaveFields(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	arrivals := []string{
		"tfl/arrivals_1.json", "tfl/arrivals_2.json", "tfl/arrivals_3.json",
		"tfl/arrivals_ghost_1.json", "tfl/arrivals_ghost_2.json", "tfl/arrivals_ghost_3.json",
		"tfl/arrivals_nothing_due.json",
	}
	for _, file := range arrivals {
		entries := readArray(t, file)
		if len(entries) == 0 {
			t.Errorf("%s has no arrivals", file)
		}
		for i, e := range entries {
			for _, field := range []string{"vehicleId", "expectedArrival", "lineName", "destinationName"} {
				if s, _ := e[field].(string); s == "" {
					t.Errorf("%s[%d] has no %s: %v", file, i, field, e[field])
				}
			}
			if _, ok := e["timeToStation"].(float64); !ok {
				t.Errorf("%s[%d] has no numeric timeToStation: %v", file, i, e["timeToStation"])
			}
		}
	}

	for _, file := range []string{"tfl/line_disruption.json", "tfl/mode_bus_disruption.json"} {
		for i, e := range readArray(t, file) {
			if s, _ := e["description"].(string); s == "" {
				t.Errorf("%s[%d] has no description", file, i)
			}
		}
	}
	if len(readArray(t, "tfl/mode_bus_disruption.json")) == 0 {
		t.Error("tfl/mode_bus_disruption.json has no disruptions")
	}

	data, err := os.ReadFile(filepath.Join(testdata, "tfl/countdown.json"))
	if err != nil {
		t.Fatal(err)
	}
	lines := bytes.Split(bytes.TrimRight(data, "\r\n"), []byte("\n"))
	if len(lines) < 2 {
		t.Errorf("tfl/countdown.json has %d lines; want its version line and at least one prediction", len(lines))
	}
	for i, line := range lines {
		var arr []any
		if err := json.Unmarshal(bytes.TrimRight(line, "\r"), &arr); err != nil {
			t.Errorf("tfl/countdown.json line %d isn't one JSON array: %v: %q", i+1, err, line)
		}
	}

	// Tube lines' status: the recorded one and the hand-made one.
	for _, file := range []string{"tfl/tube_status.json", "tfl/tube_status_minor_delays.json"} {
		entries := readArray(t, file)
		if len(entries) == 0 {
			t.Errorf("%s has no lines", file)
		}
		for i, e := range entries {
			statuses, _ := e["lineStatuses"].([]any)
			if len(statuses) == 0 {
				t.Errorf("%s[%d] has no lineStatuses", file, i)
			}
			for j, s := range statuses {
				st, _ := s.(map[string]any)
				if d, _ := st["statusSeverityDescription"].(string); d == "" {
					t.Errorf("%s[%d].lineStatuses[%d] has no statusSeverityDescription", file, i, j)
				}
				if _, ok := st["validityPeriods"].([]any); !ok {
					t.Errorf("%s[%d].lineStatuses[%d] has no validityPeriods array: %v", file, i, j, st["validityPeriods"])
				}
			}
		}
	}

	// Stops' details: the example stop and one other.
	stops := readArray(t, "tfl/stop_details.json")
	ids := map[string]bool{}
	for i, s := range stops {
		id, _ := s["id"].(string)
		ids[id] = true
		letter, _ := s["stopLetter"].(string)
		indicator, _ := s["indicator"].(string)
		if letter == "" && indicator == "" {
			t.Errorf("tfl/stop_details.json[%d] (%s) has no stopLetter or indicator", i, id)
		}
		towards := false
		props, _ := s["additionalProperties"].([]any)
		for _, p := range props {
			pm, _ := p.(map[string]any)
			if v, _ := pm["value"].(string); pm["key"] == "Towards" && v != "" {
				towards = true
			}
		}
		if !towards {
			t.Errorf("tfl/stop_details.json[%d] (%s) has no Towards in additionalProperties", i, id)
		}
		if lines, _ := s["lines"].([]any); len(lines) == 0 {
			t.Errorf("tfl/stop_details.json[%d] (%s) has no lines", i, id)
		}
	}
	if len(stops) != 2 || !ids["490000173RC"] {
		t.Errorf("tfl/stop_details.json has stops %v; want the example stop 490000173RC and one other", ids)
	}

	// A vehicle's arrivals: the recorded one and the hand-made one.
	for _, file := range []string{"tfl/vehicle_arrivals.json", "tfl/vehicle_arrivals_past_stop.json"} {
		for i, e := range readArray(t, file) {
			if s, _ := e["naptanId"].(string); s == "" {
				t.Errorf("%s[%d] has no naptanId", file, i)
			}
			if _, ok := e["timeToStation"].(float64); !ok {
				t.Errorf("%s[%d] has no numeric timeToStation: %v", file, i, e["timeToStation"])
			}
		}
	}

	macFixtures(t)
	joinLogs(t)

	// Phase 3's (its task 1.4): TfL's answer to a stop search with a key it
	// refuses, which the page's and doctor's key tests serve with 401.
	var refused map[string]any
	data, err = os.ReadFile(filepath.Join(testdata, "tfl/stop_search_401.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &refused); err != nil {
		t.Errorf("tfl/stop_search_401.json isn't a JSON object: %v", err)
	}
	if code, _ := refused["statusCode"].(float64); code != 401 {
		t.Errorf("tfl/stop_search_401.json has statusCode %v; want 401", refused["statusCode"])
	}
	if m, _ := refused["message"].(string); m == "" {
		t.Error("tfl/stop_search_401.json has no message")
	}

	// The line colours: a header, then design §Line colours' 13 lines and
	// buses, each with its name and a #rrggbb colour.
	data, err = os.ReadFile(filepath.Join(testdata, "line-colours.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	colour := regexp.MustCompile(`^#[0-9A-F]{6}$`)
	if len(rows) != 15 || rows[0] != "id\tname\tcolour" {
		t.Errorf("line-colours.tsv has %d rows, the first %q; want the header id, name, colour and 14 rows", len(rows), rows[0])
	}
	for i, row := range rows[1:] {
		f := strings.Split(row, "\t")
		if len(f) != 3 || f[0] == "" || f[1] == "" || !colour.MatchString(f[2]) {
			t.Errorf("line-colours.tsv row %d is %q; want an id, a name and a #RRGGBB colour, tab-separated", i+2, row)
		}
	}
}

// macProbes are testdata/mac/'s files (phase 3's 1.4, seam S3-1): what this
// Mac's probes print, which doctor reads, each the whole of its output, and
// the pattern it must match. The firewall's verdicts name one binary. Run at
// login has none: doctor reads the agent's plist (ADR 0023).
var macProbes = map[string]*regexp.Regexp{
	"firewall-on.txt":      regexp.MustCompile(`^Firewall is enabled\. \(State = 1\) ?\n$`),
	"firewall-off.txt":     regexp.MustCompile(`^Firewall is disabled\. \(State = 0\) ?\n$`),
	"firewall-allowed.txt": regexp.MustCompile(`^Incoming connection to (/\S+) is permitted\. ?\n$`),
	"firewall-blocked.txt": regexp.MustCompile(`^Incoming connection to (/\S+) is blocked\. ?\n$`),
}

// macFixtures checks testdata/mac/: each file matches its pattern, the
// firewall's two verdicts name the same binary, and testdata/README.md has a row for each that says whether it was
// recorded on this Mac or made by hand.
func macFixtures(t *testing.T) {
	t.Helper()
	readme, err := os.ReadFile(filepath.Join(testdata, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Join(testdata, "mac"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	binaries := map[string]string{}
	for name, re := range macProbes {
		data, err := os.ReadFile(filepath.Join(testdata, "mac", name))
		if err != nil {
			t.Errorf("testdata/mac/%s: %v", name, err)
			continue
		}
		m := re.FindStringSubmatch(string(data))
		if m == nil {
			t.Errorf("testdata/mac/%s is %q; want it to match %s", name, data, re)
			continue
		}
		if len(m) > 1 {
			binaries[name] = m[1]
		}
		row := regexp.MustCompile("(?m)^\\| `mac/" + regexp.QuoteMeta(name) + "` \\|.*\\| (Recorded|Hand-made)[^|]*\\|$")
		if !row.Match(readme) {
			t.Errorf("testdata/README.md has no row for mac/%s saying Recorded or Hand-made", name)
		}
	}
	for _, name := range names {
		if macProbes[name] == nil {
			t.Errorf("testdata/mac/%s isn't one of the probes' fixtures", name)
		}
	}
	if a, b := binaries["firewall-allowed.txt"], binaries["firewall-blocked.txt"]; a == "" || a != b {
		t.Errorf("the firewall's verdicts name %q and %q; want one binary", a, b)
	}
}

// joinLogs checks internal/link/testdata/join/ (phase 3's 1.4, seam S3-3):
// the bar's USB log through the restart after pairing and its join. Each
// starts with pairing's ok and the restart, then the ROM's boot after a
// software reset, then llm-bar's boot, paired, with one saved network; then
// the kit's lines say how the join went. No log holds a password.
func joinLogs(t *testing.T) {
	t.Helper()
	dir := filepath.Join("..", "..", "internal", "link", "testdata", "join")
	type want struct {
		has, hasNot []string
		refusals    int // the kit's "not connected (reason 1)" lines
	}
	logs := map[string]want{
		"joined.log":   {has: []string{"lcd349_wifi: connecting to saved network 1", "lcd349_wifi: connected, RSSI ", "ssh_link: dialling the bridge"}},
		"refused.log":  {has: []string{"lcd349_wifi: connecting to saved network 1"}, hasNot: []string{"connected, RSSI", "dialling the bridge"}, refusals: 3},
		"not-seen.log": {hasNot: []string{"connecting to saved network", "not connected (reason", "connected, RSSI", "dialling the bridge"}},
	}
	for name, w := range logs {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("internal/link/testdata/join/%s: %v", name, err)
			continue
		}
		log := string(data)
		for _, s := range append([]string{
			`@P {"t":"prov_result","ok":true}`, "exec: restarting",
			"ESP-ROM:esp32s3-", "rst:0xc (RTC_SW_CPU_RST)", "boot: ESP-IDF v5.5.6 2nd stage bootloader",
			"llm-bar: llm-bar 0.3.0, lcd349_init: LCD349_OK", "pump: boot: paired", "settings: wifi: 1 networks, LCD349_OK",
		}, w.has...) {
			if !strings.Contains(log, s) {
				t.Errorf("join/%s doesn't hold %q", name, s)
			}
		}
		for _, s := range w.hasNot {
			if strings.Contains(log, s) {
				t.Errorf("join/%s holds %q; want it not to", name, s)
			}
		}
		if n := strings.Count(log, "lcd349_wifi: not connected (reason 1)"); n != w.refusals {
			t.Errorf("join/%s holds %d refusals (not connected, reason 1); want %d", name, n, w.refusals)
		}
		if strings.Contains(log, "prov_set") || strings.Contains(log, "pass") {
			t.Errorf("join/%s holds a prov_set or a password; want neither", name)
		}
	}
}
