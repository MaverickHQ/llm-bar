package main

import (
	"fmt"
	"io"
	"log/slog"
	"os"
)

// An outputFile is a writer of serve's that's a file: its mode can be read
// and changed through it, with no path. *os.File is one.
type outputFile interface {
	Stat() (os.FileInfo, error)
	Chmod(os.FileMode) error
}

// privateOutput makes f, the stream of serve's that name names ("standard
// output" or "standard error"), readable and writable by its owner only
// (0600) when it's a regular file that its group or others have any
// permission on (O-58, D83). A pipe, a terminal or /dev/null is left alone.
// Its error names the stream.
func privateOutput(name string, f outputFile) error {
	fi, err := f.Stat()
	if err != nil {
		return fmt.Errorf("%s, not made 0600: %w", name, err)
	}
	if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o077 == 0 {
		return nil
	}
	if err := f.Chmod(0o600); err != nil {
		return fmt.Errorf("%s, not made 0600: %w", name, err)
	}
	return nil
}

// privateStreams calls privateOutput on c's writers that are files, as they
// are when launchd or Homebrew starts serve with its output in a log file.
// It's serve's first step, before its first line (R6.1): it acts on the
// cli's writers, not on os.Stdout. A stream it can't make private gets one
// warning on c.stderr, and serve goes on (R6.2).
func privateStreams(c *cli) {
	for _, s := range []struct {
		name string
		w    io.Writer
	}{{"standard output", c.stdout}, {"standard error", c.stderr}} {
		f, ok := s.w.(outputFile)
		if !ok {
			continue
		}
		if err := privateOutput(s.name, f); err != nil {
			slog.New(slog.NewTextHandler(c.stderr, nil)).Warn("serve: its log may be readable by others", "err", err)
		}
	}
}
