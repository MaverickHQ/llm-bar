// Package devsim is a simulated pager for tests (seam S2-1): an SSH client
// with a device key, pinned to the bridge's host key, speaking the pager
// protocol one line at a time.
package devsim

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"time"

	"golang.org/x/crypto/ssh"
)

// A Device is one simulated pager's session.
type Device struct {
	client *ssh.Client
	stdin  io.WriteCloser
	lines  chan string
	err    error // why lines closed, once it has

	// Limits, if set, are the firmware's codec's, which Recv holds each
	// line to, as that firmware would.
	Limits *Limits
}

// Limits are what an older firmware's codec takes, past the protocol's own
// checks: a line over them, it refuses.
type Limits struct {
	// Actions is the most actions a card may have.
	Actions int
	// Screens are the screen names a setup may give.
	Screens []string
	// Depth is the deepest nesting of objects and arrays a line may have;
	// 0 means no limit.
	Depth int
	// Integers refuses a null anywhere and a number with a fraction or an
	// exponent, which the codec's raw check (raw_ok) refuses before it parses.
	Integers bool
}

// Phase1 are phase 1's firmware's limits (git show
// main:device/main/app/codec.c): a card has at most 2 actions (:111), a
// setup's screens are the four card types (:225), and raw_ok refuses nesting
// deeper than 4, a null, and a fraction or an exponent. ADR 0021's decision
// 11.
var Phase1 = Limits{
	Actions: 2, Screens: []string{"board", "brief", "notice", "answer"},
	Depth: 4, Integers: true,
}

// rawCheck is nil if line passes raw_ok's checks as l asks for them: it reads
// the line's bytes outside strings, as the codec does.
func (l *Limits) rawCheck(line string) error {
	inStr, depth := false, 0
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case inStr:
			if c == '\\' {
				i++ // the escaped byte
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
		case c == '{' || c == '[':
			if depth++; l.Depth > 0 && depth > l.Depth {
				return fmt.Errorf("%w: nesting deeper than %d", ErrRefused, l.Depth)
			}
		case c == '}' || c == ']':
			depth--
		case l.Integers && (c == 'n' || c == '.' || ((c == 'e' || c == 'E') && i > 0 && line[i-1] >= '0' && line[i-1] <= '9')):
			return fmt.Errorf("%w: a null, or a number with a fraction or an exponent, at byte %d", ErrRefused, i)
		}
	}
	return nil
}

// ErrRefused is a Recv of a line the device's Limits refuse.
var ErrRefused = errors.New("devsim: the firmware's codec refuses the line")

// check is nil if l take line, and otherwise says why not.
func (l *Limits) check(line string) error {
	if err := l.rawCheck(line); err != nil {
		return err
	}
	var m struct {
		T    string `json:"t"`
		Card struct {
			Actions []json.RawMessage `json:"actions"`
		} `json:"card"`
		Screens []string `json:"screens"`
	}
	if err := json.Unmarshal([]byte(line), &m); err != nil {
		return nil // the protocol's own checks are the test's
	}
	switch {
	case m.T == "card" && len(m.Card.Actions) > l.Actions:
		return fmt.Errorf("%w: a card with %d actions; it takes %d", ErrRefused, len(m.Card.Actions), l.Actions)
	case m.T == "setup":
		for _, s := range m.Screens {
			if !slices.Contains(l.Screens, s) {
				return fmt.Errorf("%w: a setup with screen %q; it knows %q", ErrRefused, s, l.Screens)
			}
		}
	}
	return nil
}

// ErrTimeout is a Recv that saw no line in time.
var ErrTimeout = errors.New("devsim: no line in time")

// ErrHostKeyChanged is a Dial to a bridge whose host key isn't the pinned one
// (parent 3.3): the pager shows HOST KEY CHANGED and never retries.
var ErrHostKeyChanged = errors.New("devsim: host key changed")

// DialTimeout bounds Dial: the connection, the handshake and opening the
// session channel.
const DialTimeout = 5 * time.Second

// Dial connects to the bridge at addr as key, accepting only hostKey, and
// opens the session channel as the pager does: one exec request, whose
// command the bridge ignores.
func Dial(addr string, key ssh.Signer, hostKey ssh.PublicKey) (*Device, error) {
	conn, err := net.DialTimeout("tcp", addr, DialTimeout)
	if err != nil {
		return nil, err
	}
	conn.SetDeadline(time.Now().Add(DialTimeout))
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User: "pager",
		Auth: []ssh.AuthMethod{ssh.PublicKeys(key)},
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if !bytes.Equal(key.Marshal(), hostKey.Marshal()) {
				return ErrHostKeyChanged
			}
			return nil
		},
	})
	if err != nil {
		conn.Close()
		return nil, err
	}
	client := ssh.NewClient(c, chans, reqs)
	d, err := open(client)
	if err != nil {
		client.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return d, nil
}

func open(client *ssh.Client) (*Device, error) {
	session, err := client.NewSession()
	if err != nil {
		return nil, err
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := session.Start("pager"); err != nil {
		return nil, err
	}
	d := &Device{client: client, stdin: stdin, lines: make(chan string, 64)}
	go d.read(stdout)
	return d, nil
}

func (d *Device) read(stdout io.Reader) {
	r := bufio.NewReaderSize(stdout, 16<<10)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			d.err = err
			close(d.lines)
			return
		}
		d.lines <- line[:len(line)-1]
	}
}

// Send writes one line; the '\n' is added.
func (d *Device) Send(line string) error {
	_, err := io.WriteString(d.stdin, line+"\n")
	return err
}

// Recv returns the next line from the bridge, without its '\n'. Once the
// bridge has closed the session it returns io.EOF, or the read's error. A
// line over the device's Limits comes with an ErrRefused.
func (d *Device) Recv(timeout time.Duration) (string, error) {
	select {
	case line, ok := <-d.lines:
		if !ok {
			return "", d.err
		}
		if d.Limits != nil {
			return line, d.Limits.check(line)
		}
		return line, nil
	case <-time.After(timeout):
		return "", ErrTimeout
	}
}

// Close ends the session.
func (d *Device) Close() error { return d.client.Close() }

// Another opens a second session channel on d's connection, as a pager never
// does: for tests of one session per key (parent 3.6). Closing either closes
// the connection.
func (d *Device) Another() (*Device, error) { return open(d.client) }
