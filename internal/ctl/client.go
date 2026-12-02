package ctl

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"syscall"
)

// ErrNotRunning is Call's error when nothing is listening on the socket.
var ErrNotRunning = errors.New("llm-bar serve isn't running")

// Call sends req to the serve listening on the control socket at path, and
// gives its reply. Its deadline is ctx's.
func Call(ctx context.Context, path string, req Request) (Reply, error) {
	var d net.Dialer
	c, err := d.DialContext(ctx, "unix", path)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
			return Reply{}, ErrNotRunning
		}
		return Reply{}, fmt.Errorf("ctl: %w", err)
	}
	conn := c.(*net.UnixConn)
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if err := writeLine(conn, req); err != nil {
		return Reply{}, fmt.Errorf("ctl: sending the request: %w", err)
	}
	line, err := readLine(bufio.NewReader(conn))
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return Reply{}, fmt.Errorf("ctl: reading the reply: %w", err)
	}
	var reply Reply
	if err := json.Unmarshal(line, &reply); err != nil {
		return Reply{}, fmt.Errorf("ctl: reading the reply: %w", err)
	}
	return reply, nil
}
