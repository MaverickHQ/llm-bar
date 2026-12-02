// Package surface is the host's side of the device sessions, over the
// copied SSH link (design §Architecture, R9). A device says hello; the
// Server answers with the app's setup, the host's time and the current
// cards, then sends each card and clear as it comes.
package surface

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/link/clock"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/sshserver"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// Config is what a Server runs with.
type Config struct {
	HostKey ssh.Signer
	// Devices returns the paired devices, as sshserver.DevicesFile does.
	Devices func() []devices.Device
	Clock   clock.Clock
	Log     *slog.Logger
	// OnHello, if set, gets each device's caps as its hello brings them,
	// before the hello is answered, on the session's goroutine.
	OnHello func(device string, caps protocol.Caps)
	// Location, if set, is the app's timezone now (the profile's, which a
	// reload may change): each time line carries its offset from UTC, so
	// the bar's clocks read local time (the code review's C2). Unset, or
	// nil, is UTC.
	Location func() *time.Location
}

// A Server serves paired devices over SSH. Its methods are safe to call
// from any goroutine, before or during Serve.
type Server struct {
	cfg   Config
	verbs chan kit.Verb

	mu sync.Mutex
	// setup is the setup's line, nil until Setup, as a device that draws
	// cells gets it and as one that doesn't (phase 1's firmware: ADR 0021's
	// decision 11).
	setup struct{ cells, flat []byte }
	cards []card                   // the current cards, in the order first sent
	live  map[*session]bool        // the sessions that have said hello
	caps  map[string]protocol.Caps // by device name, from its latest hello
}

// A card is one current card: its id, its line, and its line without its
// tone, which a hello gets (task 15.13). Each comes twice: as a device that
// draws cells gets it, and flat, as one that doesn't (phase 2's R8.4).
type card struct {
	id          string
	board       bool // a board card, for a session's boardSent (phase 3's 1.6)
	line, quiet []byte
	flat        struct{ line, quiet []byte } // nil for a card on a screen a device without cells doesn't know
}

// send is the line a session gets as c comes, and hello the one it gets
// after its hello. Either is nil if the session gets no such card.
func (c card) send(cells bool) []byte {
	if cells {
		return c.line
	}
	return c.flat.line
}

func (c card) hello(cells bool) []byte {
	if cells {
		return c.quiet
	}
	return c.flat.quiet
}

// encode is m's line as it goes on the wire, '\n' included. Every session
// writes the same line, so it's a slice of its own that nothing changes.
func encode(m protocol.Message) ([]byte, error) {
	line, err := protocol.Encode(m)
	if err != nil {
		return nil, err
	}
	return append(slices.Clip(line), '\n'), nil
}

// VerbQueue is how many verbs wait in Verbs for a reader. A verb that finds
// it full is logged and dropped, so a slow reader never stalls a device's
// link.
const VerbQueue = 64

// New makes a Server.
func New(c Config) *Server {
	return &Server{
		cfg:   c,
		verbs: make(chan kit.Verb, VerbQueue),
		live:  map[*session]bool{},
		caps:  map[string]protocol.Caps{},
	}
}

// Serve accepts devices on l until ctx ends, then returns once every
// session has ended.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	ss := &sshserver.Server{
		HostKey: s.cfg.HostKey,
		Devices: s.cfg.Devices,
		Handle:  s.handle,
		Clock:   s.cfg.Clock,
		Log:     s.cfg.Log,
	}
	return ss.Serve(ctx, l)
}

// Setup sets what each device gets first after its hello: the app's
// screens, button map, offline fetch, credits and look (R9.2). A device
// that doesn't draw cells gets only the screens it knows
// (protocol.SetupForCaps).
//
// A device that has said hello already gets the new setup at once, then the
// time and the current cards, as hello's answer has them, so a reload
// reaches a connected bar (phase 2's R12.9, D32). The firmware takes a
// setup at any time.
func (s *Server) Setup(m protocol.Setup) error {
	line, err := encode(m)
	if err != nil {
		return err
	}
	flat, err := encode(protocol.SetupForCaps(m, protocol.Caps{}))
	if err != nil {
		return err
	}
	var t []byte
	s.mu.Lock()
	defer s.mu.Unlock()
	s.setup.cells, s.setup.flat = line, flat
	if len(s.live) == 0 {
		return nil
	}
	if t, err = s.timeLine(); err != nil {
		return err
	}
	for sess := range s.live {
		sess.push(s.answer(sess, t)...)
	}
	return nil
}

// answer is what a session gets after its hello, with t the time line: the
// setup, the time and the current cards without their tones. s.mu is held.
func (s *Server) answer(sess *session, t []byte) [][]byte {
	var out [][]byte
	switch {
	case s.setup.cells == nil: // no Setup yet: the time and the cards only
	case sess.cells:
		out = append(out, s.setup.cells)
	default:
		out = append(out, s.setup.flat)
	}
	out = append(out, t)
	for _, c := range s.cards {
		if line := c.hello(sess.cells); line != nil {
			out = append(out, line)
			s.sent(sess, c)
		}
	}
	return out
}

// sent notes that sess has been sent c: the first board card's time is its
// boardSent (phase 3's 1.6). s.mu is held.
func (s *Server) sent(sess *session, c card) {
	if c.board && sess.boardSent.IsZero() {
		sess.boardSent = s.cfg.Clock.Now()
	}
}

// Send makes c a current card, replacing any with its id, and sends it to
// every device that has said hello, with its tone. A card the protocol won't
// carry is refused.
//
// A device's later hello gets c again without its tone: the router chose
// the tone as it sent c, and what a hello gets never passes the router
// again, so quiet hours and the tone cap couldn't hold (R4.3, R4.4).
func (s *Server) Send(c kit.Card) error {
	k := card{id: c.ID, board: c.Type == kit.CardBoard}
	var err error
	w := c.Wire()
	if k.line, k.quiet, err = lines(w); err == nil {
		if protocol.TakesScreen(w.Screen, protocol.Caps{}) {
			k.flat.line, k.flat.quiet, err = lines(protocol.ForCaps(w, protocol.Caps{}))
		}
	}
	if err != nil {
		return fmt.Errorf("surface: card %q: %w", c.ID, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.cards, func(k card) bool { return k.id == c.ID }); i >= 0 {
		s.cards[i] = k
	} else {
		s.cards = append(s.cards, k)
	}
	for sess := range s.live {
		if line := k.send(sess.cells); line != nil {
			sess.push(line)
			s.sent(sess, k)
		}
	}
	return nil
}

// lines are c's line, and its line without its tone.
func lines(c protocol.Card) (line, quiet []byte, err error) {
	if line, err = encode(protocol.CardMsg{Card: c}); err != nil {
		return nil, nil, err
	}
	c.Tone = ""
	quiet, err = encode(protocol.CardMsg{Card: c})
	return line, quiet, err
}

// Clear removes the card with id for good (R4.6): it's no longer current,
// so no later hello gets it, and every device that has said hello gets a
// clear for it. An id the protocol won't carry is refused.
func (s *Server) Clear(id string) error {
	line, err := encode(protocol.Clear{ID: id})
	if err != nil {
		return fmt.Errorf("surface: clear %q: %w", id, err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cards = slices.DeleteFunc(s.cards, func(k card) bool { return k.id == id })
	for sess := range s.live {
		sess.push(line)
	}
	return nil
}

// Caps is what the named device, by its name in devices.toml, said it can do
// in its latest hello (R9.1), for the fit guard (R8.2). It's false until the
// device has said hello.
func (s *Server) Caps(device string) (protocol.Caps, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.caps[device]
	return c.Clone(), ok
}

// Connected is whether the named device has a session that has said hello,
// for status (design §Operations). Unlike its caps, it ends with the session.
func (s *Server) Connected(device string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for sess := range s.live {
		if sess.device == device {
			return true
		}
	}
	return false
}

// A Link is what status says of a connected device's session (phase 3's
// 1.6): its firmware's version, from its hello, and when it was first sent
// a board card, zero until then.
type Link struct {
	FW        string
	BoardSent time.Time
}

// Link is the named device's session, if one has said hello: its latest, if
// a reconnect has left two for a moment.
func (s *Server) Link(device string) (Link, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var latest *session
	for sess := range s.live {
		if sess.device == device && (latest == nil || sess.linked.After(latest.linked)) {
			latest = sess
		}
	}
	if latest == nil {
		return Link{}, false
	}
	return Link{FW: latest.fw, BoardSent: latest.boardSent}, true
}

// Verbs are the verbs the devices send, in the order each sent them
// (R9.4). A line that isn't a valid verb never comes out: it's logged and
// dropped.
func (s *Server) Verbs() <-chan kit.Verb { return s.verbs }

// A session is one device's connection. Lines to send wait in its queue
// until its handler writes them, in order.
type session struct {
	device string
	cells  bool // its hello said it draws cells; set, under the Server's mu, before it's live
	// fw and linked are its latest hello's firmware version and time, and
	// boardSent when it was first sent a board card, zero until then: each
	// set and read under the Server's mu (phase 3's 1.6).
	fw                string
	linked, boardSent time.Time

	mu    sync.Mutex
	queue [][]byte
	wake  chan struct{} // holds a token while the queue may be non-empty
}

func (ss *session) push(lines ...[]byte) {
	ss.mu.Lock()
	ss.queue = append(ss.queue, lines...)
	ss.mu.Unlock()
	select {
	case ss.wake <- struct{}{}:
	default:
	}
}

func (ss *session) take() [][]byte {
	ss.mu.Lock()
	defer ss.mu.Unlock()
	q := ss.queue
	ss.queue = nil
	return q
}

// TimeEvery is how often a device that has said hello gets the host's time
// again (design §Protocol: "on connect and every 10 min").
const TimeEvery = 10 * time.Minute

// handle runs one device's session until ctx ends or the device goes.
func (s *Server) handle(ctx context.Context, d devices.Device, ch io.ReadWriter) {
	sess := &session{device: d.Name, wake: make(chan struct{}, 1)}
	defer func() {
		s.mu.Lock()
		delete(s.live, sess)
		s.mu.Unlock()
	}()
	done := make(chan struct{})
	defer close(done)
	lines := make(chan []byte)
	go read(ch, lines, done)
	var nextTime <-chan time.Time // the next time line's, from the device's latest hello
	for {
		select {
		case <-ctx.Done():
			return
		case line, ok := <-lines:
			if !ok {
				return
			}
			if s.receive(sess, line) {
				nextTime = s.cfg.Clock.After(s.untilNextTime())
			}
		case <-nextTime:
			if t, err := s.timeLine(); err == nil {
				sess.push(t)
			}
			nextTime = s.cfg.Clock.After(s.untilNextTime())
		case <-sess.wake:
			for _, line := range sess.take() {
				if _, err := ch.Write(line); err != nil {
					return
				}
			}
		}
	}
}

// read sends each line from r to lines, without its '\n', until r ends or
// done closes, then closes lines. It keeps at most one buffer of a line,
// protocol.MaxLine+2 bytes: a line up to MaxLine+1 bytes comes whole, and a
// longer one is read to its end and sent as its first MaxLine+2 bytes.
// Either way a line over MaxLine is one the codec rejects for its length, so
// it's dropped whole and the link goes on (R9.1).
func read(r io.Reader, lines chan<- []byte, done <-chan struct{}) {
	defer close(lines)
	br := bufio.NewReaderSize(r, protocol.MaxLine+2) // a line one byte too long, and its '\n'
	for {
		line, err := br.ReadSlice('\n')
		long := errors.Is(err, bufio.ErrBufferFull)
		if err != nil && !long {
			return
		}
		line = slices.Clone(bytes.TrimSuffix(line, []byte("\n")))
		for long { // skip the rest of the line
			_, err = br.ReadSlice('\n')
			long = errors.Is(err, bufio.ErrBufferFull)
			if err != nil && !long {
				return
			}
		}
		select {
		case lines <- line:
		case <-done:
			return
		}
	}
}

// receive handles one line from the device. It's whether the line was a
// hello that was answered.
func (s *Server) receive(sess *session, line []byte) bool {
	m, err := protocol.Decode(line)
	if err != nil {
		s.cfg.Log.Warn("surface: line dropped", "device", sess.device, "err", err)
		return false
	}
	switch m := m.(type) {
	case protocol.Ping:
		// The device's link drops a session silent for 150 s: answer at
		// once, hello or not (task 15.12).
		pong, err := encode(protocol.Pong(m))
		if err != nil {
			s.cfg.Log.Error("surface: a pong won't encode", "err", err)
			return false
		}
		sess.push(pong)
	case protocol.Hello:
		return s.hello(sess, m)
	case protocol.Verb:
		v := kit.Verb{Verb: m.Verb, Card: m.Card, Action: m.Action, Mins: m.Mins}
		select {
		case s.verbs <- v:
		default:
			s.cfg.Log.Warn("surface: verb dropped: the queue is full", "device", sess.device, "verb", v.Verb)
		}
	}
	return false
}

// timeLine is the time line, the host's clock now, with the app's timezone's
// offset from UTC (the code review's C2).
func (s *Server) timeLine() ([]byte, error) {
	now := s.local(s.cfg.Clock.Now())
	_, off := now.Zone()
	off -= off % 60 // whole minutes, as the protocol has it: every zone's is today
	t, err := encode(protocol.Time{Unix: now.Unix(), UTCOffset: off})
	if err != nil {
		s.cfg.Log.Error("surface: the time won't encode", "err", err)
	}
	return t, err
}

// local is t in the app's timezone, or in UTC when there's none.
func (s *Server) local(t time.Time) time.Time {
	if s.cfg.Location != nil {
		if loc := s.cfg.Location(); loc != nil {
			return t.In(loc)
		}
	}
	return t.UTC()
}

// untilNextTime is how long until a session's next time line: TimeEvery,
// or less when the app's timezone changes its offset sooner, so the bar's
// clocks change with the Mac's (the code review's C2).
func (s *Server) untilNextTime() time.Duration {
	now := s.local(s.cfg.Clock.Now())
	if _, end := now.ZoneBounds(); !end.IsZero() {
		if d := end.Sub(now); d > 0 && d < TimeEvery {
			return d
		}
	}
	return TimeEvery
}

// hello keeps a device's caps and answers its hello with setup, the time
// and the current cards, then from then on sends it each card as it comes
// (R9.1, R9.2). It's whether it answered.
func (s *Server) hello(sess *session, h protocol.Hello) bool {
	t, err := s.timeLine()
	if err != nil {
		return false
	}
	if s.cfg.OnHello != nil {
		s.cfg.OnHello(sess.device, h.Caps)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.caps[sess.device] = h.Caps
	sess.cells = h.Caps.Cells
	sess.fw, sess.linked = h.FW, s.cfg.Clock.Now()
	sess.push(s.answer(sess, t)...)
	s.live[sess] = true
	return true
}
