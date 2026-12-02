package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestProvisionOffersTheAppsPort (S1-1; phase 4's code review, C14): with
// -c, provision offers the bar the port in the app's server.listen, where
// serve listens for that app, not always 2278: the example app with listen
// = "0.0.0.0:2299" gives an offer for :2299.
func TestProvisionOffersTheAppsPort(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "apps", "travel-bar", "llm-bar.toml"))
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^listen\s*=\s*".*"$`)
	if !re.Match(b) {
		t.Fatal("the example app has no [server] listen line")
	}
	app := filepath.Join(t.TempDir(), "llm-bar.toml")
	if err := os.WriteFile(app, re.ReplaceAll(b, []byte(`listen = "0.0.0.0:2299"`)), 0o600); err != nil {
		t.Fatal(err)
	}
	args, stdin, _ := provArgs(t)
	newHome(t)
	dev := fakeDevice(t)
	_, stderr, code := llmBarIn(t, stdin, append(args, "-c", app, "--port", dev.tty)...)
	if code != 0 {
		t.Fatalf("provision -c <app listening on :2299>: exit %d, stderr %q", code, stderr)
	}
	if offer := dev.offer(t); offer.Port != 2299 {
		t.Errorf("with the app's listen at 0.0.0.0:2299, the prov_offer is for :%d; want :2299", offer.Port)
	}
}
