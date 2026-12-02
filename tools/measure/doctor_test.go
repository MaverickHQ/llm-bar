package measure

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/device"
	"github.com/MaverickHQ/llm-bar/internal/doctor"
)

// TestBoardDoctor is phase 3's task 9.3 (R2): `llm-bar doctor --json
// --live`, run by the fixed llm-bar (the one binary the Mac's firewall
// allows, serveSHA256's), with the real firewall, the bar paired and linked
// to the rig's serve, and the bar running the release build. The bar is
// paired with the test build (the test hooks' BOOT), then the release build
// from make dist's build directory goes on over it, never erasing, so NVS
// keeps the pairing. It links again running the release, whose hello's fw is
// the version this llm-bar ships. The report goes to OutDir/doctor.json.
func TestBoardDoctor(t *testing.T) {
	Require(t)
	port := Port(t)
	s, r := PairAndServe(t, "doctor_pair", fixtureTime, nil)
	s.Close()
	FlashRelease(t, port, DistFirmwareDir())
	s = Open(t, port, "doctor_release")
	boot := waitBooted(t, s, releaseBoot(device.Version()))
	s.Wait(`pump: boot: paired$`, 30*time.Second)
	t.Logf("the release build, paired: %q", boot.Text)

	// The release build logs no "@L" lines, so doctor itself says when the
	// bar has linked: it's asked again until the bar's checks pass.
	var out []byte
	var rep doctor.Report
	for deadline := time.Now().Add(2 * time.Minute); ; time.Sleep(3 * time.Second) {
		out, rep = runDoctor(t, r)
		if check(rep, "bar:pager-01").OK && check(rep, "firmware:pager-01").OK || time.Now().After(deadline) {
			break
		}
	}
	path := filepath.Join(OutDir(t), "doctor.json")
	if err := os.WriteFile(path, []byte(mask(string(out), secrets(Wifi(t)))), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("doctor --json --live (also %s):\n%s", path, out)
	for _, id := range []string{doctor.CheckFirewall, doctor.CheckPort, doctor.CheckServe, "bar:pager-01", "firmware:pager-01"} {
		if c := check(rep, id); !c.OK {
			t.Errorf("doctor's %s check: %+v; want it passed", id, c)
		}
	}
	if c := check(rep, doctor.CheckFirewall); !strings.HasPrefix(c.Detail, "on, and not blocking") && !strings.HasPrefix(c.Detail, pinnedFirewallAllows) {
		t.Errorf("doctor's firewall check says %q; want the real firewall on, and not blocking this binary", c.Detail)
	}
	if c := check(rep, "firmware:pager-01"); !strings.HasPrefix(c.Detail, device.Version()+",") {
		t.Errorf("the bar's firmware check says %q; want the release's %s, as this llm-bar ships", c.Detail, device.Version())
	}
}

// pinnedFirewallAllows is how phase 3's 9.0 binary words the firewall on and
// not blocking it. It was built before 11.1 reworded that detail to "on, and
// not blocking llm-bar, …" (firewall.go's "allow" case, the same verdict: the
// firewall says "permitted" of every path it doesn't block). Either wording is
// the real firewall on and not blocking this binary; off, or blocking, is
// neither. Phase 4's 8.0 binary, built after 11.1, uses the new wording, so
// this one can go once 8.1 passes with it (phase 3's 12.1 found it).
const pinnedFirewallAllows = "on, and allowing llm-bar, "

// runDoctor runs the fixed llm-bar's doctor --json --live on the rig's app
// and profile, with the rig's HOME, and gives its output and report. It
// exits 1 when a check fails, which isn't this function's to judge.
func runDoctor(t testing.TB, r *Rig) ([]byte, doctor.Report) {
	t.Helper()
	out, err := r.Command("doctor", "--json", "--live", "-c", r.App, "--profile", r.Profile).Output()
	var rep doctor.Report
	if jerr := json.Unmarshal(out, &rep); jerr != nil {
		t.Fatalf("doctor --json --live: %v, and its output isn't a report (%v):\n%s", err, jerr, out)
	}
	return out, rep
}

// check is rep's check id, or a failed one saying it's missing.
func check(rep doctor.Report, id string) doctor.Check {
	for _, c := range rep.Checks {
		if c.ID == id {
			return c
		}
	}
	return doctor.Check{ID: id, Detail: "(not in the report)"}
}
