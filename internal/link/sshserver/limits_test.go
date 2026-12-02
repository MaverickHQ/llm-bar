package sshserver

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/link/clock"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
)

// serveOn runs s on a loopback listener until the test ends, and gives its
// address.
func serveOn(t *testing.T, s *Server) string {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx, l) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-served:
		case <-time.After(5 * time.Second):
			t.Error("Serve didn't return within 5 s of ctx ending")
		}
	})
	return l.Addr().String()
}

// banner dials addr and reads the server's first line, its SSH version,
// leaving the connection in its handshake. A connection closed before the
// version gives "".
func banner(t *testing.T, addr string) (net.Conn, string) {
	t.Helper()
	nc, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { nc.Close() })
	nc.SetReadDeadline(time.Now().Add(2 * time.Second))
	line, _ := bufio.NewReader(nc).ReadString('\n')
	return nc, line
}

func quietServer(t *testing.T) *Server {
	return &Server{
		HostKey: signer(t),
		Devices: func() []devices.Device { return nil },
		Handle:  func(context.Context, devices.Device, io.ReadWriter) {},
		Clock:   clock.Real{},
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

// TestPreAuthLimits (S1-8, F12, D4): connections that haven't authenticated
// are capped at 4 from one address and 16 in all. Over a cap, a connection
// is closed before the server says a word; once one ends, there's room
// again.
func TestPreAuthLimits(t *testing.T) {
	t.Run("per address", func(t *testing.T) {
		addr := serveOn(t, quietServer(t))
		var held []net.Conn
		for i := range 4 {
			nc, v := banner(t, addr)
			if !strings.HasPrefix(v, "SSH-2.0-") {
				t.Fatalf("connection %d of 4 got %q; want the server's version", i+1, v)
			}
			held = append(held, nc)
		}
		if _, v := banner(t, addr); v != "" {
			t.Errorf("a 5th connection from 127.0.0.1 before any authenticated got %q; want it closed at once", v)
		}
		held[0].Close()
		time.Sleep(100 * time.Millisecond)
		if _, v := banner(t, addr); !strings.HasPrefix(v, "SSH-2.0-") {
			t.Errorf("once one of the 4 closed, a new connection got %q; want the server's version", v)
		}
	})
	t.Run("in all", func(t *testing.T) {
		s := quietServer(t)
		s.MaxPreAuthPerIP = 64 // so one address can reach the cap in all
		addr := serveOn(t, s)
		for i := range 16 {
			if _, v := banner(t, addr); !strings.HasPrefix(v, "SSH-2.0-") {
				t.Fatalf("connection %d of 16 got %q; want the server's version", i+1, v)
			}
		}
		if _, v := banner(t, addr); v != "" {
			t.Errorf("a 17th connection before any authenticated got %q; want it closed at once", v)
		}
	})
}

// fromAddrs is a listener whose connections come, in turn, from the
// addresses it holds, and then from where they are: as if from other hosts.
type fromAddrs struct {
	net.Listener
	mu    sync.Mutex
	addrs []net.Addr
}

func (l *fromAddrs) Accept() (net.Conn, error) {
	nc, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.addrs) == 0 {
		return nc, nil
	}
	a := l.addrs[0]
	l.addrs = l.addrs[1:]
	return fromConn{nc, a}, nil
}

// A fromConn is a connection from another address than its own.
type fromConn struct {
	net.Conn
	from net.Addr
}

func (c fromConn) RemoteAddr() net.Addr { return c.from }

// TestPreAuthEvictsTheBusiestAddress (S1-8, ADR 0021's decision 17, the
// security review's S2): 16 silent connections, 4 from each of 4 addresses,
// fill every pre-auth slot. The paired pager, dialling from a fifth, still
// connects: its connection takes the slot of the busiest address's oldest,
// which is closed, as herdr-pager's handshakes.acquire does.
func TestPreAuthEvictsTheBusiestAddress(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	host, dev := signer(t), signer(t)
	started := make(chan struct{}, 1)
	s := &Server{
		HostKey: host,
		Devices: func() []devices.Device { return []devices.Device{{Name: "pager-01", PublicKey: dev.PublicKey()}} },
		Handle: func(ctx context.Context, _ devices.Device, _ io.ReadWriter) {
			started <- struct{}{}
			<-ctx.Done()
		},
		Clock: clock.Real{},
		Log:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := &fromAddrs{Listener: inner}
	for i := range 16 {
		l.addrs = append(l.addrs, &net.TCPAddr{IP: net.IPv4(192, 0, 2, byte(1+i/4)), Port: 40000 + i})
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx, l) }()
	t.Cleanup(func() { cancel(); <-served })

	var silent []net.Conn
	for i := range 16 {
		nc, v := banner(t, inner.Addr().String())
		if !strings.HasPrefix(v, "SSH-2.0-") {
			t.Fatalf("silent connection %d of 16 got %q; want the server's version", i+1, v)
		}
		silent = append(silent, nc)
	}
	d, err := devsim.Dial(inner.Addr().String(), dev, host.PublicKey())
	if err != nil {
		t.Fatalf("with 16 silent connections from 4 addresses, the paired pager's dial from a fifth: %v; want it to connect", err)
	}
	t.Cleanup(func() { d.Close() })
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the paired pager's session never started")
	}
	silent[0].SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err = silent[0].Read(make([]byte, 64))
	if ne, ok := err.(net.Error); err == nil || ok && ne.Timeout() {
		t.Errorf("192.0.2.1's oldest connection is still open (%v); want it closed to make room", err)
	}
}

// emfile is a listener whose first fails Accepts fail as a process out of
// file descriptors does (EMFILE), then accept.
type emfile struct {
	net.Listener
	mu    sync.Mutex
	fails int
}

func (l *emfile) Accept() (net.Conn, error) {
	l.mu.Lock()
	fail := l.fails > 0
	l.fails--
	l.mu.Unlock()
	if fail {
		return nil, &net.OpError{Op: "accept", Net: "tcp", Err: os.NewSyscallError("accept", syscall.EMFILE)}
	}
	return l.Listener.Accept()
}

// TestServeOutlivesAcceptErrors (S1-8, task 18.1's review, C5): an Accept
// that fails for want of file descriptors, as a flood of connections can
// cause, is tried again after a short wait, so the server keeps serving. As
// herdr-pager's own fix, after this copy.
func TestServeOutlivesAcceptErrors(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- quietServer(t).Serve(ctx, &emfile{Listener: l, fails: 5}) }()
	if _, v := banner(t, l.Addr().String()); !strings.HasPrefix(v, "SSH-2.0-") {
		select {
		case err := <-served:
			t.Fatalf("Serve returned %v after an EMFILE; want it to keep serving", err)
		default:
		}
		t.Fatalf("after 5 EMFILEs, a connection got %q; want the server's version", v)
	}
	cancel()
	if err := <-served; err != nil {
		t.Errorf("Serve returned %v when ctx ended; want nil", err)
	}
}

// TestServerVersionIsNeutral (S1-8, F12, D4): the server's version line names
// no software and no version, so a scan of the LAN learns only that it's SSH.
func TestServerVersionIsNeutral(t *testing.T) {
	addr := serveOn(t, quietServer(t))
	if _, v := banner(t, addr); v != "SSH-2.0-Server\r\n" {
		t.Errorf("the server's version line is %q; want %q", v, "SSH-2.0-Server\r\n")
	}
}

// session connects to addr as dev, accepting only host, and starts a
// session; it gives the connection and its global requests.
func session(t *testing.T, addr string, dev, host ssh.Signer) (ssh.Conn, <-chan *ssh.Request) {
	t.Helper()
	nc, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	conn, chans, reqs, err := ssh.NewClientConn(nc, addr, &ssh.ClientConfig{
		User: "pager", Auth: []ssh.AuthMethod{ssh.PublicKeys(dev)},
		HostKeyCallback: ssh.FixedHostKey(host.PublicKey()), Timeout: 2 * time.Second,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		for nch := range chans {
			nch.Reject(ssh.Prohibited, "no")
		}
	}()
	ch, creqs, err := conn.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	go ssh.DiscardRequests(creqs)
	if ok, err := ch.SendRequest("exec", true, ssh.Marshal(struct{ Command string }{"pager"})); err != nil || !ok {
		t.Fatalf("exec: %v, %v", ok, err)
	}
	return conn, reqs
}

// closedWithin says whether conn ends within d.
func closedWithin(conn ssh.Conn, d time.Duration) bool {
	done := make(chan struct{})
	go func() { conn.Wait(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
}

// TestKeepAlive (S1-8, F12, D4): every KeepAlive, the server asks an
// authenticated connection keepalive@openssh.com, wanting a reply. A device
// that answers stays connected; one that doesn't answer three in a row (a
// pager that lost power, whose TCP connection never closed) is closed.
func TestKeepAlive(t *testing.T) {
	setup := func(t *testing.T) (string, ssh.Signer, ssh.Signer) {
		host, dev := signer(t), signer(t)
		s := quietServer(t)
		s.HostKey = host
		s.Devices = func() []devices.Device { return []devices.Device{{Name: "pager-01", PublicKey: dev.PublicKey()}} }
		s.Handle = func(ctx context.Context, _ devices.Device, _ io.ReadWriter) { <-ctx.Done() }
		s.KeepAlive = 50 * time.Millisecond
		return serveOn(t, s), host, dev
	}
	t.Run("answered", func(t *testing.T) {
		addr, host, dev := setup(t)
		conn, reqs := session(t, addr, dev, host)
		asked := 0
		deadline := time.After(time.Second)
		for asked < 5 {
			select {
			case req := <-reqs:
				if req.Type != "keepalive@openssh.com" || !req.WantReply {
					t.Fatalf("the server sent a global request %q (want reply %v); want keepalive@openssh.com wanting a reply", req.Type, req.WantReply)
				}
				req.Reply(false, nil) // as OpenSSH answers one
				asked++
			case <-deadline:
				t.Fatalf("the server asked %d keepalives in 1 s at a 50 ms interval; want 5 or more", asked)
			}
		}
		if closedWithin(conn, 0) {
			t.Error("a device that answered every keepalive was disconnected")
		}
	})
	t.Run("unanswered", func(t *testing.T) {
		addr, host, dev := setup(t)
		conn, _ := session(t, addr, dev, host) // never reads its global requests, so never answers
		if !closedWithin(conn, time.Second) {
			t.Error("a device that answered no keepalive at a 50 ms interval was still connected 1 s later")
		}
	})
}

// syncBuf is a log sink safe for the server's goroutines.
type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (w *syncBuf) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *syncBuf) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

// TestRefusedKeysLogBounded (S1-8, F12, D4): a key that isn't paired is
// refused and logged, but 20 refusals inside a minute log at most 5 lines,
// so a client trying keys can't flood serve.log.
func TestRefusedKeysLogBounded(t *testing.T) {
	host, stranger := signer(t), signer(t)
	logs := &syncBuf{}
	s := quietServer(t)
	s.HostKey = host
	s.Log = slog.New(slog.NewTextHandler(logs, nil))
	addr := serveOn(t, s)
	for range 20 {
		nc, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		_, _, _, err = ssh.NewClientConn(nc, addr, &ssh.ClientConfig{
			User: "pager", Auth: []ssh.AuthMethod{ssh.PublicKeys(stranger)},
			HostKeyCallback: ssh.FixedHostKey(host.PublicKey()), Timeout: 2 * time.Second,
		})
		nc.Close()
		if err == nil {
			t.Fatal("an unpaired key was accepted")
		}
	}
	got := strings.Count(logs.String(), "key refused")
	if got == 0 || got > 5 {
		t.Errorf("20 refusals in under a minute logged %d \"key refused\" lines; want 1 to 5:\n%s", got, logs.String())
	}
}
