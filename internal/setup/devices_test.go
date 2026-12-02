package setup_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// serveWithDevices is serve's side of the control socket (S2-2's fake at
// serve's boundary), answering status with devs, until the test ends.
func serveWithDevices(t *testing.T, devs ...ctl.DeviceStatus) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "lbctl") // short: macOS's socket paths are at most 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "ctl.sock")
	status := func(context.Context, ctl.Request) ctl.Reply {
		return ctl.Reply{OK: true, Status: &ctl.Status{Devices: devs, NeedsOwner: []string{}}}
	}
	srv, err := ctl.Listen(path, map[string]ctl.Handler{ctl.TypeStatus: status})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return path
}

// TestSetupDevices (S2-2; R10.1, R10.2): Manage's bars. GET /api/devices
// lists each bar in devices.toml with its full fingerprint, and whether
// it's linked to serve now, with its firmware, from serve's status (a fake
// control socket). POST /api/devices/revoke {name} removes it. Pairing the
// same key again under the same name, with again (pair_again and a BOOT
// hold, ADR 0020's decision 6), updates its entry: still one bar-01, with
// its key, added now.
func TestSetupDevices(t *testing.T) {
	dir := pairHome(t)
	path := filepath.Join(dir, devices.File)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// The fixture bar as bar-01; as bar-02, the fixtures' host key, used here only as another ed25519 key.
	const otherKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIITD0UXh5rvWrJ9ECHIk1KDIInpniagO0TKg6w/6c/tO"
	const otherFP = "SHA256:dsn3PXzY9otII88ZqYD/4URNANyDaFaYUI57pc+mMe0"
	then := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	for _, d := range []struct{ name, key string }{{"bar-01", fixtureBarKey}, {"bar-02", otherKey}} {
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(d.key))
		if err != nil {
			t.Fatal(err)
		}
		if err := devices.Add(path, devices.Device{Name: d.name, Key: d.key + " " + d.name, PublicKey: key, Added: then}); err != nil {
			t.Fatal(err)
		}
	}
	sock := serveWithDevices(t, ctl.DeviceStatus{Name: "bar-01", Connected: true, FW: "0.3.0"}, ctl.DeviceStatus{Name: "bar-02", Connected: false})
	p := openPage(t, setup.Config{Ctl: sock})

	list := func(when string) []setup.Device {
		t.Helper()
		resp := p.send(http.MethodGet, "/api/devices", "", nil)
		var answer setup.DevicesAnswer
		decode(t, resp, &answer)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/devices %s: %s %s; want 200", when, resp.Status, text(resp))
		}
		return answer.Devices
	}
	want := []setup.Device{
		{Name: "bar-01", Fingerprint: fixtureBarFP, Linked: true, FW: "0.3.0"},
		{Name: "bar-02", Fingerprint: otherFP, Linked: false},
	}
	if got := list("with two bars"); len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("GET /api/devices: %+v; want %+v", got, want)
	}

	resp := p.send(http.MethodPost, "/api/devices/revoke", `{"name":"bar-02"}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/devices/revoke bar-02: %s %s; want 200", resp.Status, text(resp))
	}
	if devs, err := devices.Load(path); err != nil || len(devs) != 1 || devs[0].Name != "bar-01" {
		t.Errorf("devices.toml after revoking bar-02: %+v (%v); want bar-01 alone", devs, err)
	}
	if got := list("after the revoke"); len(got) != 1 || got[0] != want[0] {
		t.Errorf("GET /api/devices after the revoke: %+v; want %+v", got, want[:1])
	}
	if resp := p.send(http.MethodPost, "/api/devices/revoke", `{"name":"bar-02"}`, nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("revoking bar-02 again: %s %s; want 404", resp.Status, text(resp))
	}

	// bar-01 again: paired, it says no hello until pair_again and its owner's BOOT hold.
	bar := openBar(t, devsim.USBOptions{Paired: true, AutoBoot: true})
	resp = p.send(http.MethodPost, "/api/pair", `{"port":"`+bar.Port+`","name":"bar-01","again":true}`, &extras{within: 30 * time.Second})
	var answer setup.PairAnswer
	decode(t, resp, &answer)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/pair again: %s %s; want 200", resp.Status, text(resp))
	}
	if lines := bar.Lines(); len(lines) == 0 || !strings.Contains(string(lines[0]), `"t":"pair_again"`) {
		t.Errorf("the bar's first line is %q; want pair_again", lines)
	}
	resp = p.send(http.MethodPost, "/api/pair/confirm", `{"fingerprint":"`+answer.BarFingerprint+`","wifi":[{"ssid":"HomeNet-2G","password":"wifi-PLANTED-9"}]}`, &extras{within: 30 * time.Second})
	var result setup.PairResult
	decode(t, resp, &result)
	if result.Result != "ok" {
		t.Fatalf("pairing bar-01 again: %s %s; want ok", resp.Status, text(resp))
	}
	devs, err := devices.Load(path)
	if err != nil || len(devs) != 1 || devs[0].Name != "bar-01" || devs[0].Fingerprint() != fixtureBarFP || !devs[0].Added.After(then) {
		t.Errorf("devices.toml after pairing bar-01 again: %+v (%v); want its one entry, its key, added now", devs, err)
	}
}
