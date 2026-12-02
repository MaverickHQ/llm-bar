package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/provision"
	"github.com/MaverickHQ/llm-bar/internal/surface"
)

// Pairing through the page, in two steps (D46): lane pair's (phase 3, design
// §Lanes; tasks 4.1 and 4.6), on phase 1's pairing (internal/link/provision).
// POST /api/pair is provision's Offer: it opens the bar's port and sends the
// offer, nothing secret, and answers both full fingerprints for the person to
// match with the bar's screen. POST /api/pair/confirm is its Set: it waits for
// the bar's BOOT hold, then sends the networks, and devices.toml gets the bar
// only on the bar's ok. Only the confirm's body ever holds a password, and it
// goes to the bar alone.

// A pairSlot holds a server's one pairing (R5.5): the page pairs one bar at
// a time. Server's fields are the foundation's (setup.go), so the lane keeps
// its state here, one slot a server.
type pairSlot struct {
	mu      sync.Mutex
	run     *pairRun    // the pairing open, or opening, or the join watch; nil for none
	paired  string      // the port of the bar this page paired last, for the join watch
	barEnd  *PairResult // how the bar ended the last pairing by itself, for a confirm that comes after
	stopped bool        // the page has stopped: its pairing ended, and no other opens
	usbFW   string      // the firmware's version the bar on USB said in its hello, at the last offer: the Flash station's (D39)
	join    *JoinAnswer // the last join watch's answer, for First board's cause (R9.2)
}

// joined keeps the join watch's answer, a.
func (sl *pairSlot) joined(a JoinAnswer) {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	sl.join = &a
}

// lastJoin is the last join watch's answer on this page; nil before one.
func (sl *pairSlot) lastJoin() *JoinAnswer {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	return sl.join
}

// A pairRun is one pairing, from POST /api/pair until its confirm, a cancel
// or the page's stop ends it; or one join watch.
type pairRun struct {
	port       string             // the bar's serial port
	join       bool               // a join watch, not a pairing
	cancel     context.CancelFunc // ends its wait for the bar's hello, or the join watch
	released   chan struct{}      // closed by finish: its handler has closed the port
	p          *provision.Pairing // once the offer is sent
	confirming bool               // a confirm waits on it
	ended      bool               // a cancel or the page's stop ended it
}

// pairSlots are each server's slot.
var pairSlots sync.Map // *Server → *pairSlot

// The slot's refusals.
var (
	errPairOpen    = errors.New("a pairing is open already: finish it, or cancel it, first")
	errPageStopped = errors.New("the page has stopped: run llm-bar setup again")
	errPairEnded   = errors.New("the pairing was cancelled on this Mac: no Wi-Fi password was sent")
	errPairSent    = fmt.Errorf("the Wi-Fi networks have gone to the bar already, so the pairing can't be cancelled: the bar answers within %d s", int(provision.ResultTimeout/time.Second))
)

// releaseWait bounds how long a cancel waits for a handler to close the
// bar's port.
const releaseWait = 5 * time.Second

// pairSlot is s's slot, made on its first use. When s stops serving, the
// slot's pairing ends, and with it the bar's port closes.
func (s *Server) pairSlot() *pairSlot {
	v, loaded := pairSlots.LoadOrStore(s, &pairSlot{})
	slot := v.(*pairSlot)
	if !loaded {
		context.AfterFunc(s.serving, slot.stop)
	}
	return slot
}

// begin opens a pairing, or with join a join watch, on port under ctx,
// unless one is open: its context ends with ctx, or when it's ended.
func (sl *pairSlot) begin(ctx context.Context, port string, join bool) (*pairRun, context.Context, error) {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	switch {
	case sl.stopped:
		return nil, nil, errPageStopped
	case sl.run != nil:
		return nil, nil, errPairOpen
	}
	ctx, cancel := context.WithCancel(ctx)
	sl.run = &pairRun{port: port, join: join, cancel: cancel, released: make(chan struct{})}
	return sl.run, ctx, nil
}

// pairedOn records port as the bar's this page paired last.
func (sl *pairSlot) pairedOn(port string) {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	sl.paired = port
}

// pairedPort is the port of the bar this page paired last; "" for none.
func (sl *pairSlot) pairedPort() string {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	return sl.paired
}

// offered gives run its pairing, once the offer is sent, and watches it: if
// the bar ends it by itself (PWR, its 30 s, an answer) while no confirm waits
// on it, the port closes and the slot is free (barEnded). If run was ended
// meanwhile, it closes p.
func (sl *pairSlot) offered(run *pairRun, p *provision.Pairing) error {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	if sl.run != run || run.ended {
		p.Close()
		return errPairEnded
	}
	run.p = p
	sl.barEnd = nil
	sl.usbFW = p.FW()
	go sl.barEnded(run)
	return nil
}

// offerOut reports whether a pairing has its offer out to the bar, so the
// bar shows its confirm screen: from POST /api/pair's answer until its
// confirm, a cancel, the bar or the page's stop ends it.
func (sl *pairSlot) offerOut() bool {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	return sl.run != nil && !sl.run.join && sl.run.p != nil && !sl.run.p.Sent()
}

// lastFW is the firmware's version the bar on USB said at the last offer,
// "" before one.
func (sl *pairSlot) lastFW() string {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	return sl.usbFW
}

// barEnded waits for run's pairing to be over, and if no confirm waits on it
// and it's still the slot's, closes it, frees the slot, and keeps how it
// ended for a confirm that comes after.
func (sl *pairSlot) barEnded(run *pairRun) {
	<-run.p.Over()
	sl.mu.Lock()
	free := sl.run == run && !run.confirming
	if free {
		sl.run = nil
		end := pairOutcome(run.p, run.p.Err())
		sl.barEnd = &end
	}
	sl.mu.Unlock()
	if free {
		run.p.Close()
		run.cancel()
	}
}

// confirm marks the offered pairing as confirming, and gives it; or nil,
// with how the bar ended the last pairing if it did, when none is offered,
// or a confirm waits on it already.
func (sl *pairSlot) confirm() (*pairRun, *PairResult) {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	run := sl.run
	if run == nil || run.p == nil || run.confirming {
		return nil, sl.barEnd
	}
	run.confirming = true
	return run, nil
}

// unconfirm lets run be confirmed again: its confirm sent nothing.
func (sl *pairSlot) unconfirm(run *pairRun) {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	run.confirming = false
}

// finish forgets run, once its handler has closed the bar's port, and
// reports whether a cancel or the page's stop ended it.
func (sl *pairSlot) finish(run *pairRun) (ended bool) {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	if sl.run == run {
		sl.run = nil
	}
	run.cancel()
	select {
	case <-run.released:
	default:
		close(run.released)
	}
	return run.ended
}

// end ends what's open, a pairing or a join watch, and returns once the
// bar's port is closed: a pairing's wait for the hello, or its pairing, or
// the watch. It gives what ended, nil for nothing. A pairing whose networks
// have gone to the bar isn't ended: it runs to the bar's answer, and end
// gives errPairSent, unless force (the page's stop, which can't wait).
func (sl *pairSlot) end(force bool) (*pairRun, error) {
	sl.mu.Lock()
	run := sl.run
	if run == nil {
		sl.mu.Unlock()
		return nil, nil
	}
	// "Not sent yet" and the end are one step, Withdraw's (phase 4's code
	// review, C17): asked apart, a BOOT hold between them sent the networks,
	// and the cancel said the bar kept nothing while it was paired.
	if run.p != nil && !run.p.Withdraw() {
		sl.mu.Unlock()
		if force {
			return run, nil // it closes itself once the bar answers
		}
		return nil, errPairSent
	}
	sl.run = nil
	run.ended = true
	sl.mu.Unlock()
	run.cancel()
	if run.p != nil {
		return run, nil // Withdraw closed the port
	}
	select { // its handler closes the port, then finishes
	case <-run.released:
	case <-time.After(releaseWait):
	}
	return run, nil
}

// stop ends the slot's pairing, and opens no other.
func (sl *pairSlot) stop() {
	sl.mu.Lock()
	sl.stopped = true
	sl.mu.Unlock()
	sl.end(true)
}

// isOpen reports whether a pairing is open, or opening.
func (sl *pairSlot) isOpen() bool {
	sl.mu.Lock()
	defer sl.mu.Unlock()
	return sl.run != nil
}

// barPorts is the pattern of the Mac's serial ports a bar can be on: its
// USB-Serial-JTAG shows as /dev/cu.usbmodem<n> (the mockup's
// /dev/cu.usbmodem1101). Tests fake it.
var barPorts = "/dev/cu.usbmodem*"

// ports answers GET /api/ports, as a PortsAnswer: the Mac's USB serial
// ports a bar can be on, in order, for POST /api/pair's port. Always a list.
func (s *Server) ports(w http.ResponseWriter, r *http.Request) {
	paths, err := filepath.Glob(barPorts)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	answer := PortsAnswer{Ports: []Port{}}
	for _, path := range paths {
		answer.Ports = append(answer.Ports, Port{Path: path})
	}
	writeJSON(w, http.StatusOK, answer)
}

// pair answers POST /api/pair, a PairRequest: it opens the bar's port, waits
// for its hello, sends the offer, and answers both full fingerprints, as a
// PairAnswer. The pairing stays open for the confirm.
func (s *Server) pair(w http.ResponseWriter, r *http.Request) {
	var req PairRequest
	if err := readPairBody(w, r, &req, `{"port", "name", "again"}`); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := checkBarPort(req.Port); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	slot := s.pairSlot()
	run, ctx, err := slot.begin(r.Context(), req.Port, false)
	if err != nil {
		writeError(w, http.StatusConflict, err)
		return
	}
	o, err := s.pairOptions(req)
	if err != nil {
		slot.finish(run)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	o.Log = func(line string) { s.say(chanBar, line) } // the live output's bar channel (D49)
	p, err := provision.Offer(ctx, o)
	if err != nil {
		if slot.finish(run) {
			writeError(w, http.StatusConflict, errPairEnded)
			return
		}
		status, err := offerError(err)
		writeError(w, status, err)
		return
	}
	if err := slot.offered(run, p); err != nil {
		slot.finish(run)
		writeError(w, http.StatusConflict, err)
		return
	}
	s.say(chanSteps, "Sent "+p.Name()+" an offer: this Mac's key and name, nothing secret. It shows both fingerprints, and waits for BOOT.")
	writeJSON(w, http.StatusOK, PairAnswer{
		Name:            p.Name(),
		HostName:        p.HostName(),
		HostFingerprint: ssh.FingerprintSHA256(p.HostKey()),
		BarFingerprint:  ssh.FingerprintSHA256(p.DeviceKey()),
	})
}

// pairOptions are provision's options for req, as `llm-bar provision` gives
// them: llm-bar's host key, made on first use, devices.toml, serve's port,
// the app's server.listen (C14), and the Mac's name (Config.LocalHostName,
// or the Mac's own). The page has no progress to print: it answers.
func (s *Server) pairOptions(req PairRequest) (provision.Options, error) {
	dir, err := pairConfigDir()
	if err != nil {
		return provision.Options{}, err
	}
	hostKey, err := surface.HostKey(dir)
	if err != nil {
		return provision.Options{}, err
	}
	a, _ := s.appNow()
	port, err := provision.ListenPort(a.Listen)
	if err != nil {
		return provision.Options{}, err
	}
	localHostName := s.cfg.LocalHostName
	if localHostName == nil {
		localHostName = provision.LocalHostName
	}
	return provision.Options{
		Port:          req.Port,
		Name:          req.Name,
		PairAgain:     req.Again,
		BridgePort:    port,
		HostKey:       hostKey.PublicKey(),
		Devices:       filepath.Join(dir, devices.File),
		LocalHostName: localHostName,
	}, nil
}

// pairConfigDir is llm-bar's config folder, ~/.config/llm-bar, where the
// host key and devices.toml are, as provision and serve find it.
func pairConfigDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "llm-bar"), nil
}

// checkBarPort refuses a port that isn't a device's path: the page opens
// only a serial port, never a file.
func checkBarPort(port string) error {
	if !strings.HasPrefix(port, "/dev/") || filepath.Clean(port) != port {
		return errors.New("port: give the bar's serial port, such as /dev/cu.usbmodem1101")
	}
	return nil
}

// offerError is Offer's err as the page answers it, with its status: the
// request's own fault, or the bar's. The two errors provision words for the
// terminal (its flags), the page words for itself.
func offerError(err error) (int, error) {
	var settings *provision.SettingsError
	var taken *provision.NameTakenError
	var noHello *provision.NoHelloError
	switch {
	case errors.As(err, &settings):
		return http.StatusBadRequest, err
	case errors.As(err, &taken):
		return http.StatusConflict, fmt.Errorf("a bar named %s is paired already, with another key (%s). Revoke it in Manage first, or give this one another name", taken.Name, taken.Fingerprint)
	case errors.As(err, &noHello) && noHello.PairAgain:
		return http.StatusBadGateway, errors.New("the bar didn't restart to pair: hold BOOT on it for 1 s while it shows PAIR AGAIN?, then pair again. Check the port and the cable too")
	case errors.As(err, &noHello):
		return http.StatusBadGateway, fmt.Errorf("the bar didn't say hello in %d s. If it shows PAIR VIA USB, check the port and the cable; if it's paired already, pair it again from Manage", int(provision.HelloTimeout/time.Second))
	}
	return http.StatusBadGateway, err
}

// pairConfirm answers POST /api/pair/confirm, a PairConfirmRequest: the
// person has matched the bar's fingerprint with its screen. It waits for the
// bar's BOOT hold, sends prov_set, and answers the bar's PairResult.
func (s *Server) pairConfirm(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		writeError(w, http.StatusBadRequest, errors.New("a password goes in the body only, never in the address: nothing was sent"))
		return
	}
	var req PairConfirmRequest
	if err := readPairBody(w, r, &req, `{"fingerprint", "wifi": [{"ssid", "password"}]}`); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(req.Wifi) < 1 || len(req.Wifi) > provision.MaxWiFi {
		writeError(w, http.StatusBadRequest, fmt.Errorf("the bar takes at most %d networks, and at least 1, highest priority first: nothing was sent", provision.MaxWiFi))
		return
	}
	slot := s.pairSlot()
	run, barEnd := slot.confirm()
	if run == nil {
		why := "start one with Pair"
		if barEnd != nil {
			why = barEnd.Detail
		}
		writeError(w, http.StatusConflict, errors.New("no pairing is waiting for its confirm: "+why))
		return
	}
	p := run.p
	if req.Fingerprint != ssh.FingerprintSHA256(p.DeviceKey()) {
		slot.unconfirm(run)
		writeError(w, http.StatusConflict, errors.New("that isn't the fingerprint of the bar being paired: nothing was sent"))
		return
	}
	nets := make([]provision.Network, len(req.Wifi))
	for i, n := range req.Wifi {
		nets[i] = provision.Network{SSID: n.SSID, Pass: n.Password}
	}
	s.holdPasswords(req.Wifi) // the live output's guard (D49)
	s.say(chanSteps, fmt.Sprintf("You confirmed the fingerprints. Waiting for BOOT on %s, then sending its %d Wi-Fi network(s), for up to 30 s.", p.Name(), len(nets)))
	err := p.Set(r.Context(), nets)
	var settings *provision.SettingsError
	if errors.As(err, &settings) {
		slot.unconfirm(run)
		writeError(w, http.StatusBadRequest, err) // nothing was sent: the pairing waits for others
		return
	}
	if slot.finish(run) && err != nil {
		writeJSON(w, http.StatusOK, pairEndedHere)
		return
	}
	if err == nil {
		slot.pairedOn(run.port)
	}
	out := pairOutcome(p, err)
	if out.Result == "ok" {
		s.say(chanSteps, p.Name()+" took its Wi-Fi networks, and restarts to join them. It's kept in devices.toml, with its full key.")
	} else {
		s.say(chanSteps, "The pairing ended: "+out.Result+". "+out.Detail)
	}
	writeJSON(w, http.StatusOK, out)
}

// pairEndedHere is the answer for a pairing a cancel or the page's stop
// ended, which closed the bar's port: devices.toml is as it was.
var pairEndedHere = PairResult{Result: "cancelled", Detail: "Pairing was ended on this Mac, and devices.toml is as it was."}

// pairOutcome is the page's answer for a pairing Set ended with err: ok, or
// how it ended, in the page's words. A pairing that ended before the bar's
// BOOT hold sent nothing secret.
func pairOutcome(p *provision.Pairing, err error) PairResult {
	if err == nil {
		return PairResult{Result: "ok"}
	}
	booted := false
	select {
	case <-p.PagerConfirmed():
		booted = true
	default:
	}
	answer := p.Answer()
	switch {
	case errors.Is(err, provision.ErrNoBoot):
		return PairResult{Result: "no_boot", Detail: "BOOT wasn't held on the bar for 1 s within 30 s, so no Wi-Fi password was sent. Pair again, and hold BOOT on the bar for 1 s once it shows both fingerprints."}
	case answer == nil && p.Sent():
		return PairResult{Result: "timeout", Detail: "The bar didn't answer its networks: " + err.Error()}
	case answer == nil:
		return PairResult{Result: "failed", Detail: err.Error()}
	case answer.OK: // the bar saved its settings; devices.toml couldn't take it
		return PairResult{Result: "failed", Detail: "The bar saved its settings, but this Mac couldn't add it: " + err.Error()}
	case answer.Err == "cancelled":
		return PairResult{Result: "cancelled", Detail: "Pairing was cancelled on the bar (PWR, or a BOOT press shorter than 1 s). Pair again when you're ready."}
	case answer.Err == "invalid" && !booted:
		return PairResult{Result: "invalid", Detail: "The bar refused the offer: its firmware is older than this llm-bar, which pairs in two steps. Flash it first, at the Flash station, then pair again."}
	case answer.Err == "busy":
		return PairResult{Result: "busy", Detail: "The bar is confirming another pairing: let it finish, or press PWR on it, then pair again."}
	}
	return PairResult{Result: answer.Err, Detail: err.Error()}
}

// pairCancel answers POST /api/pair/cancel: it ends what's open, a pairing
// or the join watch, and answers once the bar's port is closed. It takes no
// body. A pairing whose networks have gone to the bar runs to the bar's
// answer instead: 409.
func (s *Server) pairCancel(w http.ResponseWriter, r *http.Request) {
	run, err := s.pairSlot().end(false)
	switch {
	case err != nil:
		writeError(w, http.StatusConflict, err)
	case run == nil:
		writeJSON(w, http.StatusOK, PairResult{Result: "cancelled", Detail: "No pairing was open."})
	case run.join:
		s.say(chanSteps, "The join watch was cancelled on this Mac.")
		writeJSON(w, http.StatusOK, PairResult{Result: "cancelled", Detail: "The join watch was ended on this Mac."})
	default:
		s.say(chanSteps, "Pairing cancelled on this Mac. The bar kept nothing.")
		writeJSON(w, http.StatusOK, pairEndedHere)
	}
}

// readPairBody reads a pairing request's body into v: JSON only, one value,
// with no key v doesn't have. Its error names shape, what the route takes,
// and never quotes the body, which may hold a password.
func readPairBody(w http.ResponseWriter, r *http.Request, v any, shape string) error {
	refused := fmt.Errorf("the body must be JSON, %s", shape)
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		return refused
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil || dec.More() {
		return refused
	}
	return nil
}
