package setup

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/internal/secrets"
)

// A keyState is one key of the secrets file: whether it's set, and where
// it belongs; never its value (R12.7, R13.3).
type keyState struct {
	Pack  string `json:"pack"`
	Key   string `json:"key"`
	Set   bool   `json:"set"`
	Where string `json:"where"`
}

// The choices the page offers (R12.5–R12.7).
type choices struct {
	// Themes are the firmware's (core/config's check knows the same three).
	Themes []string `json:"themes"`
	// Sessions are the app's session.choices, and SessionMax its
	// session.max, as the app writes them.
	Sessions   []string `json:"sessions"`
	SessionMax string   `json:"session_max"`
	// Providers are the app's LLM providers (ADR 0007).
	Providers []string `json:"providers"`
	// Device is the bar the app fits its lines to, its [surface] device,
	// which the Pair station offers as the bar's name (7.8's review).
	Device string `json:"device"`
}

// state answers GET /api/state: the profile's hash, which a save names as
// its base; the profile as the page edits it, a draft; the choices; the
// profile file's path and text, for the changes a save would make; and the
// keys' states.
func (s *Server) state(w http.ResponseWriter, r *http.Request) {
	content, err := os.ReadFile(s.cfg.Profile)
	exists := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	profile := s.cfg.Profile
	if !exists {
		profile = ""
	}
	a, _ := config.Load(s.cfg.App, profile, s.cfg.Secrets, config.WithRegistry(s.cfg.Registry))
	draft, ch, err := s.draftOf(a, profile)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Hash    string         `json:"hash"`
		Profile map[string]any `json:"profile"`
		Choices choices        `json:"choices"`
		Path    string         `json:"path"`
		File    string         `json:"file"`
		Keys    []keyState     `json:"keys"`
	}{hashOf(content, exists), draft, ch, tilde(s.cfg.Profile), string(content), s.keys()})
}

// draftOf is the profile as a draft: the app's [profile] with the profile
// file at profile ("" for none) laid over it, table by table, as config's
// loader does, and its places as a list in a's order; and the app's
// choices.
func (s *Server) draftOf(a config.App, profile string) (map[string]any, choices, error) {
	ch := choices{Themes: []string{"platform", "tracker", "map"}, Sessions: []string{"30m", "1h", "90m", "2h"}, Providers: []string{"claude"}}
	app, err := readTOML(s.cfg.App)
	if err != nil {
		return nil, ch, err
	}
	draft, _ := app["profile"].(map[string]any)
	if draft == nil {
		draft = map[string]any{}
	}
	ownPlaces := false
	over := map[string]any{}
	if profile != "" {
		var err error
		if over, err = readTOML(profile); err != nil {
			return nil, ch, err
		}
		_, ownPlaces = over["places"]
		config.PhaseOneRoutes(over)
		overlay(draft, over)
	}
	// The app's example tube lines and station aren't the owner's (O-33): the
	// draft holds them only as the profile file sets them, so no save writes
	// the example's as the owner's.
	for _, k := range []string{"tube_lines", "tube_station"} {
		if _, own := over[k]; !own {
			delete(draft, k)
		}
	}
	raw, _ := draft["places"].(map[string]any)
	places := []any{}
	for _, pl := range a.Profile.Places {
		if !ownPlaces { // the app's example place isn't the owner's (O-33; the pre-board review's W3)
			break
		}
		p := map[string]any{}
		if m, ok := raw[pl.Name].(map[string]any); ok {
			maps.Copy(p, m)
		}
		p["name"] = pl.Name
		places = append(places, p)
	}
	draft["places"] = places
	// The page's file has no lines (design §The profile, after the page): it
	// defaults to every place's routes (R10.4), so a stop the page adds
	// brings its routes.
	delete(draft, "lines")
	sess, _ := app["session"].(map[string]any)
	if cs, ok := sess["choices"].([]any); ok {
		ch.Sessions = ch.Sessions[:0]
		for _, c := range cs {
			if str, ok := c.(string); ok {
				ch.Sessions = append(ch.Sessions, str)
			}
		}
	}
	ch.SessionMax, _ = sess["max"].(string)
	surface, _ := app["surface"].(map[string]any)
	ch.Device, _ = surface["device"].(string)
	llm, _ := app["llm"].(map[string]any)
	if ps, ok := llm["providers"].(map[string]any); ok && len(ps) > 0 {
		ch.Providers = slices.Sorted(maps.Keys(ps))
	}
	return draft, ch, nil
}

// readTOML is the TOML file at path, as a table.
func readTOML(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := toml.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

// overlay sets over's values in base, merging tables key by key (D9).
func overlay(base, over map[string]any) {
	for k, v := range over {
		bt, bok := base[k].(map[string]any)
		ot, ook := v.(map[string]any)
		if bok && ook {
			overlay(bt, ot)
			continue
		}
		base[k] = v
	}
}

// keys are the states of TfL's key, which is always listed, and of every
// other key the secrets file holds, by pack then key, from internal/secrets,
// which gives where a key is and never what (D40). A file the config's
// loader refuses holds none.
func (s *Server) keys() []keyState {
	file := tilde(s.cfg.Secrets)
	present, _ := secrets.Present(s.cfg.Secrets)
	state := func(p secrets.Place) keyState {
		return keyState{Pack: p.Table, Key: p.Name, Set: present[p], Where: p.String() + " in " + file}
	}
	out := []keyState{state(secrets.TfL)}
	byPlace := func(a, b secrets.Place) int {
		return cmp.Or(cmp.Compare(a.Table, b.Table), cmp.Compare(a.Name, b.Name))
	}
	for _, p := range slices.SortedFunc(maps.Keys(present), byPlace) {
		if p != secrets.TfL {
			out = append(out, state(p))
		}
	}
	return out
}

// tilde is path with the home directory written as ~.
func tilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.Join("~", rel)
	}
	return path
}
