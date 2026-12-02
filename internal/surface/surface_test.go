package surface_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/link/sshserver"
	"github.com/MaverickHQ/llm-bar/internal/surface"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// The tests drive surface.Server through its own API, on a loopback SSH
// listener, with devsim as the device (seam S1-8). The expected lines are
// the hand-written protocol fixtures in testdata/protocol/.

// recvTimeout bounds each wait for a line from the server.
const recvTimeout = 5 * time.Second

// hostTime is the fake clock's time: the protocol fixtures' time.ndjson.
var hostTime = time.Unix(1793470310, 0)

// fixedClock is the fake clock: it always reads now, and never fires.
type fixedClock struct{ now time.Time }

func (c fixedClock) Now() time.Time                     { return c.now }
func (fixedClock) After(time.Duration) <-chan time.Time { return nil }

// movedClock is the fake clock that a test moves on: an After fires once
// Advance has moved the time to or past its deadline.
type movedClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []waiter
}

type waiter struct {
	at time.Time
	ch chan time.Time
}

func (c *movedClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *movedClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 {
		ch <- c.now
		return ch
	}
	c.waiters = append(c.waiters, waiter{c.now.Add(d), ch})
	return ch
}

// Advance moves the time on by d, and fires every After now due.
func (c *movedClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	kept := c.waiters[:0]
	for _, w := range c.waiters {
		if w.at.After(c.now) {
			kept = append(kept, w)
			continue
		}
		w.ch <- c.now
	}
	c.waiters = kept
}

func signer(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// fixture is one protocol fixture's line, without its newline.
func fixture(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "protocol", rel))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(b), "\n")
}

// decoded is a fixture's message.
func decoded(t *testing.T, rel string) protocol.Message {
	t.Helper()
	m, err := protocol.Decode([]byte(fixture(t, rel)))
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return m
}

// A rig is a running surface.Server and one device paired with it.
type rig struct {
	srv     *surface.Server
	addr    string
	host    ssh.Signer
	dev     ssh.Signer
	devices string      // devices.toml's path
	logs    *syncBuffer // the server's log
}

// start pairs a device named name in a devices.toml under a temporary HOME,
// and serves on 127.0.0.1:0 until the test ends.
func start(t *testing.T, name string) *rig {
	t.Helper()
	return startOn(t, name, fixedClock{hostTime})
}

// A testClock is a fake clock a rig's server runs on.
type testClock interface {
	Now() time.Time
	After(time.Duration) <-chan time.Time
}

// startOn is start, with the server on clk.
func startOn(t *testing.T, name string, clk testClock) *rig {
	t.Helper()
	return startIn(t, name, clk, nil)
}

// startIn is startOn, with the app's timezone loc (nil for none, so UTC).
func startIn(t *testing.T, name string, clk testClock, loc *time.Location) *rig {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	host, dev := signer(t), signer(t)
	path := filepath.Join(home, devices.File)
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(dev.PublicKey())))
	if err := devices.Add(path, devices.Device{Name: name, Key: key, PublicKey: dev.PublicKey(), Added: hostTime}); err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	log := slog.New(slog.NewTextHandler(logs, nil))
	srv := surface.New(surface.Config{
		HostKey: host,
		Devices: (&sshserver.DevicesFile{Path: path, Log: log}).Devices,
		Clock:   clk,
		Log:     log,
		Location: func() *time.Location {
			return loc
		},
	})
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ctx, l) }()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return &rig{srv: srv, addr: l.Addr().String(), host: host, dev: dev, devices: path, logs: logs}
}

// pair adds another device, named name, to the rig's devices.toml, and
// returns its key.
func (r *rig) pair(t *testing.T, name string) ssh.Signer {
	t.Helper()
	dev := signer(t)
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(dev.PublicKey())))
	if err := devices.Add(r.devices, devices.Device{Name: name, Key: key, PublicKey: dev.PublicKey(), Added: hostTime}); err != nil {
		t.Fatal(err)
	}
	return dev
}

// A syncBuffer is the server's log, written from its goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// dial connects the paired device.
func (r *rig) dial(t *testing.T) *devsim.Device {
	t.Helper()
	d, err := devsim.Dial(r.addr, r.dev, r.host.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// expect checks that the device's next line is want.
func expect(t *testing.T, d *devsim.Device, what, want string) {
	t.Helper()
	got, err := d.Recv(recvTimeout)
	if err != nil {
		t.Fatalf("waiting for %s: %v", what, err)
	}
	if got != want {
		t.Fatalf("got %s\nwant %s (%s)", got, want, what)
	}
}

// boardCard is to-device/valid/card-board.ndjson's card.
var boardCard = kit.Card{
	ID:      "arr:LTZ2137",
	Type:    kit.CardBoard,
	Class:   kit.Interrupt,
	Lines:   []string{"453 Marylebone  leave now  due 5"},
	Tone:    "interrupt",
	Expires: time.Unix(1793470370, 0),
	Actions: []kit.Action{{ID: "going", Verb: kit.VerbAct}},
}

// noticeCard is to-device/valid/card-notice-stale.ndjson's card.
var noticeCard = kit.Card{
	ID:      "dis:453:a1b2c3",
	Type:    kit.CardNotice,
	Class:   kit.Show,
	Lines:   []string{"453: diverted via Wigmore Street"},
	Stale:   true,
	Expires: time.Unix(1793471210, 0),
}

// TestHelloGetsSetupTimeCards is the tracer bullet (R9.1, R9.2): a paired
// device that says hello gets setup, then time, then the cards already given
// to Send, without their tones (task 15.13); a card sent while it's
// connected follows.
func TestHelloGetsSetupTimeCards(t *testing.T) {
	r := start(t, "bar-01")
	if err := r.srv.Setup(decoded(t, "to-device/valid/setup.ndjson").(protocol.Setup)); err != nil {
		t.Fatal(err)
	}
	if err := r.srv.Send(boardCard); err != nil {
		t.Fatal(err)
	}

	d := r.dial(t)
	if err := d.Send(fixture(t, "to-host/valid/hello.ndjson")); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "setup", fixture(t, "to-device/valid/setup.ndjson"))
	expect(t, d, "time", fixture(t, "to-device/valid/time.ndjson"))
	expect(t, d, "the card sent before hello", quietBoard)

	if err := r.srv.Send(noticeCard); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "the card sent while connected", fixture(t, "to-device/valid/card-notice-stale.ndjson"))
}

// offCard is to-device/valid/card-off-labelled.ndjson's card: phase 2's off
// card, whose four actions are labelled.
var offCard = kit.Card{
	ID:      "session:off",
	Type:    kit.CardNotice,
	Class:   kit.Show,
	Lines:   []string{"travel-bar is off"},
	Expires: time.Unix(1793473910, 0),
	Actions: []kit.Action{
		{ID: "start:30m", Verb: kit.VerbAct, Label: "30 min"},
		{ID: "start:1h", Verb: kit.VerbAct, Label: "1 h"},
		{ID: "start:90m", Verb: kit.VerbAct, Label: "90 min"},
		{ID: "start:2h", Verb: kit.VerbAct, Label: "2 h"},
	},
}

// TestLabelledActionsReachTheDevice checks that a card's labelled actions
// reach the device with their labels (phase 2's R2.1, S1-8): the off card
// arrives as its fixture, all four lengths, at a device with cells
// (hello-cells.ndjson). Phase 1's firmware takes two
// (TestPhase1FirmwareTakesTheFlatPath).
func TestLabelledActionsReachTheDevice(t *testing.T) {
	r := start(t, "bar-01")
	if err := r.srv.Setup(decoded(t, "to-device/valid/setup.ndjson").(protocol.Setup)); err != nil {
		t.Fatal(err)
	}
	d := r.dial(t)
	if err := d.Send(fixture(t, "to-host/valid/hello-cells.ndjson")); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "setup", fixture(t, "to-device/valid/setup.ndjson"))
	expect(t, d, "time", fixture(t, "to-device/valid/time.ndjson"))

	if err := r.srv.Send(offCard); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "the off card", fixture(t, "to-device/valid/card-off-labelled.ndjson"))
}

// boardCellsCard is to-device/valid/card-board-cells.ndjson's card: phase
// 2's board row, with a row of cells.
var boardCellsCard = kit.Card{
	ID:      "board:453",
	Type:    kit.CardBoard,
	Class:   kit.Show,
	Lines:   []string{"453 Marylebone 3 8 min"},
	Expires: time.Unix(1793470370, 0),
	Actions: []kit.Action{{ID: "going", Verb: kit.VerbAct, Label: "I'm going"}},
	Rows: []kit.Row{{Cells: []kit.Cell{
		{Style: "badge", Text: "453", Color: "#DC241F"},
		{Style: "text", Text: "Marylebone"},
		{Style: "icon", Text: "3", Icon: "walk", Tone: "hi"},
		{Style: "time", Text: "8 min", Tone: "live"},
	}}},
}

// leaveCard is to-device/valid/card-leave-cells.ndjson's card: phase 2's
// leave-now interrupt, with a track. Its rows are the fixture's, so this
// package names no domain (R10.1): one of its icons is the vehicle's.
func leaveCard(t *testing.T) kit.Card {
	t.Helper()
	return kit.Card{
		ID:      "board:453",
		Type:    kit.CardBoard,
		Class:   kit.Interrupt,
		Lines:   []string{"GO: 453 Marylebone, due 6 min"},
		Tone:    "leave",
		Expires: time.Unix(1793470370, 0),
		Actions: []kit.Action{
			{ID: "going", Verb: kit.VerbAct, Label: "I'm going"},
			{ID: "dismiss", Verb: kit.VerbAck, Label: "Dismiss"},
		},
		Note: "tone 1 of 4",
		Rows: decoded(t, "to-device/valid/card-leave-cells.ndjson").(protocol.CardMsg).Card.Rows,
	}
}

// The same two cards as a device without caps.cells gets them: each row
// flattened into a text line, and no rows or note. Written by hand from the
// fixtures (R8.4).
const (
	flatBoard = `{"t":"card","card":{"id":"board:453","type":"board","class":"show","lines":["453 Marylebone 3 8 min"],"tone":"","stale":false,"template":false,"expires":1793470370,"actions":[{"id":"going","verb":"act","label":"I'm going"}]}}`
	flatLeave = `{"t":"card","card":{"id":"board:453","type":"board","class":"interrupt","lines":["GO 453 Marylebone","walk 4 min stop rc due 6 min"],"tone":"leave","stale":false,"template":false,"expires":1793470370,"actions":[{"id":"going","verb":"act","label":"I'm going"},{"id":"dismiss","verb":"ack","label":"Dismiss"}]}}`
)

// TestRowsByDeviceCaps checks phase 2's R8.4 at the surface (S1-8): a
// device whose hello says caps.cells (hello-cells.ndjson) gets a card's rows
// of cells; one whose hello doesn't (hello.ndjson, phase 1's firmware) gets
// each row flattened into a text line instead. Both after its hello and as
// cards come.
func TestRowsByDeviceCaps(t *testing.T) {
	r := start(t, "bar-01")
	second := r.pair(t, "bar-02")
	if err := r.srv.Setup(decoded(t, "to-device/valid/setup.ndjson").(protocol.Setup)); err != nil {
		t.Fatal(err)
	}
	if err := r.srv.Send(boardCellsCard); err != nil {
		t.Fatal(err)
	}
	cells := r.dial(t)
	old, err := devsim.Dial(r.addr, second, r.host.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { old.Close() })
	for _, d := range []struct {
		dev   *devsim.Device
		hello string
	}{{cells, "to-host/valid/hello-cells.ndjson"}, {old, "to-host/valid/hello.ndjson"}} {
		if err := d.dev.Send(fixture(t, d.hello)); err != nil {
			t.Fatal(err)
		}
		expect(t, d.dev, "setup", fixture(t, "to-device/valid/setup.ndjson"))
		expect(t, d.dev, "time", fixture(t, "to-device/valid/time.ndjson"))
	}
	expect(t, cells, "the board row after its hello, with its rows", fixture(t, "to-device/valid/card-board-cells.ndjson"))
	expect(t, old, "the board row after its hello, flattened", flatBoard)

	if err := r.srv.Send(leaveCard(t)); err != nil {
		t.Fatal(err)
	}
	expect(t, cells, "leave now, with its rows and track", fixture(t, "to-device/valid/card-leave-cells.ndjson"))
	expect(t, old, "leave now, flattened", flatLeave)
}

// TestSendReachesEveryDeviceAfterItsHello checks Send with two paired
// devices (R9.2): a device connected but silent gets no card; its hello then
// brings setup, time and the current card once; and a card sent while both
// have said hello reaches both. Added in the lane's review; run it with
// -race, since the two sessions write the same encoded lines.
func TestSendReachesEveryDeviceAfterItsHello(t *testing.T) {
	r := start(t, "bar-01")
	second := r.pair(t, "bar-02")
	d1 := r.connect(t)
	d2, err := devsim.Dial(r.addr, second, r.host.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d2.Close() })

	if err := r.srv.Send(boardCard); err != nil {
		t.Fatal(err)
	}
	expect(t, d1, "the card, on the device that said hello", fixture(t, "to-device/valid/card-board.ndjson"))
	if got, err := d2.Recv(200 * time.Millisecond); err == nil {
		t.Fatalf("bar-02 got %s before its hello; want nothing", got)
	}

	if err := d2.Send(fixture(t, "to-host/valid/hello.ndjson")); err != nil {
		t.Fatal(err)
	}
	expect(t, d2, "setup after bar-02's hello", fixture(t, "to-device/valid/setup.ndjson"))
	expect(t, d2, "time after bar-02's hello", fixture(t, "to-device/valid/time.ndjson"))
	expect(t, d2, "the current card after bar-02's hello, without its tone", quietBoard)

	if err := r.srv.Send(noticeCard); err != nil {
		t.Fatal(err)
	}
	expect(t, d1, "the second card, on bar-01", fixture(t, "to-device/valid/card-notice-stale.ndjson"))
	expect(t, d2, "the second card, on bar-02, and the board card only once", fixture(t, "to-device/valid/card-notice-stale.ndjson"))
}

// boardAdvances are Montserrat 20's advances, 0x20 to 0x7E, as the board's
// hello gives them: lv_font_montserrat_20.c's adv_w in sixteenths of a
// pixel, rounded by hand as LVGL does ('W' 360 is 23, the space's 86 is 5).
var boardAdvances = []int{
	5, 5, 8, 14, 12, 17, 14, 4, 7, 7, 8, 12, 5, 8, 5, 7, 13, 7, 12, 11, 13, 12, 12, 12,
	13, 12, 5, 5, 12, 12, 12, 11, 21, 15, 15, 14, 17, 13, 13, 15, 16, 6, 10, 14, 12, 19, 16, 17,
	14, 17, 15, 12, 12, 16, 14, 23, 13, 13, 13, 7, 7, 7, 12, 10, 12, 12, 14, 11, 14, 12, 7, 14,
	14, 6, 6, 12, 6, 21, 14, 13, 14, 14, 8, 10, 8, 14, 11, 18, 11, 11, 10, 7, 6, 7, 12,
}

// TestCapsFromHello checks that a device's caps are what its hello said, by
// its name in devices.toml (R8.2, R9.1), and that a device that hasn't said
// hello has none.
func TestCapsFromHello(t *testing.T) {
	r := start(t, "bar-01")
	if err := r.srv.Setup(decoded(t, "to-device/valid/setup.ndjson").(protocol.Setup)); err != nil {
		t.Fatal(err)
	}
	if got, ok := r.srv.Caps("bar-01"); ok {
		t.Errorf("Caps(bar-01) before its hello = %+v, true; want none", got)
	}
	d := r.dial(t)
	if err := d.Send(fixture(t, "to-host/valid/hello.ndjson")); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "setup", fixture(t, "to-device/valid/setup.ndjson")) // so the hello has been read

	// hello.ndjson's caps: the board's, with each line's width and the font's
	// advances (ADR 0020), 23 px for W (0x57) and 5 for the space.
	want := protocol.Caps{Lines: 3, Chars: []int{26, 26, 26}, WidthPx: []int{616, 616, 616}, Advances: boardAdvances, Buttons: []string{"BOOT", "PWR"}, Audio: "tone", Mic: false}
	got, ok := r.srv.Caps("bar-01")
	if !ok || !reflect.DeepEqual(got, want) {
		t.Errorf("Caps(bar-01) = %+v, %v; want %+v, true", got, ok, want)
	}
	if got, ok := r.srv.Caps("bar-02"); ok {
		t.Errorf("Caps(bar-02), a device never seen = %+v, true; want none", got)
	}
}

// TestConnectedEndsWithSession (S1-8, design §Operations, task 18.1's
// review, K1): a device is connected from its hello until its session ends,
// for status. Its caps outlive the session, for the fit guard; being
// connected doesn't.
func TestConnectedEndsWithSession(t *testing.T) {
	r := start(t, "bar-01")
	if err := r.srv.Setup(decoded(t, "to-device/valid/setup.ndjson").(protocol.Setup)); err != nil {
		t.Fatal(err)
	}
	if r.srv.Connected("bar-01") {
		t.Errorf("bar-01 connected before it dialled")
	}
	d := r.dial(t)
	if err := d.Send(fixture(t, "to-host/valid/hello.ndjson")); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "setup", fixture(t, "to-device/valid/setup.ndjson")) // so the hello has been read
	if !r.srv.Connected("bar-01") {
		t.Errorf("bar-01 not connected after its hello")
	}
	d.Close()
	for deadline := time.Now().Add(2 * time.Second); r.srv.Connected("bar-01"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("bar-01 still connected 2 s after its session closed")
		}
	}
	if _, ok := r.srv.Caps("bar-01"); !ok {
		t.Errorf("bar-01's caps went with its session; want them kept for the fit guard")
	}
}

// TestPingGetsPong (R9.2, task 15.12): the device's link sends ping every
// 60 s and drops a link that's been silent for 150 s
// (device/main/net/ssh_link.c). A ping gets its pong, with its id, within 1 s,
// before the device's hello and after it, and the link stays up: the hello
// between them gets its setup and time.
func TestPingGetsPong(t *testing.T) {
	r := start(t, "bar-01")
	if err := r.srv.Setup(decoded(t, "to-device/valid/setup.ndjson").(protocol.Setup)); err != nil {
		t.Fatal(err)
	}
	d := r.dial(t)
	pong := func(what string) {
		t.Helper()
		if err := d.Send(fixture(t, "to-host/valid/ping.ndjson")); err != nil {
			t.Fatal(err)
		}
		got, err := d.Recv(time.Second)
		if err != nil {
			t.Fatalf("%s: no pong within 1 s: %v\nthe server's log:\n%s", what, err, r.logs)
		}
		if want := fixture(t, "to-device/valid/pong.ndjson"); got != want {
			t.Fatalf("%s: got %s\nwant %s", what, got, want)
		}
	}
	pong("a ping before hello")
	if err := d.Send(fixture(t, "to-host/valid/hello.ndjson")); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "setup", fixture(t, "to-device/valid/setup.ndjson"))
	expect(t, d, "time", fixture(t, "to-device/valid/time.ndjson"))
	pong("a ping after hello")
}

// TestTimeEveryTenMinutes (R9.2, task 15.12): while a device is connected,
// the server sends it the time every 10 min, as design §Protocol says ("on
// connect and every 10 min"), on the server's clock. Nothing comes at
// 9 min 59 s.
//
// Worked by hand from time.ndjson's 1793470310: 10 min later is 1793470910,
// and 20 min later 1793471510.
func TestTimeEveryTenMinutes(t *testing.T) {
	clk := &movedClock{now: hostTime}
	r := startOn(t, "bar-01", clk)
	d := r.connect(t)

	clk.Advance(10*time.Minute - time.Second)
	if got, err := d.Recv(200 * time.Millisecond); err == nil {
		t.Fatalf("at 9 min 59 s the device got %s; want nothing before 10 min", got)
	}
	clk.Advance(time.Second)
	expect(t, d, "the time at 10 min", `{"t":"time","unix":1793470910}`)
	clk.Advance(10 * time.Minute)
	expect(t, d, "the time at 20 min", `{"t":"time","unix":1793471510}`)
}

// quietBoard is to-device/valid/card-board.ndjson with its tone "", written
// by hand: the board card as the server sends it again after a hello.
const quietBoard = `{"t":"card","card":{"id":"arr:LTZ2137","type":"board","class":"interrupt","lines":["453 Marylebone  leave now  due 5"],"tone":"","stale":false,"template":false,"expires":1793470370,"actions":[{"id":"going","verb":"act"}]}}`

// TestResendCarriesNoTone (R4.3, R4.4, task 15.13, review F3): a card given to
// Send goes out with its tone, which the router chose as it sent it. The
// cards the server sends again after a hello carry no tone: they never pass
// the router again, so quiet hours and the tone cap couldn't hold for them.
// A card sent after that still has its tone.
func TestResendCarriesNoTone(t *testing.T) {
	r := start(t, "bar-01")
	d := r.connect(t)
	if err := r.srv.Send(boardCard); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "the card as it's sent", fixture(t, "to-device/valid/card-board.ndjson"))

	d.Close()
	d = r.dial(t)
	if err := d.Send(fixture(t, "to-host/valid/hello.ndjson")); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "setup", fixture(t, "to-device/valid/setup.ndjson"))
	expect(t, d, "time", fixture(t, "to-device/valid/time.ndjson"))
	expect(t, d, "the card sent again after the hello, without its tone", quietBoard)

	if err := r.srv.Send(boardCard); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "the card sent again by Send, with its tone", fixture(t, "to-device/valid/card-board.ndjson"))
}

// TestSurfaceClearRemovesCard (R4.6, R9.2, task 15.14, review F4): Clear(id)
// sends a connected device clear.ndjson's line, and the card is no longer
// current: the device's next hello gets setup and time, and no card.
func TestSurfaceClearRemovesCard(t *testing.T) {
	r := start(t, "bar-01")
	d := r.connect(t)
	if err := r.srv.Send(boardCard); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "the card", fixture(t, "to-device/valid/card-board.ndjson"))
	if err := r.srv.Clear(boardCard.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "the clear", fixture(t, "to-device/valid/clear.ndjson"))

	if err := d.Send(fixture(t, "to-host/valid/hello.ndjson")); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "setup", fixture(t, "to-device/valid/setup.ndjson"))
	expect(t, d, "time", fixture(t, "to-device/valid/time.ndjson"))
	if got, err := d.Recv(200 * time.Millisecond); err == nil {
		t.Fatalf("after the hello the device got %s; want nothing: the card was cleared", got)
	}
}

// TestSetupReachesLiveSessions (phase 2's R12.9, D32, ADR 0011, S1-8): a new
// setup, as a reload gives it, goes at once to a device that has said hello,
// followed by the time and the current cards without their tones, as
// hello's answer has them. The device draws cells (hello-cells.ndjson), so
// it gets the setup's tube screen too.
func TestSetupReachesLiveSessions(t *testing.T) {
	r := start(t, "bar-01")
	d := r.connectWith(t, "to-host/valid/hello-cells.ndjson")
	if err := r.srv.Send(boardCard); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "the card", fixture(t, "to-device/valid/card-board.ndjson"))
	if err := r.srv.Setup(decoded(t, "to-device/valid/setup-display.ndjson").(protocol.Setup)); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "the new setup", fixture(t, "to-device/valid/setup-display.ndjson"))
	expect(t, d, "time", fixture(t, "to-device/valid/time.ndjson"))
	expect(t, d, "the current card, without its tone", quietBoard)
}

// connect dials the paired device, says hello.ndjson, and reads the setup
// and time that answer it. The server's setup is setup.ndjson's.
func (r *rig) connect(t *testing.T) *devsim.Device {
	t.Helper()
	return r.connectWith(t, "to-host/valid/hello.ndjson")
}

// connectWith is connect, with the hello in the fixture hello.
func (r *rig) connectWith(t *testing.T, hello string) *devsim.Device {
	t.Helper()
	if err := r.srv.Setup(decoded(t, "to-device/valid/setup.ndjson").(protocol.Setup)); err != nil {
		t.Fatal(err)
	}
	d := r.dial(t)
	if err := d.Send(fixture(t, hello)); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "setup", fixture(t, "to-device/valid/setup.ndjson"))
	expect(t, d, "time", fixture(t, "to-device/valid/time.ndjson"))
	return d
}

// verb is the next verb out of the server, within recvTimeout.
func (r *rig) verb(t *testing.T, what string) kit.Verb {
	t.Helper()
	select {
	case v := <-r.srv.Verbs():
		return v
	case <-time.After(recvTimeout):
		t.Fatalf("waiting for %s: no verb in %s", what, recvTimeout)
	}
	return kit.Verb{}
}

// TestVerbsComeOut checks that each of the device's verbs comes out of
// Verbs, in order, and that an unknown verb is logged and dropped without
// ending the link (R9.4).
func TestVerbsComeOut(t *testing.T) {
	r := start(t, "bar-01")
	d := r.connect(t)
	for _, f := range []string{
		"to-host/valid/verb-act.ndjson",
		"to-host/valid/verb-ack.ndjson",
		"to-host/invalid/verb-unknown.ndjson", // "dismiss"
		"to-host/valid/verb-next.ndjson",
		"to-host/valid/verb-snooze.ndjson",
	} {
		if err := d.Send(fixture(t, f)); err != nil {
			t.Fatal(err)
		}
	}
	// The valid fixtures' verbs, in the order sent.
	for _, want := range []kit.Verb{
		{Verb: kit.VerbAct, Card: "arr:LTZ2137", Action: "going"},
		{Verb: kit.VerbAck, Card: "arr:LTZ2137"},
		{Verb: kit.VerbNext},
		{Verb: kit.VerbSnooze, Mins: 30},
	} {
		if got := r.verb(t, want.Verb); got != want {
			t.Errorf("verb %+v; want %+v", got, want)
		}
	}
	select {
	case v := <-r.srv.Verbs():
		t.Errorf("a fifth verb, %+v; want the unknown one dropped", v)
	case <-time.After(200 * time.Millisecond):
	}
	if logs := r.logs.String(); !strings.Contains(logs, "dismiss") {
		t.Errorf("the log doesn't name the unknown verb, dismiss:\n%s", logs)
	}
}

// TestOversizeLineDropsNotTheLink checks that a line over 4,096 bytes is
// dropped whole and the link stays up (R9.1). Two lines: the fixture's
// 4,097 bytes, and a line of 1 MiB, far longer than any buffer a reader
// keeps, padded so that only its length is wrong: a valid verb, which must
// not come out.
func TestOversizeLineDropsNotTheLink(t *testing.T) {
	r := start(t, "bar-01")
	d := r.connect(t)
	status := fixture(t, "to-host/invalid/status-4097-bytes.ndjson")
	if len(status) != 4097 {
		t.Fatalf("the fixture is %d bytes; want 4,097", len(status))
	}
	huge := `{"t":"verb","verb":"ack","card":"huge"` + strings.Repeat(" ", 1<<20) + `}`
	for _, line := range []string{status, huge, fixture(t, "to-host/valid/verb-act.ndjson")} {
		if err := d.Send(line); err != nil {
			t.Fatal(err)
		}
	}
	want := kit.Verb{Verb: kit.VerbAct, Card: "arr:LTZ2137", Action: "going"}
	if got := r.verb(t, "the act after the long lines"); got != want {
		t.Errorf("verb %+v; want %+v, the act after the long lines", got, want)
	}
	if err := r.srv.Send(boardCard); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "a card after the long lines", fixture(t, "to-device/valid/card-board.ndjson"))
	if n := strings.Count(r.logs.String(), "longer than 4096 bytes"); n != 2 {
		t.Errorf("the log has %d lines dropped for their length; want 2:\n%.2000s", n, r.logs.String())
	}
}

// TestMalformedLineIgnored checks that lines that aren't the protocol's are
// ignored and the link goes on (R9.1): the framing fixtures' malformed,
// trailing-data, not-an-object and no-type lines, an invalid hello, an
// empty line and bytes that aren't text.
func TestMalformedLineIgnored(t *testing.T) {
	r := start(t, "bar-01")
	d := r.connect(t)
	bad := []string{
		fixture(t, "to-device/invalid/malformed.ndjson"), // framing: the same rules both ways
		fixture(t, "to-device/invalid/trailing-data.ndjson"),
		fixture(t, "to-device/invalid/not-an-object.ndjson"),
		fixture(t, "to-host/invalid/no-type.ndjson"), // {"verb":"next"}
		fixture(t, "to-host/invalid/hello-chars-mismatch.ndjson"),
		"",
		"\x00\xff\xfe garbage",
	}
	for _, line := range append(bad, fixture(t, "to-host/valid/verb-next.ndjson")) {
		if err := d.Send(line); err != nil {
			t.Fatal(err)
		}
	}
	if got, want := r.verb(t, "the next after the bad lines"), (kit.Verb{Verb: kit.VerbNext}); got != want {
		t.Errorf("verb %+v; want %+v, the next after the bad lines", got, want)
	}
	if err := r.srv.Send(boardCard); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "a card after the bad lines", fixture(t, "to-device/valid/card-board.ndjson"))
	if got, ok := r.srv.Caps("bar-01"); !ok || !reflect.DeepEqual(got.Chars, []int{26, 26, 26}) {
		t.Errorf("Caps(bar-01) = %+v, %v after an invalid hello; want hello.ndjson's chars [26 26 26], kept", got, ok)
	}
}

// TestUnknownKeyRefused checks that a device whose key isn't in
// devices.toml is refused at authentication, and logged, while the paired
// device still connects (R9.7).
func TestUnknownKeyRefused(t *testing.T) {
	r := start(t, "bar-01")
	stranger := signer(t)
	d, err := devsim.Dial(r.addr, stranger, r.host.PublicKey())
	if err == nil {
		d.Close()
		t.Fatal("an unpaired key connected; want it refused")
	}
	if !strings.Contains(err.Error(), "unable to authenticate") {
		t.Errorf("Dial with an unpaired key: %v; want the server to refuse its authentication", err)
	}
	if logs := r.logs.String(); !strings.Contains(logs, "key refused") {
		t.Errorf("the log doesn't record the refused key:\n%s", logs)
	}
	r.connect(t) // the paired one still gets its setup and time
}

// TestDeviceRefusesWrongHostKey checks that a device pinned to the host's
// key won't talk to a server with any other key, even one of the same type
// (R9.7): the device sees HOST KEY CHANGED, and the server never sees its
// hello.
func TestDeviceRefusesWrongHostKey(t *testing.T) {
	r := start(t, "bar-01")
	other := signer(t) // ed25519, like the host's
	d, err := devsim.Dial(r.addr, r.dev, other.PublicKey())
	if err == nil {
		d.Close()
		t.Fatal("the device connected to a server whose key isn't the one it pinned")
	}
	if !errors.Is(err, devsim.ErrHostKeyChanged) {
		t.Errorf("Dial pinned to another key: %v; want %v", err, devsim.ErrHostKeyChanged)
	}
	if got, ok := r.srv.Caps("bar-01"); ok {
		t.Errorf("Caps(bar-01) = %+v; want none, since the device never got as far as hello", got)
	}
}
