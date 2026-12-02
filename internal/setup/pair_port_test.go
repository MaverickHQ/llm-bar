package setup_test

import (
	"net/http"
	"os"
	"regexp"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// writeAppListening writes the example app, fetching from fixtures, with its
// [server] listen set to listen, and gives its path.
func writeAppListening(t *testing.T, listen string) string {
	t.Helper()
	path := writeApp(t, startFixtures(t))
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^listen\s*=\s*".*"$`)
	if !re.Match(b) {
		t.Fatal("the example app has no [server] listen line")
	}
	if err := os.WriteFile(path, re.ReplaceAll(b, []byte(`listen = "`+listen+`"`)), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestPairOffersTheAppsPort (S3-3; phase 4's code review, C14): the offer
// gives the bar the port serve listens on, the app's server.listen, not
// always 2278: with listen = "0.0.0.0:2299", the bar is offered :2299, so it
// dials the serve that runs this app.
func TestPairOffersTheAppsPort(t *testing.T) {
	pairHome(t)
	bar := openBar(t, devsim.USBOptions{})
	p := openPage(t, setup.Config{App: writeAppListening(t, "0.0.0.0:2299"), Registry: registry()})
	resp := p.send(http.MethodPost, "/api/pair", `{"port":"`+bar.Port+`","name":"bar-01"}`, &extras{within: 30 * time.Second})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/pair: %s %s; want 200", resp.Status, text(resp))
	}
	offer, err := bar.Offer(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if offer.Port != 2299 {
		t.Errorf("with the app's listen at 0.0.0.0:2299, the offer is for :%d; want :2299", offer.Port)
	}
	p.send(http.MethodPost, "/api/pair/cancel", `{}`, nil)
}
