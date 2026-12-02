package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/internal/secrets"
)

// Keys, written and never read back (D40): lane keys' (phase 3, design
// §Lanes; task 3.3). A key enters the page only in POST /api/keys/set's
// body, which is read once and dropped; it goes to the secrets file through
// internal/secrets, as `llm-bar key set` does, and no answer, error or log
// line holds it, or any part of it.

// TfLTestQuery is the stop search a TfL key's test makes (R6.4): the
// example stop's 5-digit code, which TfL answers with one stop.
const TfLTestQuery = "71995"

// maxKeyBody bounds a key route's body: a name and a key.
const maxKeyBody = 16 << 10

// keyTestTimeout bounds a key's test: the tfl pack's own client waits 4 s.
const keyTestTimeout = 10 * time.Second

// A keyMemo is what the page remembers of a key, for its life (R6.5): when
// it set it, and the key's last test, each with the key's mark then
// (secrets.Mark), so a key changed since, as from the terminal, has
// neither. It's in memory only: the page writes no file of its own
// (R12.2), and the secrets file holds only strings, which serve reads.
type keyMemo struct {
	setAt, testAt     time.Time
	setMark, testMark string
	result            string
}

// remember changes the key name's memo with change. The memos are the
// server's own (C11): they go with it.
func (s *Server) remember(name string, change func(*keyMemo)) {
	s.memoMu.Lock()
	defer s.memoMu.Unlock()
	if s.memos == nil {
		s.memos = map[string]keyMemo{}
	}
	m := s.memos[name]
	change(&m)
	s.memos[name] = m
}

// memo is the key name's memo.
func (s *Server) memo(name string) keyMemo {
	s.memoMu.Lock()
	defer s.memoMu.Unlock()
	return s.memos[name]
}

// appNow loads the app as the page has it, and gives the profile it used:
// the profile if it's there and loads, a newcomer having none yet; else
// none, so the app's own keys are still known (3.5's review). With the
// secrets file as it is now.
func (s *Server) appNow() (config.App, string) {
	profile := s.cfg.Profile
	if _, err := os.Stat(profile); err != nil {
		profile = ""
	}
	// Load gives the zero App, with no Providers, only when the app or the
	// profile isn't TOML; any App it makes has claude among its Providers.
	a, _ := config.Load(s.cfg.App, profile, s.cfg.Secrets, config.WithRegistry(s.cfg.Registry))
	if a.Providers == nil && profile != "" {
		profile = ""
		a, _ = config.Load(s.cfg.App, "", s.cfg.Secrets, config.WithRegistry(s.cfg.Registry))
	}
	return a, profile
}

// retool gives the packs' tools the app's sources again, with the secrets
// file as it is now (giveTools), and with appNow's profile, so the stop
// search and a key's test use a key just set, or none once it's removed,
// even while the profile doesn't load.
func (s *Server) retool() {
	cfg := s.cfg
	_, cfg.Profile = s.appNow()
	giveTools(cfg)
}

// statusOf is k's KeyStatus, with present the places in the secrets file
// that hold a key (secrets.Present). A key's set_at is when the page set
// it; or, for a key set elsewhere, when the secrets file was last written,
// which is then or after. Its last test is the page's, while the key is
// the one tested.
func (s *Server) statusOf(k secrets.Key, present map[secrets.Place]bool) KeyStatus {
	st := KeyStatus{Name: k.Name, For: k.For, State: "not_set", Where: k.Where(tilde(s.cfg.Secrets)), FromEnv: k.Env != ""}
	if !k.IsSet(present) {
		return st
	}
	st.State = "set"
	if st.FromEnv {
		return st
	}
	m, mark := s.memo(k.Name), secrets.Mark(s.cfg.Secrets, k.Place)
	if m.setMark != "" && m.setMark == mark {
		st.SetAt = &m.setAt
	} else if info, err := os.Stat(s.cfg.Secrets); err == nil {
		at := info.ModTime()
		st.SetAt = &at
	}
	if m.testMark != "" && m.testMark == mark {
		st.TestedAt, st.Result = &m.testAt, m.result
	}
	return st
}

// keysList answers GET /api/keys: each key the app uses, its state, and
// never its value (R6.5).
func (s *Server) keysList(w http.ResponseWriter, r *http.Request) {
	present, err := secrets.Present(s.cfg.Secrets)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ans := KeysAnswer{Keys: []KeyStatus{}}
	a, _ := s.appNow()
	for _, k := range secrets.Keys(a) {
		ans.Keys = append(ans.Keys, s.statusOf(k, present))
	}
	writeJSON(w, http.StatusOK, ans)
}

// readKeyBody reads a key route's body into v: JSON, at most maxKeyBody,
// with no field v hasn't. A key goes nowhere but the body (R12.4): a
// request with a query string, which a log or a browser's history could
// keep, is refused, and so is a body not sent as JSON, which a form on
// another site could send. Its errors are fixed: a JSON error can quote
// the body, which may hold a key.
func readKeyBody(w http.ResponseWriter, r *http.Request, v any) error {
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		return errors.New("a key route takes nothing in its address: send the key in the body, as JSON")
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return errors.New("a key route takes a JSON body, as application/json")
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxKeyBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.New("the body isn't the JSON this route takes")
	}
	return nil
}

// keyOf is the app's key named name, or an error answer.
func (s *Server) keyOf(w http.ResponseWriter, name string) (secrets.Key, bool) {
	a, _ := s.appNow()
	k, err := secrets.Find(a, name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return k, false
	}
	if s.cfg.Secrets == "" {
		writeError(w, http.StatusInternalServerError, errors.New("llm-bar has no secrets file here"))
		return k, false
	}
	return k, true
}

// keyAnswer answers k's state now.
func (s *Server) keyAnswer(w http.ResponseWriter, k secrets.Key) {
	present, err := secrets.Present(s.cfg.Secrets)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, s.statusOf(k, present))
}

// keySet answers POST /api/keys/set, a KeySetRequest, with the key's
// KeyStatus: never its value (D40, R6.2, R6.3). A key from the environment
// is refused, 409, saying so (R6.5).
func (s *Server) keySet(w http.ResponseWriter, r *http.Request) {
	var req KeySetRequest
	if err := readKeyBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	k, ok := s.keyOf(w, req.Name)
	if !ok {
		return
	}
	err := k.Set(s.cfg.Secrets, req.Value)
	req.Value = ""
	switch {
	case errors.Is(err, secrets.ErrFromEnv):
		writeError(w, http.StatusConflict, err)
		return
	case errors.Is(err, secrets.ErrBadKey):
		writeError(w, http.StatusBadRequest, err)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	mark := secrets.Mark(s.cfg.Secrets, k.Place)
	s.remember(k.Name, func(m *keyMemo) { *m = keyMemo{setAt: time.Now(), setMark: mark} })
	s.retool()
	s.say(chanSteps, "The "+keyLabel(k.Name)+" was saved.") // D40: never more
	s.keyAnswer(w, k)
}

// keyLabel is key name as the live output's steps name it: the TfL key, or
// a provider's.
func keyLabel(name string) string {
	if name == "tfl" {
		return "TfL key"
	}
	return name + " key"
}

// keyRemove answers POST /api/keys/remove, a KeyRequest, with the key's
// KeyStatus (R6.6). A key from the environment is refused, 409.
func (s *Server) keyRemove(w http.ResponseWriter, r *http.Request) {
	var req KeyRequest
	if err := readKeyBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	k, ok := s.keyOf(w, req.Name)
	if !ok {
		return
	}
	if _, err := k.Remove(s.cfg.Secrets); errors.Is(err, secrets.ErrFromEnv) {
		writeError(w, http.StatusConflict, err)
		return
	} else if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.remember(k.Name, func(m *keyMemo) { *m = keyMemo{} })
	s.retool()
	s.say(chanSteps, "The "+keyLabel(k.Name)+" was removed.")
	s.keyAnswer(w, k)
}

// keyTest answers POST /api/keys/test, a KeyRequest, with a KeyTestAnswer:
// for TfL's key, one stop search with it, through the tfl pack (R6.4). A
// 200 is works; TfL's 401 or 403 is refused, with the status; anything
// else is unreachable. A provider's key is tested with a model, by POST
// /api/models/test (R7.4; lane ai's).
func (s *Server) keyTest(w http.ResponseWriter, r *http.Request) {
	var req KeyRequest
	if err := readKeyBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	k, ok := s.keyOf(w, req.Name)
	if !ok {
		return
	}
	if k.Place != secrets.TfL {
		writeError(w, http.StatusBadRequest, errors.New("a provider's key is tested with one of its models: Test access, POST /api/models/test"))
		return
	}
	present, err := secrets.Present(s.cfg.Secrets)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !k.IsSet(present) {
		writeError(w, http.StatusBadRequest, errors.New("no TfL key is set to test"))
		return
	}
	if !s.searches.allow(time.Now()) {
		w.Header().Set("Retry-After", "1")
		writeError(w, http.StatusTooManyRequests, errors.New("at most 2 searches a second reach TfL: try again"))
		return
	}
	s.retool()
	mark := secrets.Mark(s.cfg.Secrets, k.Place) // the key the tools now hold
	ctx, cancel := context.WithTimeout(r.Context(), keyTestTimeout)
	defer cancel()
	var matches []stop
	ans := KeyTestAnswer{Result: "works"}
	if err := s.callTool(ctx, "tfl.stop_search", map[string]any{"query": TfLTestQuery}, &matches); err != nil {
		ans = tflVerdict(err)
	}
	s.remember(k.Name, func(m *keyMemo) { m.testAt, m.testMark, m.result = time.Now(), mark, ans.Result })
	s.say(chanSteps, "Tested the TfL key with one stop search: "+ans.Result+".")
	writeJSON(w, http.StatusOK, ans)
}

// tflStatus is the HTTP status that ends the tfl pack's error for an
// answer that wasn't 200: "tfl: GET <path>: 401 Unauthorized".
var tflStatus = regexp.MustCompile(`: ([1-5][0-9][0-9])(?: [^:]*)?$`)

// tflVerdict is the answer for a stop search that failed with err: refused
// for TfL's 401 or 403, with the status; else unreachable, with TfL's
// status if it answered. Its detail is fixed: the pack's error isn't
// passed on.
func tflVerdict(err error) KeyTestAnswer {
	m := tflStatus.FindStringSubmatch(err.Error())
	if m == nil {
		return KeyTestAnswer{Result: "unreachable", Detail: "TfL didn't answer"}
	}
	status, _ := strconv.Atoi(m[1])
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return KeyTestAnswer{Result: "refused", Status: status, Detail: "TfL refused the key"}
	}
	return KeyTestAnswer{Result: "unreachable", Status: status, Detail: fmt.Sprintf("TfL answered %d", status)}
}
