package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/share"
)

// travelBar is the example app, from this package's folder.
const travelBar = "../../apps/travel-bar/llm-bar.toml"

// doctorReport is llm-bar doctor --json's report, as design §llm-bar doctor
// --json gives it: written here from the spec, not from internal/doctor.
type doctorReport struct {
	OK     bool `json:"ok"`
	Checks []struct {
		ID     string `json:"id"`
		Name   string `json:"name"`
		OK     bool   `json:"ok"`
		Detail string `json:"detail"`
		Fix    string `json:"fix"`
	} `json:"checks"`
}

// check is the report's check with id, failing the test if there's none.
func (r doctorReport) check(t *testing.T, id string) (ok bool, detail, fix string) {
	t.Helper()
	for _, c := range r.Checks {
		if c.ID == id {
			return c.OK, c.Detail, c.Fix
		}
	}
	t.Fatalf("the report has no check %q: %+v", id, r)
	return false, "", ""
}

// TestDoctorOnAnEmptyHome is lane mac's tracer bullet (phase 3's 2.1, S3-1
// and S1-1; R2.1): llm-bar doctor --json, run as a process on a new HOME,
// makes llm-bar's folder, mode 0700, and the Mac's key in it, as serve
// would, and says both are ok; says the profile fails, with a fix that
// names llm-bar setup; and exits 1, since a check fails.
func TestDoctorOnAnEmptyHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(share.Env, "")

	stdout, stderr, code := llmBar(t, "doctor", "--json", "-c", travelBar)
	if code != 1 {
		t.Errorf("exit %d, stderr %q; want 1, since the profile check fails", code, stderr)
	}
	var r doctorReport
	if err := json.Unmarshal([]byte(stdout), &r); err != nil {
		t.Fatalf("stdout isn't the report: %v\n%s", err, stdout)
	}
	if r.OK {
		t.Error(`the report says "ok": true with no profile`)
	}

	dir := filepath.Join(home, ".config", "llm-bar")
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("doctor didn't make llm-bar's folder: %v", err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Errorf("%s is %v; want a folder, mode 0700", dir, info.Mode())
	}
	// The Mac's key is the one serve makes there: an OpenSSH private key,
	// host_ed25519, that loads.
	pem, err := os.ReadFile(filepath.Join(dir, "host_ed25519"))
	if err != nil {
		t.Fatalf("doctor didn't make the Mac's key: %v", err)
	}
	signer, err := ssh.ParsePrivateKey(pem)
	if err != nil {
		t.Fatalf("the Mac's key doesn't load: %v", err)
	}

	if ok, detail, _ := r.check(t, "folder"); !ok {
		t.Errorf("folder: not ok (%s); want ok, as doctor made it", detail)
	}
	ok, detail, _ := r.check(t, "host_key")
	if !ok {
		t.Errorf("host_key: not ok (%s); want ok, as doctor made it", detail)
	}
	if fp := ssh.FingerprintSHA256(signer.PublicKey()); !strings.Contains(detail, fp) {
		t.Errorf("host_key's detail %q doesn't give the key's fingerprint, %s", detail, fp)
	}
	ok, detail, fix := r.check(t, "profile")
	if ok {
		t.Errorf("profile: ok (%s) with no profile; want it to fail", detail)
	}
	if !strings.Contains(fix, "llm-bar setup") {
		t.Errorf("profile's fix %q doesn't name llm-bar setup", fix)
	}
}
