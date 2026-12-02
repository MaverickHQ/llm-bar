package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// saved is session.json: the last session's start, end and mute, and when
// they were saved, so a restart of serve keeps a running session (design
// §Architecture, §Risks).
type saved struct {
	Started time.Time `json:"started"`
	Ends    time.Time `json:"ends"`
	Muted   bool      `json:"muted"`
	Saved   time.Time `json:"saved"`
}

// Keep keeps the session in the file at path, such as
// ~/.local/state/llm-bar/session.json. It resumes the session saved there
// if that's still running, until the same end, and takes the schedule's
// slots up to the save as seen, so a scheduled session the owner ended
// doesn't start again. From then on, every change is saved, mode 0600 in a
// 0700 directory; report gets an error saving, which leaves the session as
// it is. A missing file is an app that was off.
func (s *Session) Keep(path string, report func(error)) error {
	b, err := os.ReadFile(path)
	var sv saved
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return fmt.Errorf("session: %w", err)
	default:
		if err := json.Unmarshal(b, &sv); err != nil {
			return fmt.Errorf("session: %s: %w", path, err)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.path, s.report = path, report
	if s.now().Before(sv.Ends) {
		s.started, s.ends, s.muted = sv.Started, sv.Ends, sv.Muted
		s.change()
	}
	s.last = sv.Saved
	return nil
}

// save writes the session to its file, if it's kept in one. s.mu is held.
func (s *Session) save() {
	if s.path == "" {
		return
	}
	if err := writeSaved(s.path, saved{Started: s.started, Ends: s.ends, Muted: s.muted, Saved: s.now()}); err != nil && s.report != nil {
		s.report(fmt.Errorf("session: saving %s: %w", s.path, err))
	}
}

// writeSaved writes sv to path through a temporary file, so a reader never
// sees half of it.
func writeSaved(path string, sv saved) error {
	b, err := json.Marshal(sv)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".session-*.json")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
