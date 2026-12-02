package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// linkFixtures are the copied link's fixtures (internal/link/ORIGIN.md).
const linkFixtures = "../../internal/link/testdata"

// newHome gives the test a temporary HOME (R13.2), which the CLI's
// processes inherit, and returns it.
func newHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return home
}

// configDirOf is llm-bar's config directory under home (decision 19).
func configDirOf(home string) string { return filepath.Join(home, ".config", "llm-bar") }

// pairTwo writes the fixture devices.toml, pager-01 and pager-02, as the
// one in home's config directory.
func pairTwo(t *testing.T, home string) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(linkFixtures, "config", "devices.toml"))
	if err != nil {
		t.Fatal(err)
	}
	dir := configDirOf(home)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "devices.toml"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// rows are stdout's lines as fields, without the header.
func rows(stdout string) [][]string {
	var rs [][]string
	for i, l := range strings.Split(strings.TrimSpace(stdout), "\n") {
		if i > 0 {
			rs = append(rs, strings.Fields(l))
		}
	}
	return rs
}

// TestDevicesListAndRevoke runs `devices list` and `devices revoke` as
// processes on the fixture devices.toml (R9.8). The expected fingerprints
// and dates are the fixture README's.
func TestDevicesListAndRevoke(t *testing.T) {
	home := newHome(t)
	pager01 := []string{"pager-01", "ssh-ed25519", "SHA256://a7FlX9Y4t0WSS+W8ANyY4w+5+axSEVbGzNXp6txjY", "2026-10-22T09:30:00Z"}
	pager02 := []string{"pager-02", "ssh-ed25519", "SHA256:gX1c8/ZMiowHYSu8PWSbHJMDfUs8t944xZ5Nx2lT27I", "2026-10-23T18:05:00Z"}

	stdout, stderr, code := llmBar(t, "devices", "list")
	if code != 0 || !strings.Contains(stdout, "No paired devices") {
		t.Errorf("devices list with none paired: exit %d, stdout %q, stderr %q; want exit 0 and No paired devices", code, stdout, stderr)
	}

	pairTwo(t, home)
	stdout, stderr, code = llmBar(t, "devices", "list")
	if code != 0 {
		t.Fatalf("devices list: exit %d, stderr %q", code, stderr)
	}
	if got := rows(stdout); !slices.EqualFunc(got, [][]string{pager01, pager02}, slices.Equal) {
		t.Errorf("devices list rows:\n%q\nwant\n%q\nstdout:\n%s", got, [][]string{pager01, pager02}, stdout)
	}
	if head := strings.Fields(strings.SplitN(stdout, "\n", 2)[0]); !slices.Equal(head, []string{"NAME", "TYPE", "FINGERPRINT", "ADDED"}) {
		t.Errorf("devices list header %q; want NAME TYPE FINGERPRINT ADDED", head)
	}

	stdout, stderr, code = llmBar(t, "devices", "revoke", "pager-02")
	if code != 0 || !strings.Contains(stdout, "pager-02") || !strings.Contains(stdout, pager02[2]) {
		t.Errorf("devices revoke pager-02: exit %d, stdout %q, stderr %q; want exit 0, naming it and its full fingerprint", code, stdout, stderr)
	}
	stdout, _, code = llmBar(t, "devices", "list")
	if got := rows(stdout); code != 0 || !slices.EqualFunc(got, [][]string{pager01}, slices.Equal) {
		t.Errorf("devices list after the revoke: exit %d, rows %q; want pager-01 alone", code, got)
	}

	if _, stderr, code := llmBar(t, "devices", "revoke", "pager-09"); code != 1 || !strings.Contains(stderr, "pager-09") {
		t.Errorf("devices revoke pager-09, never paired: exit %d, stderr %q; want exit 1 naming it", code, stderr)
	}
	if _, _, code := llmBar(t, "devices", "forget", "pager-01"); code != 2 {
		t.Errorf("devices forget: exit %d; want 2, a usage error", code)
	}
	if _, _, code := llmBar(t, "devices", "list"); code != 0 {
		t.Errorf("devices list at the end: exit %d", code)
	}
}
