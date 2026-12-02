package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sync"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// capsFile is where serve keeps each pager's caps from its last hello, in
// its state directory beside ctl.sock.
const capsFile = "caps.json"

// lastCaps are each pager's caps from its last hello: its characters a
// line, and its width and advances when it sent them (ADR 0020), kept
// across runs of serve, so an op that runs before a pager's first hello of
// a run still fits its lines to that pager (R8.2; lane goldens' note on
// 15.6). A pager that has never said hello has none, and nothing is fitted
// but the protocol's bytes. A file from before 17.4b, with characters
// only, won't read, and is none kept until the next hello.
type lastCaps struct {
	path string

	mu sync.Mutex
	m  map[string]protocol.Caps // by device
}

// loadCaps reads the caps kept at path; a missing or unreadable file is
// none kept.
func loadCaps(path string) *lastCaps {
	c := &lastCaps{path: path, m: map[string]protocol.Caps{}}
	if b, err := os.ReadFile(path); err == nil {
		if json.Unmarshal(b, &c.m) != nil {
			c.m = map[string]protocol.Caps{}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		c.m = map[string]protocol.Caps{}
	}
	return c
}

func (c *lastCaps) get(device string) protocol.Caps {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.m[device].Clone()
}

// set keeps caps as device's, writing the file (mode 0600, its directory
// 0700) only when they change.
func (c *lastCaps) set(device string, caps protocol.Caps) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if old, ok := c.m[device]; ok && reflect.DeepEqual(old, caps) {
		return nil
	}
	c.m[device] = caps.Clone()
	b, err := json.Marshal(c.m)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o700); err != nil {
		return err
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, c.path)
}
