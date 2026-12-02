package measure

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// A Line is one line from the board, stamped on the Mac as it arrived.
type Line struct {
	At   time.Time
	Text string
}

// Serial is the board's port, open in raw mode. When the board restarts,
// its USB port goes away; Serial opens it again, for up to 30 s, and goes
// on. Every line is logged, stamped on the Mac, to OutDir/<name>.serial.log.
// (After herdr-pager's tools/measure/serial.go, read, not copied.)
type Serial struct {
	port  string
	lines chan Line
	t     testing.TB

	mu     sync.Mutex
	f      *os.File
	tee    *os.File // a pty's master (Proxy): the board's bytes are copied to it
	slave  *os.File // the pty's other end, held open while the program comes and goes
	log    *os.File
	secret []string // the Wi-Fi networks' names and passwords, masked in the log
	closed bool
	sent   []Sent // the program's lines to the board through Proxy's pty, by type
}

// A Sent is one line a program sent the board through Proxy's pty: its @P
// message's type, such as prov_offer or prov_set, never its text (a
// prov_set's holds the Wi-Fi passwords), and when its last byte went.
type Sent struct {
	At   time.Time
	Type string
}

// sentType finds an @P message's type in a line a program sent.
var sentType = regexp.MustCompile(`^@P \{"t":"([a-z_]+)"`)

// notP is a sent line's type when it isn't an @P message.
const notP = "(not an @P message)"

// sentLines takes each ended line from pending, a program's bytes to the
// board not yet split, and gives its @P type (notP if it has none), never
// its text, and the rest: a line not yet ended.
func sentLines(pending []byte) (types []string, rest []byte) {
	for i := bytes.IndexByte(pending, '\n'); i >= 0; i = bytes.IndexByte(pending, '\n') {
		typ := notP
		if m := sentType.FindSubmatch(pending[:i]); m != nil {
			typ = string(m[1])
		}
		types = append(types, typ)
		pending = pending[i+1:]
	}
	return types, pending
}

// Sent is the lines programs sent the board through Proxy's pty so far, in
// order.
func (s *Serial) Sent() []Sent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Sent(nil), s.sent...)
}

// Open opens port and closes it when t ends.
func Open(t testing.TB, port, name string) *Serial {
	t.Helper()
	f, err := openRaw(port)
	if err != nil {
		t.Fatal(err)
	}
	logf, err := os.Create(filepath.Join(OutDir(t), name+".serial.log"))
	if err != nil {
		t.Fatal(err)
	}
	s := &Serial{port: port, f: f, lines: make(chan Line, 1<<16), log: logf, t: t, secret: secrets(readWifiIfAny())}
	go s.read()
	t.Cleanup(s.Close)
	return s
}

// Close closes the port; the reader stops.
func (s *Serial) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	s.closed = true
	s.f.Close()
	s.log.Close()
}

// LogPath is the serial log's path.
func (s *Serial) LogPath() string { return s.log.Name() }

func (s *Serial) note(at time.Time, format string, a ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.closed {
		fmt.Fprintf(s.log, "%s %s\n", at.Format("15:04:05.000"), mask(fmt.Sprintf(format, a...), s.secret))
	}
}

// openRaw opens port in raw mode with DTR and RTS low: esptool's "run"
// state, as the kit's boardtest does.
func openRaw(port string) (*os.File, error) {
	fd, err := syscall.Open(port, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", port, err)
	}
	fail := func(what string, err error) (*os.File, error) {
		syscall.Close(fd)
		return nil, fmt.Errorf("%s on %s: %w", what, port, err)
	}
	if err := makeRaw(fd); err != nil {
		return fail("raw mode", err)
	}
	// The fd stays non-blocking, so os.NewFile hands it to Go's poller and
	// Close ends a pending Read. A blocking one's Close waited for that read,
	// which then took the board's next bytes from whoever opened the port
	// next (TestSerialCloseEndsItsRead).
	modem := int32(syscall.TIOCM_DTR | syscall.TIOCM_RTS)
	if err := ioctl(fd, syscall.TIOCMBIC, unsafe.Pointer(&modem)); err != nil && err != syscall.ENOTTY && err != syscall.EINVAL {
		return fail("lowering DTR and RTS", err)
	}
	return os.NewFile(uintptr(fd), port), nil
}

func makeRaw(fd int) error {
	var tio syscall.Termios
	if err := ioctl(fd, syscall.TIOCGETA, unsafe.Pointer(&tio)); err != nil {
		return err
	}
	tio.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	tio.Oflag &^= syscall.OPOST
	tio.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	tio.Cflag &^= syscall.CSIZE | syscall.PARENB
	tio.Cflag |= syscall.CS8 | syscall.CLOCAL | syscall.CREAD
	tio.Cc[syscall.VMIN] = 1
	tio.Cc[syscall.VTIME] = 0
	return ioctl(fd, syscall.TIOCSETA, unsafe.Pointer(&tio))
}

func ioctl(fd int, req uintptr, arg unsafe.Pointer) error {
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), req, uintptr(arg)); e != 0 {
		return e
	}
	return nil
}

func (s *Serial) read() {
	var pending []byte
	chunk := make([]byte, 4096)
	for {
		s.mu.Lock()
		f := s.f
		s.mu.Unlock()
		n, err := f.Read(chunk)
		if n > 0 {
			s.mu.Lock()
			tee := s.tee
			s.mu.Unlock()
			if tee != nil {
				tee.Write(chunk[:n]) // EndProxy's close ends a write the pty's full buffer blocks
			}
			pending = append(pending, chunk[:n]...)
			for i := bytes.IndexByte(pending, '\n'); i >= 0; i = bytes.IndexByte(pending, '\n') {
				s.line(string(pending[:i]))
				pending = pending[i+1:]
			}
		}
		if err != nil && !s.reopen() {
			close(s.lines)
			return
		}
	}
}

// ansi is a colour escape, which ESP_LOG puts around a line.
var ansi = regexp.MustCompile("\x1b\\[[0-9;]*m")

func (s *Serial) line(text string) {
	if text = strings.TrimRight(ansi.ReplaceAllString(text, ""), "\r"); text == "" {
		return
	}
	l := Line{At: time.Now(), Text: text}
	s.note(l.At, "%s", text)
	select {
	case s.lines <- l:
	default:
		s.note(l.At, "(a line dropped: nobody read the last %d)", cap(s.lines))
	}
}

// reopen waits up to 30 s for the port to come back after the board restarted.
func (s *Serial) reopen() bool {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	s.f.Close()
	s.mu.Unlock()
	s.note(time.Now(), "(the USB link dropped; reopening %s)", s.port)
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		f, err := openRaw(s.port)
		if err != nil {
			continue
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			f.Close()
			return false
		}
		s.f = f
		s.mu.Unlock()
		s.note(time.Now(), "(reopened %s)", s.port)
		return true
	}
	s.note(time.Now(), "(%s didn't come back within 30 s)", s.port)
	return false
}

func (s *Serial) write(p []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.f.Write(p)
	return err
}

// Send writes line and a newline to the board, logs it, and returns when it was written.
func (s *Serial) Send(line string) time.Time {
	s.t.Helper()
	if err := s.write([]byte(line + "\n")); err != nil {
		s.t.Fatalf("sending %q: %v", line, err)
	}
	at := time.Now()
	s.note(at, "> %s", line)
	return at
}

// Proxy lends the port to another program (llm-bar provision) through a
// pty, and returns the pty's name for it to open instead: the board's bytes
// go to the pty too, and the pty's to the board. Those are logged by size
// and by each line's @P type only (provision's carry the Wi-Fi passwords),
// and kept for Sent. Since the program never opens the real port, Send can
// still reach the board: the checks' BOOT hold goes in beside provision's
// lines.
func (s *Serial) Proxy() string {
	s.t.Helper()
	mfd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		s.t.Fatalf("a pty: %v", err)
	}
	if err := ioctl(mfd, syscall.TIOCPTYGRANT, nil); err != nil {
		s.t.Fatalf("grant pty: %v", err)
	}
	if err := ioctl(mfd, syscall.TIOCPTYUNLK, nil); err != nil {
		s.t.Fatalf("unlock pty: %v", err)
	}
	var buf [128]byte
	if err := ioctl(mfd, syscall.TIOCPTYGNAME, unsafe.Pointer(&buf[0])); err != nil {
		s.t.Fatalf("pty name: %v", err)
	}
	name := string(buf[:bytes.IndexByte(buf[:], 0)])
	// Held open, raw, so the pty survives the program closing it.
	sfd, err := syscall.Open(name, syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		s.t.Fatalf("open %s: %v", name, err)
	}
	if err := makeRaw(sfd); err != nil {
		s.t.Fatalf("%s: raw mode: %v", name, err)
	}
	master, slave := os.NewFile(uintptr(mfd), "/dev/ptmx"), os.NewFile(uintptr(sfd), name)
	s.mu.Lock()
	s.tee, s.slave = master, slave
	s.mu.Unlock()
	go func() {
		b := make([]byte, 4096)
		var pending []byte // a line not yet ended, for its type
		for {
			n, err := master.Read(b)
			if n > 0 {
				s.write(b[:n])
				at := time.Now()
				s.note(at, "(%d bytes from %s to the board)", n, name)
				var types []string
				types, pending = sentLines(append(pending, b[:n]...))
				for _, typ := range types {
					s.mu.Lock()
					s.sent = append(s.sent, Sent{At: at, Type: typ})
					s.mu.Unlock()
					s.note(at, "(that ended a line from %s: %s)", name, typ)
				}
			}
			if err != nil {
				return
			}
		}
	}()
	s.t.Cleanup(s.EndProxy)
	return name
}

// EndProxy closes the pty: call it once the program has finished with it,
// or the board's bytes fill the pty's buffer.
func (s *Serial) EndProxy() {
	s.mu.Lock()
	tee, slave := s.tee, s.slave
	s.tee, s.slave = nil, nil
	s.mu.Unlock()
	if tee != nil {
		slave.Close()
		tee.Close()
	}
}

// Reset resets the board as esptool's hard reset does (RTS high, so EN low,
// for 200 ms, with DTR low), and returns when it let go.
func (s *Serial) Reset() time.Time {
	s.t.Helper()
	s.mu.Lock()
	fd := int(s.f.Fd())
	s.mu.Unlock()
	rts := int32(syscall.TIOCM_RTS)
	if err := ioctl(fd, syscall.TIOCMBIS, unsafe.Pointer(&rts)); err != nil {
		s.t.Fatalf("raising RTS: %v", err)
	}
	time.Sleep(200 * time.Millisecond)
	if err := ioctl(fd, syscall.TIOCMBIC, unsafe.Pointer(&rts)); err != nil {
		s.t.Fatalf("lowering RTS: %v", err)
	}
	at := time.Now()
	s.note(at, "(reset)")
	return at
}

// Wait returns the first line matching re within timeout, failing t if none came.
func (s *Serial) Wait(re string, timeout time.Duration) Line {
	s.t.Helper()
	l, ok := s.WaitFor(re, timeout)
	if !ok {
		s.t.Fatalf("no line matching /%s/ within %v (the serial log is %s)", re, timeout, s.LogPath())
	}
	return l
}

// WaitFor is Wait without failing: ok is false if no line matched in time.
func (s *Serial) WaitFor(re string, timeout time.Duration) (Line, bool) {
	rx := regexp.MustCompile(re)
	deadline := time.After(timeout)
	for {
		select {
		case l, ok := <-s.lines:
			if !ok {
				return Line{}, false
			}
			if rx.MatchString(l.Text) {
				return l, true
			}
		case <-deadline:
			return Line{}, false
		}
	}
}

// TestSentLines needs no board: what provision sends through Proxy's pty,
// here pairing's own fixtures (a prov_offer, then a prov_set with a
// password) and a line that isn't an @P message, comes in chunks that cut
// lines anywhere. Each ended line gives its type alone, in order, and a
// line not yet ended waits for its end.
func TestSentLines(t *testing.T) {
	dir := filepath.Join(RepoDir(), "internal", "link", "testdata", "provisioning", "to-device", "valid")
	var stream []byte
	for _, name := range []string{"prov_offer.txt", "prov_set.txt"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		stream = append(stream, b...)
	}
	stream = append(stream, "\nnot a message\n@P {\"t\":\"prov_"...)
	want := []string{"prov_offer", "prov_set", notP, notP}
	for _, chunk := range []int{1, 7, 64, 4096} {
		var got []string
		var pending []byte
		for b := stream; len(b) > 0; b = b[min(chunk, len(b)):] {
			var types []string
			types, pending = sentLines(append(pending, b[:min(chunk, len(b))]...))
			got = append(got, types...)
		}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("in chunks of %d bytes: types %q; want %q", chunk, got, want)
		}
		if string(pending) != `@P {"t":"prov_` {
			t.Errorf("in chunks of %d bytes: left %q; want the line not yet ended", chunk, pending)
		}
	}
}
