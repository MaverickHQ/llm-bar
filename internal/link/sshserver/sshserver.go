// Package sshserver is the bridge's SSH server (parent 3, parent design
// §Bridge components, sshserver): full public keys from devices.toml only, no
// password or keyboard-interactive auth, at most 3 tries; 15 s from accept to
// a session; session channels with exec or shell only; global requests
// answered false; a second session for a key replaces the first, on a new
// connection or the same one.
package sshserver

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"slices"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/link/clock"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
)

// A Server accepts paired devices.
type Server struct {
	HostKey ssh.Signer
	// Devices returns the current devices.toml.
	Devices func() []devices.Device
	// Handle runs one session on its channel.
	Handle func(ctx context.Context, d devices.Device, ch io.ReadWriter)
	Clock  clock.Clock
	Log    *slog.Logger

	// MaxPreAuth and MaxPreAuthPerIP cap the connections that haven't yet
	// authenticated, in all and from one address; 0 is MaxPreAuthDefault and
	// MaxPreAuthPerIPDefault (F12, D4).
	MaxPreAuth, MaxPreAuthPerIP int
	// KeepAlive is how often an authenticated connection is asked whether
	// it's alive; 0 is KeepAliveDefault (F12, D4).
	KeepAlive time.Duration

	refusals    logLimit
	acceptFails logLimit // Accept's temporary errors, logged as refusals are

	mu   sync.Mutex
	live map[*ssh.ServerConn]devices.Device // each open connection's device
}

// CheckInterval is how often the server checks that each open connection's
// device is still paired, so `devices revoke` takes effect within 2 s
// (parent 12.2, phase 2 R5.6).
const CheckInterval = 500 * time.Millisecond

// HandshakeTimeout is how long a connection has, on the server's clock, from
// its accept to its session's exec (or shell) request; then it's closed
// (parent 3.9; the owner's decision, 2026-10-27, open-items O-47). A pager
// takes under 2 s, its own SSH timeout is 10 s, and a slow network's
// power-saving adds about 1 s a message.
const HandshakeTimeout = 15 * time.Second

// keyExt is the Permissions extension that carries the authenticated key.
const keyExt = "llm-bar-key"

// Serve accepts connections on l until ctx ends, then closes l and every
// connection, and returns once they have all ended.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	// Public keys only: no password or keyboard-interactive callback, so
	// neither method is offered.
	// The version line names no software or version (F12, D4).
	cfg := &ssh.ServerConfig{PublicKeyCallback: s.authorize, MaxAuthTries: 3, ServerVersion: "SSH-2.0-Server"}
	cfg.AddHostKey(s.HostKey)

	s.mu.Lock()
	s.live = map[*ssh.ServerConn]devices.Device{}
	s.mu.Unlock()

	var wg sync.WaitGroup
	defer wg.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() { <-ctx.Done(); l.Close() }()
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.checkDevices(ctx)
	}()
	pre := &preAuth{all: s.MaxPreAuth, perIP: s.MaxPreAuthPerIP}
	if pre.all <= 0 {
		pre.all = MaxPreAuthDefault
	}
	if pre.perIP <= 0 {
		pre.perIP = MaxPreAuthPerIPDefault
	}
	var backoff time.Duration
	for {
		nc, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if !temporary(err) {
				return err
			}
			// Out of file descriptors, say: wait, then accept again, so the
			// server outlives a flood (task 18.1, as herdr-pager's own fix).
			backoff = min(max(2*backoff, acceptBackoffMin), acceptBackoffMax)
			if _, ok := s.acceptFails.take(s.Clock.Now()); ok {
				s.Log.Warn("sshserver: accept failed; trying again", "err", err, "in", backoff)
			}
			select {
			case <-ctx.Done():
				return nil
			case <-s.Clock.After(backoff):
			}
			continue
		}
		backoff = 0
		release, ok := pre.take(nc.RemoteAddr(), nc)
		if !ok {
			nc.Close() // over a cap, with no slot to free: not a word, not a log line
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.serveConn(ctx, cfg, nc, release)
		}()
	}
}

// MaxPreAuthDefault and MaxPreAuthPerIPDefault are the caps on connections
// that haven't yet authenticated, in all and from one address (F12, D4). A
// pager makes one connection at a time. With every slot taken, a new
// connection may take the busiest address's oldest (preAuth.take).
const (
	MaxPreAuthDefault      = 16
	MaxPreAuthPerIPDefault = 4
)

// preAuth holds the connections still in their handshake, by address, each
// address's oldest first.
type preAuth struct {
	all, perIP int

	mu     sync.Mutex
	n      int
	byAddr map[string][]*preSlot
	next   uint64 // the next slot's number: older slots have lower ones
}

// A preSlot is one connection's place in its handshake.
type preSlot struct {
	ip   string
	conn io.Closer
	n    uint64
	gone bool // released, or evicted
}

// take counts conn, a new connection from addr, unless addr holds perIP
// already, or every slot is taken and none can be freed. When every slot is
// taken, the busiest address (of the busiest, the one whose oldest slot is
// oldest) loses its oldest connection, closed, if it holds more than one
// slot more than addr does. So a few addresses can't hold every slot and
// keep out a pager, which holds one, and that one is never the one closed.
// It's herdr-pager's handshakes.acquire, retyped (ADR 0021's decision 17,
// internal/link/ORIGIN.md). release uncounts conn, once.
func (p *preAuth) take(addr net.Addr, conn io.Closer) (release func(), ok bool) {
	ip := addr.String()
	if ta, isTCP := addr.(*net.TCPAddr); isTCP {
		ip = ta.IP.String()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	mine := len(p.byAddr[ip])
	if mine >= p.perIP {
		return nil, false
	}
	if p.n >= p.all {
		var busiest []*preSlot
		for _, ss := range p.byAddr {
			if len(ss) > len(busiest) || len(ss) == len(busiest) && ss[0].n < busiest[0].n {
				busiest = ss
			}
		}
		if len(busiest) <= mine+1 {
			return nil, false
		}
		old := busiest[0]
		p.drop(old)
		old.conn.Close() // its handshake fails, and its release does nothing
	}
	if p.byAddr == nil {
		p.byAddr = map[string][]*preSlot{}
	}
	s := &preSlot{ip: ip, conn: conn, n: p.next}
	p.next++
	p.byAddr[ip] = append(p.byAddr[ip], s)
	p.n++
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.drop(s)
	}, true
}

// drop frees s, once. p.mu is held.
func (p *preAuth) drop(s *preSlot) {
	if s.gone {
		return
	}
	s.gone = true
	p.n--
	ss := slices.DeleteFunc(p.byAddr[s.ip], func(o *preSlot) bool { return o == s })
	if len(ss) == 0 {
		delete(p.byAddr, s.ip)
	} else {
		p.byAddr[s.ip] = ss
	}
}

// authorize accepts an ed25519 key (design D4) that is byte for byte a
// paired device's (parent 3.2, 13.8). A refusal logs the key's full
// fingerprint and the source address, and nothing else the client sent
// (parent 3.7).
//
// At most refusedLogMax refusals are logged in each minute; the next line
// logged says how many weren't (F12, D4).
func (s *Server) authorize(meta ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
	if _, ok := devices.Match(s.Devices(), key); ok && key.Type() == ssh.KeyAlgoED25519 {
		return &ssh.Permissions{Extensions: map[string]string{keyExt: string(key.Marshal())}}, nil
	}
	if unlogged, ok := s.refusals.take(s.Clock.Now()); ok {
		s.Log.Warn("sshserver: key refused", "fingerprint", ssh.FingerprintSHA256(key), "addr", meta.RemoteAddr().String(), "unlogged_before", unlogged)
	}
	return nil, errors.New("sshserver: not a paired device's key")
}

// refusedLogMax is how many refused keys are logged in a minute.
const refusedLogMax = 5

// Accept's waits after a temporary error double from acceptBackoffMin up to
// acceptBackoffMax.
const (
	acceptBackoffMin = 5 * time.Millisecond
	acceptBackoffMax = time.Second
)

// temporary says whether Accept's err will pass: the process is out of file
// descriptors or memory, or the connection went before it was accepted.
func temporary(err error) bool {
	for _, e := range []syscall.Errno{syscall.EMFILE, syscall.ENFILE, syscall.ENOBUFS, syscall.ENOMEM,
		syscall.ECONNABORTED, syscall.ECONNRESET, syscall.EINTR, syscall.EAGAIN} {
		if errors.Is(err, e) {
			return true
		}
	}
	return false
}

// A logLimit lets refusedLogMax lines through in each minute, and counts the
// rest.
type logLimit struct {
	mu       sync.Mutex
	start    time.Time // the minute's start
	n        int       // logged since start
	unlogged int       // not logged since the last line
}

// take says whether to log a line at now, and how many lines weren't logged
// before it.
func (l *logLimit) take(now time.Time) (unlogged int, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.start) >= time.Minute || now.Before(l.start) {
		l.start, l.n = now, 0
	}
	if l.n >= refusedLogMax {
		l.unlogged++
		return 0, false
	}
	l.n++
	unlogged, l.unlogged = l.unlogged, 0
	return unlogged, true
}

// serveConn runs one connection. release ends its count as unauthenticated:
// once its handshake has ended, either way.
func (s *Server) serveConn(ctx context.Context, cfg *ssh.ServerConfig, nc net.Conn, release func()) {
	defer release()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	begun := make(chan struct{})
	go s.deadline(ctx, nc, begun)
	conn, chans, reqs, err := ssh.NewServerConn(nc, cfg)
	release()
	if err != nil {
		nc.Close()
		return
	}
	defer conn.Close()
	go func() { <-ctx.Done(); conn.Close() }()
	go ssh.DiscardRequests(reqs)
	go s.keepAlive(ctx, conn)

	key, err := ssh.ParsePublicKey([]byte(conn.Permissions.Extensions[keyExt]))
	if err != nil {
		return
	}
	d, ok := devices.Match(s.Devices(), key)
	if !ok {
		return
	}
	s.mu.Lock()
	for older, od := range s.live { // a device has one session: the newest (parent 3.6)
		if _, same := devices.Match([]devices.Device{od}, d.PublicKey); same {
			s.Log.Info("sshserver: the device connected again; its older session closed", "device", d.Name)
			older.Close()
		}
	}
	s.live[conn] = d
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.live, conn)
		s.mu.Unlock()
	}()
	var wg sync.WaitGroup
	ss := &sessions{end: cancel, begun: begun}
	for nch := range chans {
		if nch.ChannelType() != "session" { // no forwarding, no x11 (parent 3.8)
			nch.Reject(ssh.UnknownChannelType, "only session channels")
			continue
		}
		ch, creqs, err := nch.Accept()
		if err != nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.serveChannel(ctx, ss, d, ch, creqs)
		}()
	}
	cancel() // the connection is gone: its sessions end, and are waited for
	wg.Wait()
}

// sessions are one connection's: the newest runs, and starting another
// closes the one before it, as a device connecting again does (parent 3.6;
// the owner's decision, 2026-10-27, open-items O-34). The connection ends
// with its newest session.
type sessions struct {
	end   context.CancelFunc // ends the connection
	begun chan struct{}      // closed at the first exec: the connection's deadline is met
	once  sync.Once

	mu     sync.Mutex
	n      int                // sessions started on the connection
	cancel context.CancelFunc // the newest one's
}

// begin says a session's exec has come, before it's answered, so the
// connection's deadline is met however soon the client moves on.
func (ss *sessions) begin() { ss.once.Do(func() { close(ss.begun) }) }

// start begins a session under ctx, closing the newest before it (replaced
// says so). done ends the session, and the connection too if it's still the
// newest.
func (ss *sessions) start(ctx context.Context) (sctx context.Context, done func(), replaced bool) {
	sctx, cancel := context.WithCancel(ctx)
	ss.mu.Lock()
	defer ss.mu.Unlock()
	if ss.cancel != nil {
		ss.cancel()
		replaced = true
	}
	ss.n++
	mine := ss.n
	ss.cancel = cancel
	return sctx, func() {
		cancel()
		ss.mu.Lock()
		newest := ss.n == mine
		ss.mu.Unlock()
		if newest {
			ss.end()
		}
	}, replaced
}

// deadline closes nc unless its first session begins within HandshakeTimeout
// of its accept, on the server's clock (parent 3.9). It closes it too if ctx
// ends first, so a handshake that stalls can't keep Serve from returning.
func (s *Server) deadline(ctx context.Context, nc net.Conn, begun <-chan struct{}) {
	select {
	case <-begun:
	case <-ctx.Done():
		nc.Close()
	case <-s.Clock.After(HandshakeTimeout):
		s.Log.Info("sshserver: no session within 15 s; connection closed", "addr", nc.RemoteAddr().String())
		nc.Close()
	}
}

// KeepAliveDefault is how often an authenticated connection is asked whether
// it's alive, and keepAliveMisses how many asks in a row may go unanswered
// before it's closed (F12, D4): a pager that lost power is let go within
// about 2 min, before its own 150 s link timer would matter.
const (
	KeepAliveDefault = 30 * time.Second
	keepAliveMisses  = 3
)

// keepAlive asks conn keepalive@openssh.com every KeepAlive until ctx ends,
// and closes it when keepAliveMisses asks in a row go unanswered. Any reply,
// true or false, is an answer.
func (s *Server) keepAlive(ctx context.Context, conn ssh.Conn) {
	every := s.KeepAlive
	if every <= 0 {
		every = KeepAliveDefault
	}
	answered := make(chan struct{}, 1)
	answered <- struct{}{} // nothing outstanding yet
	missed := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.Clock.After(every):
		}
		select {
		case <-answered:
			missed = 0
			go func() {
				if _, _, err := conn.SendRequest("keepalive@openssh.com", true, nil); err == nil {
					answered <- struct{}{}
				}
			}()
		default:
			if missed++; missed >= keepAliveMisses {
				s.Log.Info("sshserver: no answer to 3 keepalives; connection closed", "addr", conn.RemoteAddr().String())
				conn.Close()
				return
			}
		}
	}
}

// checkDevices closes, every CheckInterval until ctx ends, each connection
// whose device's key is no longer paired.
func (s *Server) checkDevices(ctx context.Context) {
	next := s.Clock.Now()
	for {
		next = next.Add(CheckInterval)
		if now := s.Clock.Now(); next.Before(now) {
			next = now
		}
		select {
		case <-ctx.Done():
			return
		case <-s.Clock.After(next.Sub(s.Clock.Now())):
		}
		devs := s.Devices()
		s.mu.Lock()
		for conn, d := range s.live {
			if _, ok := devices.Match(devs, d.PublicKey); !ok {
				s.Log.Info("sshserver: device no longer paired; session closed", "device", d.Name)
				conn.Close()
			}
		}
		s.mu.Unlock()
	}
}

// serveChannel runs the session on the channel's exec or shell request, and
// returns when it ends; any request after that one is refused.
func (s *Server) serveChannel(ctx context.Context, ss *sessions, d devices.Device, ch ssh.Channel, reqs <-chan *ssh.Request) {
	defer ch.Close()
	for req := range reqs {
		ok := req.Type == "exec" || req.Type == "shell"
		if ok {
			ss.begin()
		}
		req.Reply(ok, nil)
		if !ok {
			continue
		}
		go ssh.DiscardRequests(reqs)
		sctx, done, replaced := ss.start(ctx)
		if replaced {
			s.Log.Info("sshserver: the device opened another session; its older session closed", "device", d.Name)
		}
		s.Handle(sctx, d, ch)
		done()
		return
	}
}
