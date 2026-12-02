package main

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
)

// The CLI's tests run check with a test pack, demo, beside whatever packs
// the binary registers: core/config/testdata/'s apps use its source
// demo.feed and its processor demo.step, and demo.notes is a private push
// source. The test binary is also the process the tests run (main_test.go),
// so this registers it there too.
func init() {
	packRegisters = append(packRegisters, func(r *kit.Registry) {
		r.AddSource("demo.feed", kit.SourceDef{Kind: kit.KindPoll, Ceiling: kit.Interrupt, Sensitivity: kit.Public, LLM: kit.LLMAllow, Poll: newDemoPoll})
		r.AddSource("demo.notes", kit.SourceDef{Kind: kit.KindPush, Ceiling: kit.Show, Sensitivity: kit.Private, LLM: kit.LLMDeny})
		// As core/config's test pack: a walk must be a duration.
		r.AddProcessor("demo.step", func(p kit.Params) (kit.Processor, error) {
			if p.Has("walk") {
				if _, err := p.Duration("walk"); err != nil {
					return nil, err
				}
			}
			return nil, nil
		})
	})
}

// demoPoll is demo.feed's poll: a GET of its base_url and path, with the
// app_key from the demo pack's secrets in the query if there's one, whose
// body is a JSON array, one signal per entry. As core/config's test pack,
// it refuses lines that aren't a list of strings. Its base_url and path
// default to a closed port and /, so an app that never fetches needn't
// give them.
type demoPoll struct{ url string }

func newDemoPoll(p kit.Params, secrets map[string]string) (kit.Poll, error) {
	if p.Has("lines") {
		if _, err := p.Strings("lines"); err != nil {
			return nil, err
		}
	}
	base, path := "http://127.0.0.1:9", "/"
	var err error
	if p.Has("base_url") {
		if base, err = p.String("base_url"); err != nil {
			return nil, err
		}
	}
	if p.Has("path") {
		if path, err = p.String("path"); err != nil {
			return nil, err
		}
	}
	if key := secrets["app_key"]; key != "" {
		path += "?app_key=" + url.QueryEscape(key)
	}
	return demoPoll{base + path}, nil
}

func (d demoPoll) Request(ctx context.Context) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, d.url, nil)
}

func (d demoPoll) Decode(body []byte, at time.Time) ([]kit.Signal, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(body, &entries); err != nil {
		return nil, err
	}
	signals := make([]kit.Signal, len(entries))
	for i := range entries {
		signals[i] = kit.Signal{Kind: "demo.entry", Key: fmt.Sprintf("demo:%d", i), At: at}
	}
	return signals, nil
}

// writeApp writes an app to a temporary file, and returns its path.
func writeApp(t *testing.T, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "app.toml")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// configTestdata is the config lane's test apps.
const configTestdata = "../../core/config/testdata"

// wantLine is a bad file's first line, the problem it should give, written
// by hand: "# want <line>: <field>: <text the problem contains>".
var wantLine = regexp.MustCompile(`^# want (\d+): (\S+): (.+)\n`)

// TestCheckPrintsProblemsAndExitsOne runs check on each bad file (seam S1-1;
// R2.1): it prints the file's one problem as file:line: field: problem,
// and exits 1.
func TestCheckPrintsProblemsAndExitsOne(t *testing.T) {
	files, err := filepath.Glob(configTestdata + "/bad_*.toml")
	if err != nil || len(files) == 0 {
		t.Fatalf("no bad files: %v", err)
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		m := wantLine.FindSubmatch(data)
		if m == nil {
			t.Errorf("%s has no # want line", file)
			continue
		}
		prefix := file + ":" + string(m[1]) + ": " + string(m[2]) + ": "
		stdout, stderr, code := llmBar(t, "check", "-c", file)
		lines := strings.Split(strings.TrimSuffix(stdout, "\n"), "\n")
		if code != 1 || len(lines) != 1 || !strings.HasPrefix(lines[0], prefix) || !strings.Contains(lines[0], string(m[3])) {
			t.Errorf("check -c %s: exit %d, stdout %q, stderr %q; want exit 1 and one line %s…%s…", file, code, stdout, stderr, prefix, m[3])
		}
	}
}

// TestCheckValidExitsZero runs check on a valid app (seam S1-1; R2.1): it
// exits 0, and prints no problem.
func TestCheckValidExitsZero(t *testing.T) {
	file := configTestdata + "/valid.toml"
	stdout, stderr, code := llmBar(t, "check", "-c", file)
	if code != 0 || stderr != "" || strings.Contains(stdout, file+":") {
		t.Errorf("check -c %s: exit %d, stdout %q, stderr %q; want exit 0 and no problem", file, code, stdout, stderr)
	}
}

// testProfile is an owner's profile for the shipped app, in the form the user
// guide gives (docs/llm-bar.md, §The app and the profile), with the example's
// stop: repocheck refuses any other stop id here.
const testProfile = `timezone    = "Europe/London"
quiet_hours = "23:00-07:00"
lines       = ["453", "88"]

[windows.commute]
days = "Mon-Fri"
at   = "08:00-09:30"

[places.home]
tfl_stop  = "490000173RC"
walk      = "6m"
direction = "towards Marylebone"
`

// fullProfile is design §The profile, after the page: three places (the
// example's stop and two made up, as repocheck asks), tube_lines and
// tube_station, [[sessions]], [session], [display] and [llm]. Its provider
// is claude, the one the app configures until phase 1's [llm.providers]
// (ADR 0007) is on this branch: check refuses the design's minimax before
// then.
const fullProfile = `timezone     = "Europe/London"
quiet_hours  = "22:30-06:45"
tube_lines   = ["victoria", "central"]
tube_station = "Oxford Circus"

[windows.commute]
days = "Mon-Fri"
at   = "07:30-09:00"

[places.home]
tfl_stop  = "490000173RC"
walk      = "4m"
direction = "towards Marylebone"
routes    = ["453", "88"]

[places.main]
tfl_stop  = "STOPMAIN"
walk      = "8m"
direction = "towards Victoria"
routes    = ["13", "139"]

[places.work]
tfl_stop  = "STOPWORK"
walk      = "2m"
direction = "towards Euston"
routes    = ["30"]

[session]
default = "90m"
warn    = true

[[sessions]]
days = "Tue,Thu"
at   = "07:30"
for  = "90m"

[display]
theme          = "platform"
bright         = 80
dim            = 8
tones_per_hour = 4
tube_on_board  = true

[llm]
provider  = "claude"
daily_usd = 1.00
brief_at  = "07:35"
`

// bareProfile is a profile with none of phase 2's tables or keys: no
// places, tube_lines, [[sessions]], [display] or [llm]. The app's own
// [profile] gives each its default.
const bareProfile = `timezone    = "Europe/London"
quiet_hours = "23:00-07:00"
`

// TestCheckPassesOnTheShippedApp (S1-1, R10.1, R10.2; phase 2's R3.4, R3.5,
// R6.5, R10.1; phase 3's R1.8, D52): check on the app the repository ships,
// apps/travel-bar/llm-bar.toml, with a temp HOME that holds the TfL key,
// with each of these profiles:
//   - fullProfile, with every table and key the setup page writes, exits 0
//     and prints no problem;
//   - testProfile, phase 1's form, and bareProfile, with none of them, have
//     nothing wrong, but exit 1 with what they haven't set themselves as
//     missing: since phase 3, check from the terminal needs the whole
//     (D52), though the app's defaults fill it for serve.
//
// Every pack the app uses is in the binary. The sources whose text may go to
// the LLM API are the app's public ones: arrivals, disruptions, weather and
// status, the tube lines' status (phase 2's R4.1); never agents, which is
// private with llm = "deny".
func TestCheckPassesOnTheShippedApp(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home) // R13.2
	writeSecrets(t, home, "[tfl]\napp_key = \"tfl-test-key-not-real\"\n")
	app := filepath.Join("..", "..", "apps", "travel-bar", "llm-bar.toml")
	for _, tc := range []struct{ name, text string }{
		{"testProfile", testProfile}, {"fullProfile", fullProfile}, {"bareProfile", bareProfile},
	} {
		profile := filepath.Join(t.TempDir(), "travel-bar.toml")
		if err := os.WriteFile(profile, []byte(tc.text), 0o600); err != nil {
			t.Fatal(err)
		}
		stdout, stderr, code := llmBar(t, "check", "-c", app, "--profile", profile)
		if tc.name != "fullProfile" {
			wrong, missing := problemLines(stdout, app, profile)
			if code != 1 || stderr != "" || len(wrong) > 0 || len(missing) == 0 {
				t.Errorf("check -c %s --profile <%s>: exit %d, wrong %q, missing %q, stderr %q; want exit 1, nothing wrong and what's missing", app, tc.name, code, wrong, missing, stderr)
			}
			continue
		}
		if code != 0 || stderr != "" || strings.Contains(stdout, app+":") || strings.Contains(stdout, profile+":") {
			t.Errorf("check -c %s --profile <%s>: exit %d, stdout %q, stderr %q; want exit 0 and no problem", app, tc.name, code, stdout, stderr)
			continue
		}
		got := slices.Sorted(maps.Keys(apiBound(t, stdout)))
		if want := []string{"arrivals", "disruptions", "status", "weather"}; !slices.Equal(got, want) {
			t.Errorf("with %s, check lists %q as API-bound; want %q:\n%s", tc.name, got, want, stdout)
		}
	}
}

// apiHeader heads check's list of the sources whose text may go to the LLM
// API (R2.8).
const apiHeader = "Text that may go to the LLM API, by source:"

// apiBound is check's list of API-bound sources: each listed source's name,
// and the rest of its line.
func apiBound(t *testing.T, stdout string) map[string]string {
	t.Helper()
	return section(t, stdout, apiHeader)
}

// section is the indented lines under header in check's output, by their
// first word, a source's name: the rest of each line.
func section(t *testing.T, stdout, header string) map[string]string {
	t.Helper()
	_, list, ok := strings.Cut(stdout, header+"\n")
	if !ok {
		t.Fatalf("no %q in:\n%s", header, stdout)
	}
	listed := map[string]string{}
	for _, line := range strings.Split(list, "\n") {
		if !strings.HasPrefix(line, "  ") {
			break
		}
		name, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		listed[name] = rest
	}
	return listed
}

// TestCheckListsAPIBoundSources checks that check lists every source whose
// text may go to the LLM API, and marks a private source that opts in
// (seam S1-1; R2.8, R10.3): a public source is listed; a private one that
// denies it, as agents does in the example app, isn't; a private one with
// llm = "allow" is, marked private.
func TestCheckListsAPIBoundSources(t *testing.T) {
	app := writeApp(t, `[app]
name = "demo"

[sources.disruptions]
pack   = "demo.feed"
every  = "5m"
triage = true

[sources.agents]
pack        = "demo.notes"
sensitivity = "private"
llm         = "deny"

[sources.diary]
pack = "demo.notes"
llm  = "allow"
`)
	stdout, stderr, code := llmBar(t, "check", "-c", app)
	if code != 0 || stderr != "" {
		t.Fatalf("check: exit %d, stdout %q, stderr %q; want exit 0", code, stdout, stderr)
	}
	listed := apiBound(t, stdout)
	if _, ok := listed["disruptions"]; !ok {
		t.Errorf("disruptions isn't listed:\n%s", stdout)
	}
	if _, ok := listed["agents"]; ok {
		t.Errorf("agents is listed, with llm = \"deny\":\n%s", stdout)
	}
	if rest, ok := listed["diary"]; !ok || !strings.Contains(rest, "private") {
		t.Errorf("diary isn't listed and marked private:\n%s", stdout)
	}
	if rest := listed["disruptions"]; strings.Contains(rest, "private") {
		t.Errorf("disruptions is marked private:\n%s", stdout)
	}
}

// liveHeader heads check --live's report.
const liveHeader = "Each poll source, fetched once:"

// msRun is a latency in check --live's report.
var msRun = regexp.MustCompile(`\b\d+ ms\b`)

// TestCheckLiveReportsEachSource runs check --live against fixturesrv,
// through each source's base_url (seam S1-1; R2.2, R2.9): each poll source
// is fetched once and prints its HTTP status, signal count and latency in
// ms; a push source isn't fetched; and a source that gets a 500 makes the
// exit 1.
func TestCheckLiveReportsEachSource(t *testing.T) {
	srv, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.Script("/down", fixturesrv.Reply{Status: 500})
	app := writeApp(t, fmt.Sprintf(`[app]
name = "demo"

[sources.board]
pack     = "demo.feed"
base_url = %[1]q
path     = "/tfl/arrivals_1.json"
every    = "30s"

[sources.broken]
pack     = "demo.feed"
base_url = %[1]q
path     = "/down"
every    = "30s"

[sources.notes]
pack = "demo.notes"
`, srv.URL))
	stdout, stderr, code := llmBar(t, "check", "--live", "-c", app)
	if code != 1 {
		t.Errorf("check --live: exit %d, stderr %q; want 1, for the 500", code, stderr)
	}
	live := section(t, stdout, liveHeader)
	// arrivals_1.json holds 16 arrivals (16 vehicleIds, counted by hand).
	if l, ok := live["board"]; !ok || !strings.Contains(l, "200") || !strings.Contains(l, "16 signals") || !msRun.MatchString(l) {
		t.Errorf("board's line is %q; want 200, 16 signals and its ms:\n%s", l, stdout)
	}
	if l, ok := live["broken"]; !ok || !strings.Contains(l, "500") || !msRun.MatchString(l) {
		t.Errorf("broken's line is %q; want 500 and its ms:\n%s", l, stdout)
	}
	if l, ok := live["notes"]; ok {
		t.Errorf("push source notes was fetched: %q", l)
	}
	var paths []string
	for _, r := range srv.Requests() {
		paths = append(paths, r.Method+" "+r.Path)
	}
	slices.Sort(paths)
	if want := []string{"GET /down", "GET /tfl/arrivals_1.json"}; !slices.Equal(paths, want) {
		t.Errorf("fixturesrv saw %q; want %q, once each", paths, want)
	}
}

// TestCheckLiveFetchesEachPlace (S1-1, R2.2, 12.1's M1): check --live fetches
// a tfl.arrivals source of places as the runtime does, one GET a place, as the
// live TfL answers a list of stops with 404 (fixturesrv does too). Its line
// says 200 and the merged signals: home's arrivals_1.json holds 16
// (testdata/README.md), the other stop's file, written here by hand, one, and
// the poll's end is one more signal: 18.
func TestCheckLiveFetchesEachPlace(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	root := t.TempDir()
	recorded, err := os.ReadFile("../../testdata/tfl/arrivals_1.json")
	if err != nil {
		t.Fatal(err)
	}
	other := `[{"vehicleId":"V13","naptanId":"STOPOTHER","platformName":"Z","lineName":"453","destinationName":"Somewhere","expectedArrival":"2026-11-02T07:50:00Z","timeToStation":600}]`
	for name, body := range map[string]string{"home.json": string(recorded), "other.json": other} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	srv, err := fixturesrv.Start(root)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.Script("/StopPoint/490000173RC/Arrivals", fixturesrv.Reply{File: "home.json"})
	srv.Script("/StopPoint/STOPOTHER/Arrivals", fixturesrv.Reply{File: "other.json"})
	app := writeApp(t, fmt.Sprintf(`[app]
name = "demo"

[sources.arrivals]
pack     = "tfl.arrivals"
base_url = %q
every    = "30s"

[sources.arrivals.places.home]
tfl_stop = "490000173RC"
walk     = "4m"
routes   = ["453"]

[sources.arrivals.places.other]
tfl_stop = "STOPOTHER"
walk     = "6m"
routes   = ["453"]
`, srv.URL))
	stdout, stderr, code := llmBar(t, "check", "--live", "-c", app)
	if code != 0 {
		t.Errorf("check --live: exit %d, stderr %q; want 0", code, stderr)
	}
	live := section(t, stdout, liveHeader)
	if l, ok := live["arrivals"]; !ok || !strings.Contains(l, "200") || !strings.Contains(l, "18 signals") {
		t.Errorf("arrivals' line is %q; want 200 and 18 signals:\n%s", l, stdout)
	}
	var paths []string
	for _, r := range srv.Requests() {
		paths = append(paths, r.Method+" "+r.Path)
	}
	if want := []string{"GET /StopPoint/490000173RC/Arrivals", "GET /StopPoint/STOPOTHER/Arrivals"}; !slices.Equal(paths, want) {
		t.Errorf("fixturesrv saw %q; want %q, one a stop", paths, want)
	}
}

// TestCheckLiveSendsItsUserAgent (S1-1, 17.2a, R2.10): TfL answers Go's
// default User-Agent with 403, so check --live's fetch of a poll source sends
// llm-bar's own. The request fixturesrv records starts "llm-bar/", has a
// version after the slash, and never names Go-http-client.
func TestCheckLiveSendsItsUserAgent(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	srv, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	app := writeApp(t, fmt.Sprintf(`[app]
name = "demo"

[sources.board]
pack     = "demo.feed"
base_url = %q
path     = "/tfl/arrivals_1.json"
every    = "30s"
`, srv.URL))
	if stdout, stderr, code := llmBar(t, "check", "--live", "-c", app); code != 0 {
		t.Fatalf("check --live: exit %d, stdout %q, stderr %q; want 0", code, stdout, stderr)
	}
	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("fixturesrv saw %d requests; want 1", len(reqs))
	}
	ua := reqs[0].Header.Get("User-Agent")
	version, ok := strings.CutPrefix(ua, "llm-bar/")
	if !ok || version == "" || strings.ContainsAny(version, " \t/") || strings.Contains(ua, "Go-http-client") {
		t.Errorf("check --live sent User-Agent %q; want llm-bar/<version>, never Go-http-client", ua)
	}
}

// TestCheckNeverPrintsTheKey checks that neither check nor check --live
// prints a pack's key from the secrets file (seam S1-1; R2.10, D14), even
// though the live fetch sends it, and when a fetch fails with an error that
// would quote its URL.
func TestCheckNeverPrintsTheKey(t *testing.T) {
	const key = "sekrit-4f1a"
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".config", "llm-bar")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets.toml"), []byte("[demo]\napp_key = \""+key+"\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	// closed is an address nothing listens on, so its fetch fails to connect.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + l.Addr().String()
	l.Close()
	app := writeApp(t, fmt.Sprintf(`[app]
name = "demo"

[sources.board]
pack     = "demo.feed"
base_url = %q
path     = "/tfl/arrivals_1.json"

[sources.refused]
pack     = "demo.feed"
base_url = %q
path     = "/x"
`, srv.URL, closed))
	for _, args := range [][]string{{"check", "-c", app}, {"check", "--live", "-c", app}} {
		stdout, stderr, _ := llmBar(t, args...)
		if strings.Contains(stdout+stderr, key) {
			t.Errorf("%q prints the key:\nstdout:\n%s\nstderr:\n%s", args, stdout, stderr)
		}
	}
	sent := false
	for _, r := range srv.Requests() {
		sent = sent || strings.Contains(r.Query, "app_key="+key)
	}
	if !sent {
		t.Errorf("check --live didn't send the key: fixturesrv saw %v", srv.Requests())
	}
}

// schemaKeys are the keys the loader accepts, written by hand from design
// §App config and the loader: <name> stands for any name, and processors[]
// for each [[processors]] entry.
var schemaKeys = []string{
	"app.name",
	"app.credit",
	"app.disclaimer",
	"server.listen",
	"profile.timezone",
	"profile.quiet_hours",
	"profile.lines",
	"profile.windows.<window>.days",
	"profile.windows.<window>.at",
	"profile.places.<place>.<setting>",
	"sources.<name>.pack",
	"sources.<name>.every",
	"sources.<name>.base_url",
	"sources.<name>.sensitivity",
	"sources.<name>.llm",
	"sources.<name>.triage",
	"sources.<name>.<setting>",
	"processors[].use",
	"processors[].from",
	"processors[].<setting>",
	"ops.<op>.provider",
	"ops.<op>.model",
	"ops.<op>.effort",
	"ops.<op>.per_hour",
	"llm.providers.<name>.base_url",
	"llm.providers.<name>.key",
	"llm.providers.<name>.structured",
	"llm.providers.<name>.effort",
	"ops.brief.add_lines",
	"ops.brief.at",
	"ops.brief.days",
	"ops.brief.uses",
	"ops.brief.until_window",
	"ops.ask.tools",
	"policy.<class>",
	"policy.expire.default",
	"policy.expire.<source>",
	"policy.tones.max_per_hour",
	"policy.ceilings.<source>",
	"budget.daily_usd",
	"prices.<model>.input",
	"prices.<model>.output",
	"prices.<model>.cache_read",
	"surface.device",
	"surface.screens",
	"surface.buttons.<button>",
	"surface.offline.url",
	"surface.offline.format",
	"surface.offline.every_s",
}

// schemaRow is one key's row in the reference's tables:
// | `key` | type | default | meaning |
var schemaRow = regexp.MustCompile("^\\| `([^`]+)` \\|([^|]*)\\|([^|]*)\\|([^|]*)\\|$")

// TestPrintSchemaListsEveryKey checks that check --print-schema prints a
// Markdown reference of every key the loader accepts, each with its type,
// its default and what it means (seam S1-1; R11.4).
func TestPrintSchemaListsEveryKey(t *testing.T) {
	stdout, stderr, code := llmBar(t, "check", "--print-schema")
	if code != 0 || stderr != "" {
		t.Fatalf("check --print-schema: exit %d, stderr %q; want 0", code, stderr)
	}
	if !strings.HasPrefix(stdout, "# ") {
		t.Errorf("the reference doesn't start with a Markdown heading:\n%s", stdout)
	}
	var keys []string
	for _, line := range strings.Split(stdout, "\n") {
		m := schemaRow.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		keys = append(keys, m[1])
		for i, col := range []string{"type", "default", "meaning"} {
			if strings.TrimSpace(m[i+2]) == "" {
				t.Errorf("%s has no %s: %q", m[1], col, line)
			}
		}
	}
	got, want := slices.Sorted(slices.Values(keys)), slices.Sorted(slices.Values(schemaKeys))
	if !slices.Equal(got, want) {
		t.Errorf("the reference's keys are\n%q\nwant\n%q", got, want)
	}
}
