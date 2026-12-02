package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// TestEmuScreensMatchGoldens (S1-10; phase 2's R6.1, R7.8, R9, R11): every
// screen of R7.8, made by real traffic (serve, fixturesrv, the fake LLM),
// in each theme, platform, tracker and map, against e2e/goldens/ (platform's
// at its top, the others' in e2e/goldens/<theme>/: goldenPath). They're
// phase 1's goldens redrawn in the look, with the off and start screens.
// The goldens are made by this test, so the lane's review checks each by
// eye against the approved mockup's sheets (mockup/shots/sheet-*.png).
//
// A screen is mostly taken in each theme in turn by changing the profile's
// [display] theme and having serve reload it (setTheme), as the setup page
// does (D32): serve sends the device a setup naming the theme, the time and
// the current cards, and the firmware redraws without a restart (R6.4). A
// reload clears every card the old app made and polls again
// (pipeline.Reload), so a card no poll makes again is made again after each:
// BOOT for following, and `llm-bar ask` for an answer. A brief is made once
// a morning, so Monday's run starts serve again in each theme instead, and
// the offline screen, with serve gone, is Saturday's other exception.
//
// Most screens show the device's clock, which it keeps from serve's time
// lines, at its hello and at each reload. So that a golden shows the same
// minute in every run, serve's clock runs at slowClock, a twentieth of the
// real rate: a run of under 10 minutes moves it by under 30 s, so from
// 23:14:00 on Saturday, or 07:31:59.9 on Monday, it stays in that minute,
// and every screen is taken within 10 s of the time line that set the
// device's clock. The offline screen is the one exception: it's taken 60 s
// and more after serve has gone, so its clock reads the next minute, 23:15.
//
// Saturday night, at the fixture's time, with LTZ1294's arrival alone,
// polled every 100 ms of serve's clock (2 s):
//   - credits, in each theme for the 3 s after each setup (R14.2);
//   - start: the off card, bright, with the four lengths as buttons;
//   - off: the same, dimmed after 60 s with no input (R5.1): no title or
//     buttons. A setup doesn't brighten the bar, so each reload keeps it dim;
//   - board, once `llm-bar on --for 1h` starts a session: the 453's row and
//     the session's strip, on until 00:14;
//   - follow, after BOOT's act going: with no vehicle arrivals in
//     fixturesrv, the due time only (R11.3), as TestEmuGoingShowsFollow;
//   - answer: the fake LLM's "Marylebone:" and "453 in 8 min", within the
//     firmware's caps of 26 a line, and grounded as
//     TestAskCLIAnswersOnDeviceAndStdout's is: 453 is a lineName, and 8 is
//     LTZ1294's timeToStation of 484 s. It shows over the screen, its line
//     in the small dots, as a notice's and a brief's are (ADR 0021's
//     decision 1);
//   - stale: the arrivals answer 500 once the 453's row is back, and two
//     polls later the row is marked stale (phase 1's R2.6);
//   - offline: with the arrivals back and serve gone, the device fetches
//     fixturesrv's copy of the Countdown feed itself (R9.6), and each row's
//     time stays whole, the line cut before it (decision 19). Serve is
//     started again in each theme for its own offline screen.
//
// Monday morning, at 07:31:59.9, with no arrivals and one disruption, in a
// session on until 08:31, with serve started again for each theme:
//   - brief: the brief the fake LLM composes at 07:32 ("Buses running, dry
//     morning", 26 characters), with the weather's own line under it
//     ("9-10C, dry", as TestBriefOnDeviceAtScheduledTime works it out; phase
//     1's ADR 0019), on the brief screen (PWR twice from the board, past
//     tube);
//   - notice: the disruption's notice, which the fake LLM triages as minor,
//     so it isn't an interrupt (the example's policy), with triage's line,
//     "Diverted from your stop", 23 characters (PWR once more);
//   - board-marker, the template's note (phase 2's R9.5; phase 1's
//     board-marker, redrawn): serve again, with the fake LLM given no
//     triage, so the op fails and the disruption's template words the
//     notice, with the note "template" (PWR three times).
//
// Pairing: a fresh instance shows it in platform, the default; in tracker
// and map, an instance whose storage holds only a setup naming the theme,
// as the pairing scene's device that restarts unpaired keeping its setup.
// It reads "pair via usb" and "run llm-bar setup on the mac" (phase 3's
// R5.4, 4.4). All three are in the pairing subtest, so `-run
// TestEmuScreensMatchGoldens/pairing -update` rewrites only theirs.
func TestEmuScreensMatchGoldens(t *testing.T) {
	t.Run("pairing", func(t *testing.T) {
		for _, theme := range themes {
			t.Run(theme, func(t *testing.T) {
				var e *emu
				if theme == "platform" {
					e = newEmu(t)
				} else {
					e = newEmuStored(t, storedSetup(t, theme))
					e.waitTheme(t, theme, 20*time.Second)
				}
				walk{t, e, nil}.shows(theme, "pairing", "pair via usb", "run llm-bar setup on the mac")
			})
		}
	})

	t.Run("saturday night", func(t *testing.T) {
		e := newEmu(t)
		e.inRange(t)
		e.waitUnpaired(t)

		r := newEmuRig(t)
		r.onlyArrival(t, "LTZ1294")
		r.writeEmuApp(t, func(app string) string { return replaceOnce(t, app, `every  = "30s"`, `every  = "100ms"`) })
		toolTurn := r.llmScriptAt(t, "turn0.jsonl", `{"op":"ask","input_sha256":"*","tool_use":[{"name":"arrivals","input":{"stop":"490000173RC"}}]}`)
		answerTurn := r.llmScriptAt(t, "turn1.jsonl", `{"op":"ask","input_sha256":"*","output":{"understood":"Marylebone:","lines":["453 in 8 min"]}}`)
		e.provision(t, r)
		serving := func(theme string) []string {
			return []string{"--clock", fixtureTime, "--speed", slowClock, "--profile", r.emuProfile(t, theme),
				"--llm-script", toolTurn, "--llm-script", answerTurn}
		}
		r.serve(t, serving("platform")...)
		e.waitShown(t, 30*time.Second, "travel-bar is off")
		w := walk{t, e, r}

		for _, theme := range themes {
			w.credits(theme)
			w.screen(theme, "start", nil, "start travel-bar for", "travel-bar is off", "30 min", "2 h")
		}

		at := r.setTheme(t, "platform")
		time.Sleep(time.Until(at.Add(creditsFor)))
		e.waitGone(t, 70*time.Second, "30 min") // dimmed, 60 s after the last input
		w.every("off", nil, "travel-bar is off")

		r.on(t, "--for", "1h")
		w.every("board", nil, "453", "Marylebone", "8 min", "on until 00:14")
		w.every("follow", func() { e.press(t, "boot", 100) }, "453 Marylebone", "walk", "due 8") // act going
		ask := func() {
			if _, stderr, code := r.llmBarCLI(t, "ask", "When is the next 453 to Marylebone?"); code != 0 {
				t.Fatalf("ask: exit %d, stderr %q", code, stderr)
			}
		}
		w.every("answer", ask, "Marylebone:", "453 in 8 min")

		for _, theme := range themes {
			r.fx.Script(arrivalsURL, fixturesrv.Reply{File: "tfl/arrivals_1.json"})
			w.screen(theme, "stale", func() {
				if theme != "map" {
					e.waitShown(t, 10*time.Second, "453", "Marylebone")
				}
				r.fx.Script(arrivalsURL, fixturesrv.Reply{Status: 500})
				time.Sleep(5 * time.Second) // two polls, 4 s
			}, "453", "Marylebone")
		}
		r.fx.Script(arrivalsURL, fixturesrv.Reply{File: "tfl/arrivals_1.json"})
		for i, theme := range themes {
			if i == 0 {
				r.setTheme(t, theme)
			} else {
				r.serve(t, serving(theme)...)
				r.on(t, "--for", "1h")
				r.waitConnected(t, 45*time.Second) // the device dials again within its backoff, 30 s
			}
			e.waitTheme(t, theme, 5*time.Second)
			w.offline(theme)
		}
	})

	t.Run("monday morning", func(t *testing.T) {
		e := newEmu(t)
		e.inRange(t)
		e.waitUnpaired(t)
		r := newEmuRig(t)
		r.fixture(t, "tfl/arrivals_1.json", []byte("[]"))
		oneDisruption(t, r)
		brief := `{"op":"brief","input_sha256":"*","output":{"lines":["Buses running, dry morning"]}}`
		triaged := r.llmScriptAt(t, "triaged.jsonl", brief,
			`{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"minor","line":"Diverted from your stop"}}`)
		untriaged := r.llmScriptAt(t, "untriaged.jsonl", brief)
		mondayWeather(t, r)
		e.provision(t, r)
		w := walk{t, e, r}
		pwr := func(n int) {
			for range n {
				e.press(t, "pwr", 100)
			}
		}
		// Serve, again in each theme and with each script, once the last
		// has gone: the device dials again within its backoff, 30 s.
		serving := func(theme, script string) {
			r.serve(t, "--clock", "2026-11-02T07:31:59.9Z", "--speed", slowClock, "--profile", r.emuProfile(t, theme), "--llm-script", script)
			r.on(t, "--for", "1h")
			r.waitConnected(t, 45*time.Second)
			e.waitTheme(t, theme, 5*time.Second)
			time.Sleep(creditsFor)
		}
		for i, theme := range themes {
			if i > 0 {
				r.stop()
			}
			serving(theme, triaged)
			pwr(2)
			w.shows(theme, "brief", "Buses running, dry morning")
			pwr(1)
			w.shows(theme, "notice", "Diverted from your stop")

			r.stop()
			serving(theme, untriaged)
			pwr(3)
			w.shows(theme, "board-marker", "template")
		}
	})
}

// slowClock is serve's --speed in TestEmuScreensMatchGoldens: its clock runs
// at a twentieth of the real rate.
const slowClock = "0.05"

// creditsFor is how long a setup's credits hold the screen (app.c's
// CREDITS_MS, 3 s; phase 1's R9.10), and a little more.
const creditsFor = 3300 * time.Millisecond

// storedSetup is the pairing scene's setup (testdata/screens/pairing.ndjson:
// travel-bar's), naming theme, with its offline fetch on a loopback port
// nothing listens on, so a device that ran it would never reach TfL (R13.1).
func storedSetup(t *testing.T, theme string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "screens", "pairing.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	setup, _, _ := strings.Cut(string(b), "\n")
	setup = replaceOnce(t, setup, `"theme":"platform"`, `"theme":"`+theme+`"`)
	setup = replaceOnce(t, setup, `"url":"https://countdown.api.tfl.gov.uk/interfaces/ura/instant_V1?StopCode2=490000173RC&ReturnList=LineName,DestinationName,EstimatedTime"`, `"url":"http://127.0.0.1:9/countdown.json"`)
	return setup
}

// A walk takes one run's screens, each in each theme.
type walk struct {
	t *testing.T
	e *emu
	r *rig
}

// shows matches the screen shown in theme with its golden, once it shows
// every one of texts, in a dot theme; the map's crisp text isn't read (the
// kit's emulator can't, D25).
func (w walk) shows(theme, name string, texts ...string) {
	w.t.Helper()
	if theme != "map" {
		w.e.waitShown(w.t, 30*time.Second, texts...)
	}
	w.e.matchGolden(w.t, theme, name, 5*time.Second)
}

// credits reloads the profile with theme and matches the credits the setup
// brings, within the 3 s they show for.
func (w walk) credits(theme string) {
	w.t.Helper()
	at := w.r.setTheme(w.t, theme)
	w.e.waitTheme(w.t, theme, 2*time.Second)
	if theme != "map" {
		w.e.waitShown(w.t, 2*time.Second, "Powered by TfL Open Data")
	}
	w.e.matchGolden(w.t, theme, "credits", time.Until(at.Add(2900*time.Millisecond)))
}

// screen reloads the profile with theme and, once the credits have gone,
// runs to, if set, to make the screen's card again; then it's shows.
func (w walk) screen(theme, name string, to func(), texts ...string) {
	w.t.Helper()
	at := w.r.setTheme(w.t, theme)
	w.e.waitTheme(w.t, theme, 5*time.Second)
	time.Sleep(time.Until(at.Add(creditsFor)))
	if to != nil {
		to()
	}
	w.shows(theme, name, texts...)
}

// every is screen in each theme.
func (w walk) every(name string, to func(), texts ...string) {
	w.t.Helper()
	for _, theme := range themes {
		w.screen(theme, name, to, texts...)
	}
}

// offline waits past the credits for the 453's row, then stops serve. Once
// the device has fetched the Countdown feed itself, 60 s after the link went
// (R9.6), it matches the offline screen in theme. The cards serve sent have
// expired by then on the device's clock (the example's arrivals expire
// after 60 s), so the board holds the fetched rows.
func (w walk) offline(theme string) {
	w.t.Helper()
	time.Sleep(creditsFor)
	if theme != "map" {
		w.e.waitShown(w.t, 10*time.Second, "453", "Marylebone")
	}
	fetched := func() int {
		n := 0
		for _, q := range w.r.fx.Requests() {
			if q.Method == "GET" && q.Path == "/tfl/countdown.json" {
				n++
			}
		}
		return n
	}
	before := fetched()
	w.r.stop()
	deadline := time.Now().Add(100 * time.Second)
	for fetched() == before {
		if time.Now().After(deadline) {
			w.t.Fatalf("the device didn't fetch the Countdown feed within 100 s of serve going")
		}
		time.Sleep(500 * time.Millisecond)
	}
	w.shows(theme, "offline", "due now") // whole beside the offline marker, the line cut before it (ADR 0021's decision 19)
}
