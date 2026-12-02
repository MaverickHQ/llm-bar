package ctl

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
)

// MaxLine is the longest request or reply line, newline included.
const MaxLine = 64 << 10

// readTimeout is how long a client has to send its request.
const readTimeout = 5 * time.Second

// Path is the control socket's path under the user's home:
// ~/.local/state/llm-bar/ctl.sock.
func Path() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", fmt.Errorf("ctl: %w", err)
	}
	return filepath.Join(home, ".local", "state", "llm-bar", "ctl.sock"), nil
}

// A Handler answers one request.
type Handler func(ctx context.Context, req Request) Reply

// A Server serves the control socket.
type Server struct {
	l        *net.UnixListener
	handlers map[string]Handler
}

// ErrRunning is Listen's error when another serve answers on the socket.
var ErrRunning = errors.New("llm-bar serve is already running")

// Listen listens on the control socket at path, answering each request type
// with its handler. path's directory is made if it's missing, and is mode
// 0700 either way, so only the owner can reach the socket (D12).
//
// A socket left by a serve that crashed is removed, but only once a dial to
// it is refused, so launchd's next start isn't refused in a loop (D3). If a
// serve answers on it, Listen's error is ErrRunning and the socket is left
// alone.
func Listen(path string, handlers map[string]Handler) (*Server, error) {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("ctl: %w", err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("ctl: %w", err)
	}
	addr := &net.UnixAddr{Name: path, Net: "unix"}
	l, err := net.ListenUnix("unix", addr)
	if errors.Is(err, syscall.EADDRINUSE) {
		c, derr := net.DialTimeout("unix", path, time.Second)
		switch {
		case derr == nil:
			c.Close()
			return nil, ErrRunning
		case errors.Is(derr, syscall.ECONNREFUSED):
			if rerr := os.Remove(path); rerr != nil {
				return nil, fmt.Errorf("ctl: a stale socket: %w", rerr)
			}
			l, err = net.ListenUnix("unix", addr)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("ctl: %w", err)
	}
	return &Server{l: l, handlers: handlers}, nil
}

// Serve answers requests until ctx is done, then closes and removes the
// socket.
func (s *Server) Serve(ctx context.Context) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	stop := context.AfterFunc(ctx, func() { s.l.Close() })
	defer stop()
	for {
		conn, err := s.l.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			s.l.Close()
			return fmt.Errorf("ctl: %w", err)
		}
		wg.Go(func() { s.answer(ctx, conn) })
	}
}

// answer reads one request from conn and writes its reply.
func (s *Server) answer(ctx context.Context, conn *net.UnixConn) {
	defer conn.Close()
	writeLine(conn, s.reply(ctx, conn))
}

// reply is the reply to conn's request: its handler's, or ok false with why
// there's none.
func (s *Server) reply(ctx context.Context, conn *net.UnixConn) Reply {
	conn.SetReadDeadline(time.Now().Add(readTimeout))
	line, err := readLine(bufio.NewReader(conn))
	if err != nil {
		return Reply{Error: fmt.Sprintf("reading the request: %v", err)}
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		return Reply{Error: fmt.Sprintf("the request isn't a JSON object: %v", err)}
	}
	h, ok := s.handlers[req.T]
	if !ok {
		return Reply{Error: fmt.Sprintf("unknown request %q", req.T)}
	}
	gone := make(chan struct{})
	go func() {
		// The client sends nothing after its line, so these reads end when
		// it hangs up, or when answer closes conn after the reply. A stray
		// byte isn't a hang-up: only an error (EOF, a reset, the close) is
		// (the phase 4 code review's C8).
		conn.SetReadDeadline(time.Time{})
		var b [64]byte
		for {
			if _, err := conn.Read(b[:]); err != nil {
				break
			}
		}
		close(gone)
	}()
	return h(context.WithValue(ctx, hungUpKey{}, (<-chan struct{})(gone)), req)
}

type hungUpKey struct{}

// HungUp is a channel that's closed when the client whose request a handler
// is answering hangs up without waiting for the reply: its deadline passed,
// or it was interrupted (Call closes the connection then). A handler whose
// work outlives its client, such as the demo's start (phase 3's R15), asks
// it. ctx's own end is serve's; for a ctx that isn't a handler's, HungUp is
// nil, which never is closed.
func HungUp(ctx context.Context) <-chan struct{} {
	c, _ := ctx.Value(hungUpKey{}).(<-chan struct{})
	return c
}

// readLine reads one line of at most MaxLine bytes, without its newline.
func readLine(r *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > MaxLine {
			return nil, errors.New("ctl: line too long")
		}
		switch {
		case err == nil:
			return line[:len(line)-1], nil
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		default:
			return nil, err
		}
	}
}

// writeLine writes v as one JSON line.
func writeLine(conn net.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	conn.SetWriteDeadline(time.Now().Add(readTimeout))
	_, err = conn.Write(append(b, '\n'))
	return err
}
