package setup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

// maxBody bounds a request's body: a draft is a few kilobytes.
const maxBody = 1 << 20

// reloadTimeout bounds serve's answer to reload.
const reloadTimeout = 5 * time.Second

// generatedMark ends the first line of a profile the page wrote, so the
// first save can tell a hand-written one, which it keeps as .bak (D31).
const generatedMark = ": written by llm-bar setup. Never commit it."

// A draft is the profile the page sends: the profile's keys as JSON, but
// its places, which are a list of {name, tfl_stop, walk, direction,
// routes} in the owner's order, since the first place is the offline
// fetch's (R10.4) and the profile's places keep the file's order.
type draftReq struct {
	Draft json.RawMessage `json:"draft"`
	// Base is the profile's hash when the page read it (/api/state's).
	Base string `json:"base"`
	// Station is the station whose save this is (R1.8, phase 3's 7.3a): it
	// writes that station's part of the draft beside what the profile file
	// already sets itself, and nothing of the app's example defaults the
	// draft shows (D39, O-33). "" writes the whole draft, as phase 2's page.
	Station string `json:"station,omitempty"`
}

// stationParts are the profile's top-level keys each station's save writes
// (D39): its places; its tube lines and station; its sessions, planned
// sessions, quiet hours and the bar's look; its AI. They're also the fields,
// as check names them, whose problems set the station's state (steps.go's
// profileStation, D52) and whose gaps a save lists as missing, so a station
// is judged on exactly what its save writes.
var stationParts = map[string][]string{
	"stops": {"places"},
	"lines": {"tube_lines", "tube_station"},
	"look":  {"session", "sessions", "quiet_hours", "display"},
	"ai":    {"llm"},
}

// readDraft reads a check's or a save's body, and gives the draft as the
// profile file the page would write at path: for a station's save, its part
// of the draft and the profile file's own keys.
func readDraft(w http.ResponseWriter, r *http.Request, path string) (draftReq, []byte, error) {
	var req draftReq
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	if err := dec.Decode(&req); err != nil {
		return req, nil, fmt.Errorf("the body isn't {draft, base, station}: %w", err)
	}
	draft := req.Draft
	if req.Station != "" {
		var err error
		if draft, err = stationDraft(path, req.Draft, req.Station); err != nil {
			return req, nil, err
		}
	}
	content, err := profileFile(path, draft)
	return req, content, err
}

// stationDraft is draft with only the keys station's save writes, and those
// the profile file at path sets itself (none while there's no file).
func stationDraft(path string, draft json.RawMessage, station string) (json.RawMessage, error) {
	parts, ok := stationParts[station]
	if !ok {
		return nil, fmt.Errorf("no station %q saves the profile: stops, lines, look or ai", station)
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(draft, &m); err != nil || m == nil {
		return nil, errors.New("the draft isn't a profile")
	}
	own := map[string]any{}
	if b, err := os.ReadFile(path); err == nil {
		if err := toml.Unmarshal(b, &own); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for k := range m {
		if _, mine := own[k]; !mine && !slices.Contains(parts, k) {
			delete(m, k)
		}
	}
	return json.Marshal(m)
}

// profileFile is the profile file holding draft, as the page writes it at
// path: a first line saying the page wrote it, the draft's keys, then each
// place's table in the draft's order.
func profileFile(path string, draft json.RawMessage) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(draft))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil || m == nil {
		return nil, errors.New("the draft isn't a profile")
	}
	var places []any
	if v, ok := m["places"]; ok {
		if places, ok = v.([]any); !ok {
			return nil, errors.New("the draft's places aren't a list")
		}
		delete(m, "places")
	}
	var buf bytes.Buffer
	buf.WriteString("# " + tilde(path) + generatedMark + "\n\n")
	body, err := toml.Marshal(tomlValue(m))
	if err != nil {
		return nil, fmt.Errorf("the draft: %w", err)
	}
	buf.Write(body)
	for i, p := range places {
		place, ok := tomlValue(p).(map[string]any)
		name, _ := place["name"].(string)
		if !ok || !bareKey.MatchString(name) {
			return nil, fmt.Errorf("the draft's place %d needs a name of letters, digits, _ and -", i+1)
		}
		delete(place, "name")
		body, err := toml.Marshal(place)
		if err != nil {
			return nil, fmt.Errorf("the draft's places.%s: %w", name, err)
		}
		fmt.Fprintf(&buf, "\n[places.%s]\n", name)
		buf.Write(body)
	}
	return buf.Bytes(), nil
}

// bareKey is a TOML bare key, the only kind of name a place may have.
var bareKey = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

// tomlValue is v, decoded from JSON with numbers kept, as TOML's values: a
// whole number is an integer and any other a float; a list of tables is an
// array of tables; a null is left out.
func tomlValue(v any) any {
	switch x := v.(type) {
	case json.Number:
		if i, err := x.Int64(); err == nil {
			return i
		}
		f, _ := x.Float64()
		return f
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			if e != nil {
				out[k] = tomlValue(e)
			}
		}
		return out
	case []any:
		tables := make([]map[string]any, 0, len(x))
		out := make([]any, 0, len(x))
		for _, e := range x {
			e = tomlValue(e)
			if t, ok := e.(map[string]any); ok {
				tables = append(tables, t)
			}
			out = append(out, e)
		}
		if len(x) > 0 && len(tables) == len(x) {
			return tables
		}
		return out
	}
	return v
}

// problems are what check finds wrong in the app with content as its
// profile, each as check prints it, naming the profile's own path; and the
// stations whose parts it's missing, in the line's order (D52). Missing
// isn't wrong: a key not set yet, or a part the profile doesn't set itself,
// which the app's example fills for serve, doesn't stop a station's save
// (R1.8). A problem with the secrets file is the keys' (D40), not the
// draft's. places says whether the save writes the Stops station's part,
// which needs a stop: with none, the app's example place, and its weather,
// would be the owner's (the pre-board review's W3).
func (s *Server) problems(content []byte, places bool) (wrong, missing []string, err error) {
	draft, remove, err := s.draftFile(content)
	if err != nil {
		return nil, nil, err
	}
	defer remove()
	_, found := config.Load(s.cfg.App, draft, s.cfg.Secrets, config.WithRegistry(s.cfg.Registry), config.WithMissing())
	wrong = []string{}
	if places && !bytes.Contains(content, []byte("\n[places.")) { // profileFile writes each place so, and no key can
		wrong = append(wrong, s.cfg.Profile+": places: add at least one stop: the first is home, and the board needs it")
	}
	gaps := map[string]bool{}
	for _, p := range found {
		switch {
		case p.Missing:
			for id, fields := range stationParts {
				if p.File == draft && fieldOf(p.Field, fields) {
					gaps[id] = true
				}
			}
		case p.File == s.cfg.Secrets || keyNotSet(p):
		default:
			wrong = append(wrong, strings.ReplaceAll(p.String(), draft, s.cfg.Profile))
		}
	}
	missing = []string{}
	for _, id := range stationOrder {
		if gaps[id] {
			missing = append(missing, id)
		}
	}
	return wrong, missing, nil
}

// keyNotSet is whether p is check's problem of a provider an op calls whose
// key isn't set yet ("llm.providers.<name>.key: no key: …"), which is
// missing, not wrong (D52): the AI station sets it. A provider with its own
// base_url and no key named is the app's to fix.
func keyNotSet(p config.Problem) bool {
	return strings.HasPrefix(p.Field, "llm.providers.") && strings.HasSuffix(p.Field, ".key") &&
		strings.HasPrefix(p.What, "no key") && !strings.Contains(p.What, "base_url")
}

// draftFile writes content, a draft's profile file, in a new 0700 temp
// directory under the profile's name, and gives its path and what removes
// it.
func (s *Server) draftFile(content []byte) (string, func(), error) {
	dir, err := os.MkdirTemp("", "llm-bar-setup")
	if err != nil {
		return "", nil, err
	}
	remove := func() { os.RemoveAll(dir) }
	draft := filepath.Join(dir, filepath.Base(s.cfg.Profile))
	if err := os.WriteFile(draft, content, 0o600); err != nil {
		remove()
		return "", nil, err
	}
	return draft, remove, nil
}

// problemsAt are what check finds in the app with the profile file at
// path, which may be "", each as check prints it. A draft's file is named
// as the profile's own path.
func (s *Server) problemsAt(path string) []string {
	_, problems := config.Load(s.cfg.App, path, s.cfg.Secrets, config.WithRegistry(s.cfg.Registry))
	out := []string{}
	for _, p := range problems {
		line := p.String()
		if path != "" && path != s.cfg.Profile {
			line = strings.ReplaceAll(line, path, s.cfg.Profile)
		}
		out = append(out, line)
	}
	return out
}

// check answers POST /api/check: what's wrong with the draft, or nothing,
// and the stations whose parts it's missing (D52), for a station's save, or
// the whole draft's.
func (s *Server) check(w http.ResponseWriter, r *http.Request) {
	req, content, err := readDraft(w, r, s.cfg.Profile)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	problems, missing, err := s.problems(content, req.Station == "" || req.Station == "stops")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Problems []string `json:"problems"`
		Missing  []string `json:"missing"`
		// File is what a save would write, for the changes the page shows
		// before it saves (R12.9).
		File string `json:"file"`
	}{problems, missing, string(content)})
}

// A reloadResult is serve's answer to reload.
type reloadResult struct {
	OK       bool     `json:"ok"`
	Error    string   `json:"error,omitempty"`
	Problems []string `json:"problems,omitempty"`
}

// save answers POST /api/save (R12.9, R13.5, D31; R1.8, D52): the draft, or
// a station's part of it, is written only if the profile is still as the
// page read it (409 if not), nothing in it is wrong (422 with the problems
// if something is) and no place's stop is a stop pair (422 with the pairs'
// stops too: phase 4's R12.2, D65); what's missing doesn't stop it. A hand-written
// profile is kept as <profile>.bak first. Then serve is asked to reload, and
// the answer is the new hash, serve's reply and the stations still missing
// their parts.
func (s *Server) save(w http.ResponseWriter, r *http.Request) {
	req, content, err := readDraft(w, r, s.cfg.Profile)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.saving.Lock()
	defer s.saving.Unlock()
	old, err := os.ReadFile(s.cfg.Profile)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if req.Base != hashOf(old, exists) {
		writeError(w, http.StatusConflict, errors.New("the profile changed on disk since the page read it: reload the page to see it"))
		return
	}
	problems, missing, err := s.problems(content, req.Station == "" || req.Station == "stops")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if len(problems) > 0 {
		writeProblems(w, problems)
		return
	}
	if req.Station == "" || req.Station == "stops" {
		if pairs := s.stopPairs(r.Context(), req.Draft); len(pairs) > 0 {
			refusePairs(w, s.cfg.Profile, pairs)
			return
		}
	}
	if exists && !generated(old) {
		if err := writeAtomic(s.cfg.Profile+".bak", old); err != nil {
			writeError(w, http.StatusInternalServerError, fmt.Errorf("keeping the hand-written profile: %w", err))
			return
		}
	}
	if err := writeAtomic(s.cfg.Profile, content); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	rl := s.reload(r.Context())
	what := "your profile"
	if req.Station != "" {
		what = "the " + req.Station + " part of your profile"
	}
	step := "Checked and saved " + what + " to " + tilde(s.cfg.Profile) + "."
	switch {
	case rl.OK:
		step += " serve reloaded it."
	case len(rl.Problems) > 0:
		step += " serve kept what it ran: " + strings.Join(rl.Problems, "; ")
	}
	if len(missing) > 0 {
		step += " Still to do: " + strings.Join(missing, ", ") + "."
	}
	s.say(chanSteps, step)
	writeJSON(w, http.StatusOK, struct {
		Hash    string       `json:"hash"`
		Reload  reloadResult `json:"reload"`
		Missing []string     `json:"missing"`
	}{hashOf(content, true), rl, missing})
}

// reload asks serve to reload the profile (D32).
func (s *Server) reload(ctx context.Context) reloadResult {
	if s.cfg.Ctl == "" {
		return reloadResult{Error: "no control socket to reach serve"}
	}
	ctx, cancel := context.WithTimeout(ctx, reloadTimeout)
	defer cancel()
	reply, err := ctl.Call(ctx, s.cfg.Ctl, ctl.Request{T: ctl.TypeReload})
	if err != nil {
		return reloadResult{Error: err.Error()}
	}
	return reloadResult{OK: reply.OK, Error: reply.Error, Problems: reply.Problems}
}

// hashOf is a profile's hash, the base a save names: its bytes' SHA-256,
// or "" for no file.
func hashOf(content []byte, exists bool) string {
	if !exists {
		return ""
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// generated reports whether content is a profile the page wrote.
func generated(content []byte) bool {
	first, _, _ := bytes.Cut(content, []byte("\n"))
	return bytes.HasPrefix(first, []byte("# ")) && bytes.HasSuffix(first, []byte(generatedMark))
}

// writeAtomic writes data to path with mode 0600 (R13.5): to a new file
// beside it, then renamed over it, so path is always whole. Its directory
// is made, mode 0700, if it's missing.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp) // no-op once renamed
	_, werr := f.Write(data)
	serr := f.Sync()
	cerr := f.Close()
	if err := errors.Join(werr, serr, cerr, os.Chmod(tmp, 0o600)); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
