package setup

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/MaverickHQ/llm-bar/internal/secrets"
)

// The live output (D49, R11): lane page's (phase 3, design §Lanes; task
// 7.5). GET /api/streams is a server-sent event stream, as /api/events is,
// of StreamLines on three channels:
//   - steps: what the page does, in words, as each handler says it;
//   - serve: the lines appended to serve's log, which the launchd agent
//     writes (contrib/launchd);
//   - bar: the bar's USB log while the page holds its port, for pairing and
//     the join watch (provision's Options.Log, and the watch's own reads).
//
// Before a line goes out, the leak guard checks it against the keys and
// passwords the process holds: the secrets file's keys, a provider's key
// from the environment, and the Wi-Fi passwords a pairing on this page was
// given. A line holding one goes out as hiddenLine. It's a backstop: no
// handler says a secret, and provision hides a line holding a password it
// sent (S3-2, S3-3).

// The channels.
const (
	chanSteps = "steps"
	chanServe = "serve"
	chanBar   = "bar"
)

// hiddenLine stands in for a line that held a secret (D49).
const hiddenLine = "(a line held a secret and wasn't shown)"

// streamKeep is how many steps and bar lines a page keeps, for a stream
// that opens later, as a reloaded tab's.
const streamKeep = 200

// serveTail is how many of serve's log lines a stream starts with, as
// tail -n would; serveEvery is how often it looks for more.
const (
	serveTail  = 20
	serveEvery = 300 * time.Millisecond
)

// guardMin is the shortest secret the guard looks for: a WPA password is 8
// characters at least, and a key much longer, so a shorter value would
// hide lines for nothing.
const guardMin = 4

// A hub is one page's live output: its streams open, the lines kept, and
// the passwords it was given.
type hub struct {
	mu     sync.Mutex
	subs   map[chan StreamLine]struct{}
	kept   []StreamLine
	passes map[string]struct{}
	// keys are the keys the guard looks for, as read when the secrets
	// file was stamp (its size and time): read again only when it changes.
	keys  []string
	stamp string
	read  bool
}

// hubs are each server's hub.
var hubs sync.Map // *Server → *hub

func (s *Server) hub() *hub {
	v, _ := hubs.LoadOrStore(s, &hub{subs: map[chan StreamLine]struct{}{}, passes: map[string]struct{}{}})
	return v.(*hub)
}

// holdPasswords gives the guard the Wi-Fi passwords a pairing was given, for
// the page's life: they're in its memory anyway, and a line holding one
// never goes out.
func (s *Server) holdPasswords(nets []WifiNetwork) {
	h := s.hub()
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, n := range nets {
		if len(n.Password) < guardMin {
			continue
		}
		h.passes[n.Password] = struct{}{}
		// and as JSON writes it, as a console echoing the prov_set would
		// (provision's secretsOf, 7.8's review): as the prov_set writes it,
		// with < > & as they are, and as json.Marshal escapes them (11.1)
		for _, html := range []bool{false, true} {
			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(html)
			if enc.Encode(n.Password) != nil {
				continue
			}
			if q := strings.TrimSuffix(b.String(), "\n"); len(q) > 2 && q[1:len(q)-1] != n.Password {
				h.passes[q[1:len(q)-1]] = struct{}{}
			}
		}
	}
}

// say sends line on channel to every stream open, through the guard, and
// keeps a steps or bar line for a stream that opens later.
func (s *Server) say(channel, line string) {
	l := StreamLine{Channel: channel, Line: s.guard(line)}
	h := s.hub()
	h.mu.Lock()
	defer h.mu.Unlock()
	h.kept = append(h.kept, l)
	if len(h.kept) > streamKeep {
		h.kept = h.kept[len(h.kept)-streamKeep:]
	}
	for sub := range h.subs {
		select {
		case sub <- l:
		default: // a stream that can't keep up loses the line, never the page
		}
	}
}

// guard is line, or hiddenLine if it holds a key or a password the process
// holds.
func (s *Server) guard(line string) string {
	for _, secret := range s.heldSecrets() {
		if strings.Contains(line, secret) {
			return hiddenLine
		}
	}
	return line
}

// heldSecrets are the keys and passwords the guard looks for: every value of
// the secrets file, each key the app reads from the environment, and the
// passwords pairings on this page were given.
func (s *Server) heldSecrets() []string {
	h := s.hub()
	stamp := ""
	if info, err := os.Stat(s.cfg.Secrets); err == nil {
		stamp = info.ModTime().String() + " " + strconv.FormatInt(info.Size(), 10)
	}
	h.mu.Lock()
	keys, fresh := h.keys, h.read && h.stamp == stamp
	h.mu.Unlock()
	if !fresh {
		keys = s.readKeys()
		h.mu.Lock()
		h.keys, h.stamp, h.read = keys, stamp, true
		h.mu.Unlock()
	}
	out := append([]string(nil), keys...)
	h.mu.Lock()
	for p := range h.passes {
		out = append(out, p)
	}
	h.mu.Unlock()
	return out
}

// readKeys are every value of the secrets file, and each key the app reads
// from the environment.
func (s *Server) readKeys() []string {
	var out []string
	add := func(v string) {
		if len(v) >= guardMin {
			out = append(out, v)
		}
	}
	if b, err := os.ReadFile(s.cfg.Secrets); err == nil {
		var t map[string]map[string]any
		if toml.Unmarshal(b, &t) == nil {
			for _, table := range t {
				for _, v := range table {
					if str, ok := v.(string); ok {
						add(str)
					}
				}
			}
		}
	}
	if s.cfg.App != "" {
		a, _ := s.appNow()
		for _, k := range secrets.Keys(a) {
			if k.Env != "" {
				add(os.Getenv(k.Env))
			}
		}
	}
	return out
}

// serveLogFile is serve's log, which the launchd agent writes (D49,
// contrib/launchd): ~/.local/state/llm-bar/log/serve.log.
func serveLogFile() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".local", "state", "llm-bar", "log", "serve.log")
}

// liveOutput answers GET /api/streams: an event stream of StreamLines, as
// /api/events streams serve's status. It starts with the steps and bar
// lines the page has kept and the last of serve's log, then follows all
// three until the page goes. Its close counts towards the stop timer as
// /api/events' does (R12.1).
func (s *Server) liveOutput(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming here", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher.Flush() // the page knows it's open before the first line
	s.streamOpened()
	defer s.streamClosed()

	sub := make(chan StreamLine, 256)
	h := s.hub()
	h.mu.Lock()
	kept := append([]StreamLine(nil), h.kept...)
	h.subs[sub] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		delete(h.subs, sub)
		h.mu.Unlock()
	}()

	send := func(l StreamLine) bool {
		b, err := json.Marshal(l)
		if err != nil {
			return false
		}
		if _, err := w.Write(append(append([]byte("data: "), b...), '\n', '\n')); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	for _, l := range kept {
		if !send(l) {
			return
		}
	}
	tail := &logTail{path: serveLogFile()}
	for _, line := range tail.start(serveTail) {
		if !send(StreamLine{Channel: chanServe, Line: cutLine(s.guard(line))}) {
			return
		}
	}
	tick := time.NewTicker(serveEvery)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case l := <-sub:
			if !send(l) {
				return
			}
		case <-tick.C:
			for _, line := range tail.more() {
				if !send(StreamLine{Channel: chanServe, Line: cutLine(s.guard(line))}) {
					return
				}
			}
		}
	}
}

// A logTail follows a log file as tail -F does: its last lines, then each
// whole line appended, from the start again if the file is replaced or
// cut. A file that isn't there yet is followed once it is.
type logTail struct {
	path    string
	offset  int64
	partial []byte
}

// logLineMax bounds a line the tail reads whole; a longer one is cut.
const logLineMax = 4096

// start gives the file's last n lines, and follows it from its end.
func (t *logTail) start(n int) []string {
	f, err := os.Open(t.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	from := max(0, info.Size()-int64(n*logLineMax))
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(f, info.Size()-from))
	t.offset = from + int64(len(b))
	lines := splitLines(b)
	if from > 0 && len(lines) > 0 {
		lines = lines[1:] // the first is likely cut
	}
	if i := bytes.LastIndexByte(b, '\n'); i < len(b)-1 {
		t.partial = append([]byte(nil), b[i+1:]...)
		lines = lines[:max(0, len(lines)-1)]
	}
	return lines[max(0, len(lines)-n):]
}

// more gives the whole lines appended since the last call.
func (t *logTail) more() []string {
	f, err := os.Open(t.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil
	}
	if info.Size() < t.offset { // replaced or cut: from its start
		t.offset, t.partial = 0, nil
	}
	if info.Size() == t.offset {
		return nil
	}
	if _, err := f.Seek(t.offset, io.SeekStart); err != nil {
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(f, info.Size()-t.offset))
	t.offset += int64(len(b))
	b = append(t.partial, b...)
	i := bytes.LastIndexByte(b, '\n')
	if i < 0 {
		t.partial = b
		return nil
	}
	t.partial = append([]byte(nil), b[i+1:]...)
	return splitLines(b[:i+1])
}

// splitLines are b's lines, without their line endings, whole: the guard
// reads each whole, and cutLine cuts it after (11.1's review, finding 2).
func splitLines(b []byte) []string {
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, logLineMax), 1<<20)
	for sc.Scan() {
		out = append(out, strings.TrimRight(sc.Text(), "\r"))
	}
	return out
}

// cutLine is l cut to logLineMax, once the guard has read it whole.
func cutLine(l string) string {
	if len(l) > logLineMax {
		return l[:logLineMax]
	}
	return l
}
