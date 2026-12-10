package setup

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// searchTimeout bounds a search and its details together.
const searchTimeout = 10 * time.Second

// errNoTfL is what a search says when TfL didn't answer it: fixed, so no
// error of the pack's (whose text may hold a URL) reaches the page.
var errNoTfL = errors.New("the stop search couldn't reach TfL")

// A stop is one the search offers (R12.3, D34): its id, name, letter,
// towards and routes, as the tfl pack's stop_search and stop_details give
// them; and the 5-digit code on its sign, where TfL gives it (phase 4's
// D67), which the name search's tools don't.
type stop struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Letter  string   `json:"letter"`
	Towards string   `json:"towards"`
	Routes  []string `json:"routes"`
	Code    string   `json:"code,omitempty"`
}

// giveTools makes each of the app's poll sources, as serve does, without
// running them, so each pack's tools reach the API the app gives its
// sources, with their key (packs/tfl's settings). Nothing is fetched. A
// source that can't be made is the app's to fix, and check says so.
func giveTools(cfg Config) {
	if cfg.Registry == nil || cfg.App == "" {
		return
	}
	a, _ := config.Load(cfg.App, cfg.Profile, cfg.Secrets, config.WithRegistry(cfg.Registry))
	for _, src := range a.Sources {
		def, ok := cfg.Registry.Source(src.Pack)
		if !ok || def.Kind != kit.KindPoll || def.Poll == nil {
			continue
		}
		pack, _, _ := strings.Cut(src.Pack, ".")
		def.Poll(src.Params, a.Secrets[pack])
	}
}

// stops answers GET /api/stops?q=: the stops TfL's search finds for q, a
// name or the 5-digit code on a stop's sign, through the tfl pack, which
// holds the key (D34). Each match's details give its letter, towards and
// routes; a match with neither a letter nor a towards, such as a stop area,
// or with no routes (checkpoint 11.2's F7), isn't a stop the page can save,
// and isn't offered, but a stop pair's or cluster's stops are, from the same
// details (phase 6's D77, offer). A q that TfL knows as a bus route gives
// the route's stops near home instead (phase 4's D67, stops_route.go).
func (s *Server) stops(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if err := checkQuery(q); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if !s.searches.allow(time.Now()) {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, errors.New("at most 2 searches a second reach TfL: try again"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), searchTimeout)
	defer cancel()
	if mayBeRoute(q) {
		if found, isRoute := s.routeStops(ctx, q); isRoute {
			s.searchRoute(ctx, w, found)
			return
		}
	}
	var matches []stop
	if err := s.callTool(ctx, "tfl.stop_search", map[string]any{"query": q}, &matches); err != nil {
		writeError(w, http.StatusBadGateway, errNoTfL)
		return
	}
	ids := make([]string, len(matches))
	for i, m := range matches {
		ids[i] = m.ID
	}
	details := map[string]detail{}
	if len(ids) > 0 {
		var ds []detail
		// A failed details call is an error, not "no stop": without the details no stop has its routes.
		if err := s.callTool(ctx, "tfl.stop_details", map[string]any{"ids": ids}, &ds); err != nil {
			writeError(w, http.StatusBadGateway, errNoTfL)
			return
		}
		for _, d := range ds {
			details[d.ID] = d
		}
	}
	answerStops(w, offer(matches, details))
}

// maxOffered is the most stops a search offers (phase 6's R1.4).
const maxOffered = 30

// A detail is a stop as the tfl pack's stop_details gives it, with, for a
// stop pair or cluster, its stops (phase 6's D77).
type detail struct {
	stop
	Stops []stop `json:"stops"`
}

// offer is the stops the search offers, from its matches, in TfL's order,
// and their details: each match the page may offer, with its details'
// letter, towards and routes; and after it, if it's a stop pair or cluster,
// which isn't a stop, its stops the page may offer (phase 6's D77). Each is
// cleaned (cleanStop). A stop is offered once: a match in its own place, and
// a pair's stop only if no match offers it and no earlier pair did. At most
// maxOffered are, the first in that order.
func offer(matches []stop, details map[string]detail) []stop {
	own := make([]stop, len(matches))
	isOffered := make([]bool, len(matches))
	matched := map[string]bool{} // the matches offered in their own place
	for i, m := range matches {
		if d, ok := details[m.ID]; ok {
			m.Name = cmp.Or(d.Name, m.Name)
			m.Letter = cmp.Or(d.Letter, m.Letter)
			m.Towards = cmp.Or(d.Towards, m.Towards)
			if len(d.Routes) > 0 {
				m.Routes = d.Routes
			}
		}
		clean, ok := cleanStop(m)
		own[i], isOffered[i] = clean, offered(clean, ok)
		if isOffered[i] {
			matched[clean.ID] = true
		}
	}
	out := []stop{}
	seen := map[string]bool{}
	add := func(s stop) {
		if len(out) < maxOffered && !seen[s.ID] {
			seen[s.ID] = true
			out = append(out, s)
		}
	}
	for i, m := range matches {
		if isOffered[i] {
			add(own[i])
		}
		for _, c := range details[m.ID].Stops {
			if clean, ok := cleanStop(c); offered(clean, ok) && !matched[clean.ID] {
				add(clean)
			}
		}
	}
	return out
}

// noMatch is the hint of a search that offers no stop (phase 4's R14.4,
// D67): where the code is that the search takes.
const noMatch = "No stop matches. The 5-digit code is printed on the stop's sign, under its name: search for it."

// A stopsAnswer is GET /api/stops's answer: the stops the search offers,
// and, when it offers none, a hint, which the page shows in their place
// (noMatch, or the route search's noHome).
type stopsAnswer struct {
	Stops []stop `json:"stops"`
	Hint  string `json:"hint,omitempty"`
}

// answerStops answers a search with the stops it offers, and, if there are
// none, with noMatch as its hint.
func answerStops(w http.ResponseWriter, out []stop) {
	ans := stopsAnswer{Stops: out}
	if len(out) == 0 {
		ans.Hint = noMatch
	}
	writeJSON(w, http.StatusOK, ans)
}

// offered is whether the search offers clean, cleanStop's stop, which ok
// says it may: a stop with neither a letter nor a towards, such as a stop
// area, or with no routes, isn't a stop the page can save.
func offered(clean stop, ok bool) bool {
	return ok && (clean.Letter != "" || clean.Towards != "") && len(clean.Routes) > 0
}

// stopID, routeName and stopCode are the shapes of a TfL stop's id, a bus
// route's name and the code on a stop's sign that the page may add to the
// profile or show.
var (
	stopID    = regexp.MustCompile(`^[0-9A-Za-z]{4,20}$`)
	routeName = regexp.MustCompile(`^[0-9A-Za-z]{1,5}$`)
	stopCode  = regexp.MustCompile(`^[0-9]{5}$`)
)

// cleanStop is m as the page may offer it, and whether it may (design
// §Threat notes; lane review's W1). The page adds a stop's id, towards and
// routes to the profile, whose places go into the ops' prompts and the
// offline fetch's URL, so TfL's text is untrusted here too: a stop whose id
// isn't a stop id's shape isn't offered, a route that isn't a route name's is
// dropped, a code that isn't 5 digits is too, and the name, letter and
// towards are one line each, of at most protocol.MaxText characters.
func cleanStop(m stop) (stop, bool) {
	if !stopID.MatchString(m.ID) {
		return m, false
	}
	m.Name, m.Letter, m.Towards = oneLine(m.Name), oneLine(m.Letter), oneLine(m.Towards)
	if !stopCode.MatchString(m.Code) {
		m.Code = ""
	}
	routes := []string{}
	for _, r := range m.Routes {
		if routeName.MatchString(r) {
			routes = append(routes, r)
		}
	}
	m.Routes = routes
	return m, true
}

// controls is a run of control characters, such as a line break, with the
// spaces around it.
var controls = regexp.MustCompile(`\s*\p{Cc}[\s\p{Cc}]*`)

// oneLine is s with each run of control characters, and the spaces around
// it, made one space, trimmed, and cut to protocol.MaxText characters with
// "…". TfL's own spacing is kept otherwise.
func oneLine(s string) string {
	s = strings.TrimSpace(controls.ReplaceAllString(s, " "))
	if utf8.RuneCountInString(s) <= protocol.MaxText {
		return s
	}
	return string([]rune(s)[:protocol.MaxText-1]) + "…"
}

// maxQuery is the longest query the search takes, in characters (R13.4).
const maxQuery = 40

// checkQuery refuses a query TfL isn't sent (R13.4): an empty one, one
// longer than maxQuery characters, or one holding anything but letters,
// digits, spaces, ', & and -.
func checkQuery(q string) error {
	if strings.TrimSpace(q) == "" {
		return errors.New("search for a stop's name, or the 5-digit code on its sign")
	}
	if utf8.RuneCountInString(q) > maxQuery {
		return fmt.Errorf("a search is at most %d characters", maxQuery)
	}
	for _, c := range q {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) && !strings.ContainsRune(" '&-", c) {
			return errors.New("a search holds only letters, digits, spaces, ', & and -")
		}
	}
	return nil
}

// searchesPerSecond is how many searches a second may reach TfL (R13.4).
const searchesPerSecond = 2

// A window lets at most searchesPerSecond searches through in any second.
type window struct {
	mu   sync.Mutex
	sent []time.Time // the searches let through in the last second
}

// allow reports whether a search at now may reach TfL, and counts it if so.
func (w *window) allow(now time.Time) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	recent := w.sent[:0]
	for _, t := range w.sent {
		if now.Sub(t) < time.Second {
			recent = append(recent, t)
		}
	}
	w.sent = recent
	if len(w.sent) >= searchesPerSecond {
		return false
	}
	w.sent = append(w.sent, now)
	return true
}

// callTool calls the registered tool name with in, and decodes its answer
// into out.
func (s *Server) callTool(ctx context.Context, name string, in, out any) error {
	var tool kit.Tool
	if s.cfg.Registry != nil {
		tool, _ = s.cfg.Registry.Tool(name)
	}
	if tool == nil {
		return fmt.Errorf("llm-bar has no %s", name)
	}
	b, err := json.Marshal(in)
	if err != nil {
		return err
	}
	res, err := tool.Call(ctx, b)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(res, out); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}
