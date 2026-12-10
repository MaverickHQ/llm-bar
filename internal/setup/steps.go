package setup

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/device"
	"github.com/MaverickHQ/llm-bar/internal/doctor"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/secrets"
	"github.com/MaverickHQ/llm-bar/internal/surface"
)

// The Setup line's stations (D38, D39): lane page's (phase 3, design
// §Lanes; tasks 7.1 and 7.2). The page keeps no state of its own: each
// station's state is worked out on every call, from the files, doctor's
// report, the last pairing and serve's status, so a newcomer can close the
// tab and carry on later (R1.7), and a step done from the terminal shows as
// done.

// boardNow is First board's clock, for its 60 s (R9.2). Tests fake it.
var boardNow = time.Now

// stationOrder is the Setup line's stations, in its order (R1.2, D39),
// as steps.mjs's STATIONS. firewall is listed only while doctor's firewall
// check fails.
var stationOrder = []string{"mac", "tfl", "ai", "stops", "lines", "look", "flash", "wifi", "pair", "firewall", "login", "board"}

// macChecks are doctor's checks This Mac is done by (D39): llm-bar's folder,
// the Mac's key, the app and serve's port.
var macChecks = []string{doctor.CheckFolder, doctor.CheckHostKey, doctor.CheckApp, doctor.CheckPort}

// stations answers GET /api/setup, as a SetupAnswer. It writes nothing:
// doctor runs only once its folder and the Mac's key are there, made by a
// check, the page's or the terminal's, so a newcomer's This Mac is to do
// until one runs.
func (s *Server) stations(w http.ResponseWriter, r *http.Request) {
	ans, err := s.setupNow(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

// lineNow is what the Setup line is worked out from.
type lineNow struct {
	app      config.App
	problems []config.Problem // check's, with the missing ones (D52), for the profile
	profile  string           // the profile's path, "" while there's none
	present  map[secrets.Place]bool
	keysErr  error // why the secrets file was refused, if it was
	bars     []devices.Device
	barsErr  error
	report   *doctor.Report // nil until a check has made the Mac's key
	shipped  string         // the firmware's version the page ships
	usbFW    string         // the version the bar on USB said, at the last pairing
	linked   map[string]string
	sent     bool // serve has sent a linked bar a board card
	serving  bool // serve answers on its control socket
}

// setupNow works out the Setup line now.
func (s *Server) setupNow(ctx context.Context) (SetupAnswer, error) {
	var n lineNow
	hasProfile, err := fileThere(s.cfg.Profile)
	if err != nil {
		return SetupAnswer{}, err
	}
	if hasProfile {
		n.profile = s.cfg.Profile
	}
	n.app, n.problems = config.Load(s.cfg.App, n.profile, s.cfg.Secrets, config.WithRegistry(s.cfg.Registry), config.WithMissing())
	n.present, n.keysErr = secrets.Present(s.cfg.Secrets)
	if n.app.Providers == nil { // the profile isn't TOML: the app's keys are still known
		n.app, _ = config.Load(s.cfg.App, "", s.cfg.Secrets, config.WithRegistry(s.cfg.Registry))
	}
	n.bars, n.barsErr = pairedNow()
	home, err := os.UserHomeDir()
	if err != nil {
		return SetupAnswer{}, err
	}
	if there, _ := fileThere(filepath.Join(home, ".config", "llm-bar", surface.HostKeyFile)); there {
		rep, err := s.doctorReport(false)
		if err != nil {
			return SetupAnswer{}, err
		}
		n.report = &rep
	}
	n.shipped = device.Version()
	if fw, err := LoadFirmware(s.cfg.Firmware); err == nil {
		n.shipped = fw.Version
	}
	n.usbFW = s.pairSlot().lastFW()
	n.linked = map[string]string{}
	if ev := s.serveStatus(ctx); ev.Status != nil {
		n.serving = true
		for _, d := range ev.Status.Devices {
			if d.Connected {
				n.linked[d.Name] = d.FW
				n.sent = n.sent || d.BoardSent != nil
			}
		}
	}

	anyKey := false
	for _, k := range secrets.Keys(n.app) {
		anyKey = anyKey || k.IsSet(n.present)
	}
	ans := SetupAnswer{FirstRun: !hasProfile && !anyKey && len(n.bars) == 0 && n.barsErr == nil, Stations: []Station{}}
	for _, id := range stationOrder {
		state, listed := s.stationState(id, n)
		if listed {
			ans.Stations = append(ans.Stations, Station{ID: id, State: state, Facts: s.stationFacts(id, n)})
		}
	}
	return ans, nil
}

// stationFacts are what station id shows of its state beyond it, for the
// page's preview (R1.5): Pair's offer, while the bar on USB has one, why
// the bar would refuse the Mac's name, if it would (phase 6's R4.1), and the
// paired bars, by name, from devices.toml (phase 6's R5.1, D82: a confirm's
// 409 after its bar paired goes on to joining); and First board's linked
// bars, by name. nil for none: never a secret.
func (s *Server) stationFacts(id string, n lineNow) map[string]any {
	switch id {
	case "pair":
		facts := map[string]any{}
		if s.pairSlot().offerOut() {
			facts["offer"] = true
		}
		if _, refused := s.hostRefused(); refused != nil {
			facts["host_refused"] = refused
		}
		if len(n.bars) > 0 {
			names := make([]string, len(n.bars))
			for i, d := range n.bars {
				names[i] = d.Name
			}
			facts["bars"] = names
		}
		if len(facts) > 0 {
			return facts
		}
	case "board":
		return s.boardFacts(n)
	}
	return nil
}

// boardWait is how long First board waits, with a bar paired and nothing
// linked, before it names the likeliest cause (R9.2).
const boardWait = 60 * time.Second

// A boardWatch is when a page's First board began to wait with nothing
// linked; zero while it isn't.
type boardWatch struct {
	mu    sync.Mutex
	since time.Time
}

// boardWatches are each server's.
var boardWatches sync.Map // *Server → *boardWatch

// boardFacts are First board's facts once there's a bar to wait for (R9.1,
// R9.2): its progress, waiting, linked or board_sent; the bars linked; and,
// 60 s into a wait with nothing linked, why, the likeliest cause, from the
// join watch, serve's status and doctor's firewall check.
func (s *Server) boardFacts(n lineNow) map[string]any {
	v, _ := boardWatches.LoadOrStore(s, &boardWatch{})
	w := v.(*boardWatch)
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(n.linked) > 0 {
		w.since = time.Time{}
		progress := "linked"
		if n.sent {
			progress = "board_sent"
		}
		return map[string]any{"progress": progress, "linked": slices.Sorted(maps.Keys(n.linked))}
	}
	if len(n.bars) == 0 {
		return nil // no bar to wait for: First board waits for its stations
	}
	now := boardNow()
	if w.since.IsZero() {
		w.since = now
	}
	facts := map[string]any{"progress": "waiting"}
	if now.Sub(w.since) >= boardWait {
		cause, detail := s.boardCause(n)
		facts["why"] = map[string]any{"cause": cause, "detail": detail}
	}
	return facts
}

// boardCause is the likeliest cause of nothing linking, in words (R9.2):
// the bar didn't join its Wi-Fi, by the join watch; serve isn't running;
// the firewall blocks llm-bar, by doctor; or else the bar's screen says.
func (s *Server) boardCause(n lineNow) (cause, detail string) {
	if j := s.pairSlot().lastJoin(); j != nil && j.Result != "joined" {
		if j.Result == "refused" {
			return "join_refused", j.Detail
		}
		return "join_not_seen", j.Detail
	}
	if !n.serving {
		if homebrewed(executable()) { // Run at login's command on Homebrew (phase 6's R2.4, D78)
			return "no_serve", "llm-bar serve isn't running, so nothing answers the bar when it calls. Run at login starts it: press Start serve now there, or run in Terminal: " + brewStart
		}
		return "no_serve", "llm-bar serve isn't running, so nothing answers the bar when it calls. Turn on Run at login, and run the command it gives in Terminal."
	}
	if c, ok := checkOf(n.report, doctor.CheckFirewall); ok && !c.OK {
		return "firewall", "The firewall is " + c.Detail + ". " + c.Fix
	}
	return "not_linked", "The bar hasn't called this Mac yet. Its screen says why it can't link: check it's on, and in reach of its Wi-Fi."
}

// stationState is station id's state by n (D39), and whether the line lists
// it.
func (s *Server) stationState(id string, n lineNow) (string, bool) {
	done := func(ok bool) string {
		if ok {
			return StationDone
		}
		return StationToDo
	}
	switch id {
	case "mac":
		if n.report == nil {
			return StationToDo, true
		}
		for _, c := range n.report.Checks {
			if slices.Contains(macChecks, c.ID) && !c.OK {
				return StationNeedsYou, true
			}
		}
		return StationDone, true
	case "tfl":
		if n.keysErr != nil {
			return StationNeedsYou, true
		}
		k, err := secrets.Find(n.app, "tfl")
		if err != nil || !k.IsSet(n.present) {
			return StationToDo, true
		}
		if m := s.memo(k.Name); m.result == "refused" && m.testMark == secrets.Mark(s.cfg.Secrets, k.Place) {
			return StationNeedsYou, true
		}
		return StationDone, true
	case "ai", "stops", "lines", "look":
		return s.profileStation(id, n), true
	case "flash":
		fw := n.usbFW
		for _, v := range n.linked {
			if v == n.shipped {
				fw = v
			}
		}
		return done(n.shipped != "" && fw == n.shipped), true
	case "wifi":
		// done once a bar is linked; or, for the page's life, once a pairing
		// here gave the bar its networks, unless its join then failed: the
		// networks are what to fix (7.8's review, the mockup's)
		if len(n.linked) > 0 {
			return StationDone, true
		}
		slot := s.pairSlot()
		if slot.pairedPort() == "" {
			return StationToDo, true
		}
		if j := slot.lastJoin(); j != nil && j.Result != "joined" {
			return StationNeedsYou, true
		}
		return StationDone, true
	case "pair":
		if n.barsErr != nil {
			return StationNeedsYou, true
		}
		return done(len(n.bars) > 0), true
	case "firewall":
		c, ok := checkOf(n.report, doctor.CheckFirewall)
		return StationNeedsYou, ok && !c.OK
	case "login":
		c, ok := checkOf(n.report, doctor.CheckLogin)
		return done(ok && c.OK), true
	case "board":
		return done(n.sent), true
	}
	return StationToDo, false
}

// profileStation is the state of id, one of the profile's stations (D39,
// D52): to do while the profile file itself hasn't set its part, whatever
// the app's example defaults hold (O-33); needs you while check finds its
// part wrong, or the profile won't load; else done. The AI station also
// needs a key for the provider it chooses, and that provider's terms
// accepted (R7.5).
func (s *Server) profileStation(id string, n lineNow) string {
	if n.profile == "" {
		return StationToDo
	}
	missing, wrong := false, false
	for _, p := range n.problems {
		if p.File != n.profile {
			continue
		}
		if p.Field == "" && !p.Missing { // the whole file: it won't load
			return StationNeedsYou
		}
		if !fieldOf(p.Field, stationParts[id]) {
			continue
		}
		if p.Missing {
			missing = true
		} else {
			wrong = true
		}
	}
	switch {
	case wrong:
		return StationNeedsYou
	case missing:
		return StationToDo
	case id != "ai" || n.app.ChosenProvider == config.NoAI:
		return StationDone
	case len(config.NeedsOwner(n.app)) > 0:
		return StationNeedsYou
	}
	k, err := secrets.Find(n.app, n.app.ChosenProvider)
	if err == nil && !k.IsSet(n.present) {
		return StationToDo
	}
	return StationDone
}

// fieldOf is whether field, as check names it, is one of tables' or under
// one: "session.default", or "sessions[0].days" for a list's entry.
func fieldOf(field string, tables []string) bool {
	return slices.ContainsFunc(tables, func(t string) bool {
		return field == t || strings.HasPrefix(field, t+".") || strings.HasPrefix(field, t+"[")
	})
}

// checkOf is doctor's check id in report, if report has it.
func checkOf(report *doctor.Report, id string) (doctor.Check, bool) {
	if report == nil {
		return doctor.Check{}, false
	}
	i := slices.IndexFunc(report.Checks, func(c doctor.Check) bool { return c.ID == id })
	if i < 0 {
		return doctor.Check{}, false
	}
	return report.Checks[i], true
}

// pairedNow are the bars devices.toml holds.
func pairedNow() ([]devices.Device, error) {
	path, err := devicesFile()
	if err != nil {
		return nil, err
	}
	return devices.Load(path)
}

// fileThere is whether a file is at path; "" is none.
func fileThere(path string) (bool, error) {
	if path == "" {
		return false, nil
	}
	_, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}
