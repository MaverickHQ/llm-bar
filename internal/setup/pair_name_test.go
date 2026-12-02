package setup_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// TestPairNamesTheMacAsConfigured (S2-2; 13.3, CI's first run): the offer
// names the Mac as the page's Config.LocalHostName says, whatever this
// machine is called: host_name is the name, and host, which the bar dials, is
// <name>.local. GitHub's macOS runners have a name whose <name>.local the bar
// refuses, so the page's tests give their own.
func TestPairNamesTheMacAsConfigured(t *testing.T) {
	pairHome(t)
	bar := openBar(t, devsim.USBOptions{})
	p := openPage(t, setup.Config{
		App:           writeApp(t, startFixtures(t)),
		Registry:      registry(),
		LocalHostName: func() (string, error) { return "studio-mac", nil },
	})
	resp := p.send(http.MethodPost, "/api/pair", `{"port":"`+bar.Port+`","name":"bar-01"}`, &extras{within: 30 * time.Second})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/pair: %s %s; want 200", resp.Status, text(resp))
	}
	offer, err := bar.Offer(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if offer.HostName != "studio-mac" || offer.Host != "studio-mac.local" {
		t.Errorf("the offer names the Mac %q at %q; want studio-mac at studio-mac.local", offer.HostName, offer.Host)
	}
	p.send(http.MethodPost, "/api/pair/cancel", `{}`, nil)
}

// withMacName is cfg with a Mac's name, studio-mac, if it gives none, so no
// test's pairing depends on this machine's own name (13.3).
func withMacName(cfg setup.Config) setup.Config {
	if cfg.LocalHostName == nil {
		cfg.LocalHostName = func() (string, error) { return "studio-mac", nil }
	}
	return cfg
}
