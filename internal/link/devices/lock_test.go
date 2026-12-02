package devices

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestWritersWaitForTheFoldersLock (11.1's review, finding 1): Add, Replace
// and Revoke each read devices.toml, change it and rename a new file over
// it. Without a lock, a revoke on the setup page and a pairing's Add (the
// page's, or provision's in another process) could interleave: Add reads
// [pager-01], Revoke writes [], Add writes [pager-01, …], and the revoked
// key is trusted again. So each writer holds the folder's lock, the one the
// secrets writer takes, from its read to its rename: while another holds
// it, devices.toml isn't replaced.
func TestWritersWaitForTheFoldersLock(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join(configDir, File))
	if err != nil {
		t.Fatal(err)
	}
	devs, err := Load(filepath.Join(configDir, File))
	if err != nil || len(devs) != 2 {
		t.Fatalf("the fixture: %d devices, %v", len(devs), err)
	}
	for _, w := range []struct {
		name  string
		write func(path string) error
	}{
		{"Revoke", func(path string) error { return Revoke(path, "pager-01") }},
		{"Add", func(path string) error { return Add(path, devs[1]) }},
		{"Replace", func(path string) error { return Replace(path, devs[1]) }},
	} {
		t.Run(w.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, File)
			if err := os.WriteFile(path, fixture, 0o600); err != nil {
				t.Fatal(err)
			}
			before, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			d, err := os.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if err := unix.Flock(int(d.Fd()), unix.LOCK_EX); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- w.write(path) }()

			time.Sleep(200 * time.Millisecond)
			if now, err := os.Stat(path); err != nil || !os.SameFile(before, now) {
				t.Errorf("%s replaced devices.toml while another held the folder's lock", w.name)
			}
			unix.Flock(int(d.Fd()), unix.LOCK_UN)
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("%s once the lock was let go: %v", w.name, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatalf("%s didn't finish once the lock was let go", w.name)
			}
		})
	}
}
