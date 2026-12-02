package setup_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// TestSetupWifiAtMostFour (S3-3; R4.1): the bar takes up to 4 networks
// (APP_NETS_MAX). A confirm with five is refused at once, in the page's
// words, before anything is sent and without waiting for BOOT; the bar has
// had no prov_set and no password. The pairing waits: after BOOT, the same
// confirm with four is sent, and the bar answers ok.
func TestSetupWifiAtMostFour(t *testing.T) {
	pairHome(t)
	bar := openBar(t, devsim.USBOptions{})
	p := openPage(t, setup.Config{})
	resp := p.send(http.MethodPost, "/api/pair", `{"port":"`+bar.Port+`","name":"bar-01"}`, &extras{within: 30 * time.Second})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/pair: %s %s; want 200", resp.Status, text(resp))
	}
	var answer setup.PairAnswer
	decode(t, resp, &answer)
	confirm := func(n int) string {
		var nets []string
		for i := 1; i <= n; i++ {
			nets = append(nets, fmt.Sprintf(`{"ssid":"Net %d","password":"wifi-PLANTED-5%d"}`, i, i))
		}
		return `{"fingerprint":"` + answer.BarFingerprint + `","wifi":[` + strings.Join(nets, ",") + `]}`
	}

	start := time.Now()
	resp = p.send(http.MethodPost, "/api/pair/confirm", confirm(5), &extras{within: 30 * time.Second})
	if resp.StatusCode != http.StatusBadRequest || !strings.Contains(text(resp), "at most 4 networks") {
		t.Errorf("a confirm with five networks: %s %s; want 400, saying the bar takes at most 4 networks", resp.Status, text(resp))
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the refusal took %v; want it at once, not after a wait for BOOT", took)
	}
	if strings.Contains(text(resp), "wifi-PLANTED-5") {
		t.Errorf("the refusal holds a password: %s", text(resp))
	}
	if sets, withPass := sentPasswords(bar, "wifi-PLANTED-5"); sets != 0 || withPass != 0 {
		t.Fatalf("after five networks the bar got %d prov_set and %d lines with a password; want none", sets, withPass)
	}

	shown(t, bar)
	bar.Boot()
	resp = p.send(http.MethodPost, "/api/pair/confirm", confirm(4), &extras{within: 30 * time.Second})
	var result setup.PairResult
	decode(t, resp, &result)
	if resp.StatusCode != http.StatusOK || result.Result != "ok" {
		t.Fatalf("then a confirm with four: %s %s; want 200 and ok", resp.Status, text(resp))
	}
	if set, err := bar.Set(0); err != nil || len(set.WiFi) != 4 {
		t.Errorf("the bar took %+v (%v); want the four networks", set, err)
	}
}

// TestSetupWifiNearMiss (S2-2; R4.3): with the Mac's saved networks faked as
// HomeWiFi and Office 2.4, POST /api/wifi/check with Home WiFi answers one
// near miss, Home WiFi to HomeWiFi: the bar joins only the exact name. It
// takes names only: a body with a password, beside the names or in them,
// is refused, and the refusal doesn't echo it.
func TestSetupWifiNearMiss(t *testing.T) {
	defer setup.SetSavedNetworks(func() []string { return []string{"HomeWiFi", "Office 2.4"} })()
	p := openPage(t, setup.Config{})

	resp := p.send(http.MethodPost, "/api/wifi/check", `{"ssids":["Home WiFi"]}`, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/wifi/check: %s %s; want 200", resp.Status, text(resp))
	}
	var answer setup.WifiCheckAnswer
	decode(t, resp, &answer)
	if want := []setup.NearMiss{{Given: "Home WiFi", Known: "HomeWiFi"}}; len(answer.NearMisses) != 1 || answer.NearMisses[0] != want[0] {
		t.Errorf("the near misses are %+v; want %+v", answer.NearMisses, want)
	}

	resp = p.send(http.MethodPost, "/api/wifi/check", `{"ssids":["HomeWiFi","Office 2.4","Hotel Guest"]}`, nil)
	decode(t, resp, &answer)
	if resp.StatusCode != http.StatusOK || answer.NearMisses == nil || len(answer.NearMisses) != 0 {
		t.Errorf("exact names and a network the Mac doesn't know: %s %s; want 200 and an empty list", resp.Status, text(resp))
	}

	const pass = "wifi-PLANTED-4"
	for _, body := range []string{
		`{"ssids":["Home WiFi"],"password":"` + pass + `"}`,
		`{"ssids":[{"ssid":"Home WiFi","password":"` + pass + `"}]}`,
		`{"wifi":[{"ssid":"Home WiFi","password":"` + pass + `"}]}`,
	} {
		resp := p.send(http.MethodPost, "/api/wifi/check", body, nil)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("POST /api/wifi/check %s: %s; want 400, names only", body, resp.Status)
		}
		if strings.Contains(text(resp), pass) {
			t.Errorf("the refusal of %s echoes the password: %s", body, text(resp))
		}
	}
}

// TestSetupWifiCheckWithNoNames (S2-2; lane pair's review, finding 9): with
// no names there's nothing to compare, so POST /api/wifi/check answers the
// empty list without asking the Mac for its saved networks (networksetup:
// the Mac's boundary, which tests fake).
func TestSetupWifiCheckWithNoNames(t *testing.T) {
	asked := 0
	defer setup.SetSavedNetworks(func() []string { asked++; return []string{"HomeWiFi"} })()
	p := openPage(t, setup.Config{})
	for _, body := range []string{`{}`, `{"ssids":[]}`} {
		resp := p.send(http.MethodPost, "/api/wifi/check", body, nil)
		var answer setup.WifiCheckAnswer
		decode(t, resp, &answer)
		if resp.StatusCode != http.StatusOK || answer.NearMisses == nil || len(answer.NearMisses) != 0 {
			t.Errorf("POST /api/wifi/check %s: %s %+v; want 200 and an empty list", body, resp.Status, answer)
		}
	}
	if asked != 0 {
		t.Errorf("the check with no names asked the Mac for its saved networks %d times; want none", asked)
	}
}
