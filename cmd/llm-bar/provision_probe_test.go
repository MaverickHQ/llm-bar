package main

import (
	"path/filepath"
	"regexp"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/link/devices"
)

// TestProvisionAgainUpdatesItsEntry pairs the fixture device three times
// with no --name (R9.8, as herdr-pager's provision: the same key under any
// name is re-pairing, and updates its entry). Each run exits 0 with a bar-NN
// name in its prov_set (R9.9), and devices.toml always holds the one device,
// with the fixture device's key. Since task 17.0g the name is in the
// prov_offer, and provArgs passes --yes. It doesn't pin which bar-NN: the lane's
// review found that re-pairing without --name renames the device (see
// runlog/link.md, Review). Added in the lane's review.
func TestProvisionAgainUpdatesItsEntry(t *testing.T) {
	home := newHome(t)
	args, stdin, _ := provArgs(t)
	const devFP = "SHA256://a7FlX9Y4t0WSS+W8ANyY4w+5+axSEVbGzNXp6txjY" // the config fixtures' README
	barNN := regexp.MustCompile(`^bar-[0-9]{2}$`)
	for run := 1; run <= 3; run++ {
		dev := fakeDevice(t)
		if _, stderr, code := llmBarIn(t, stdin, append(args, "--port", dev.tty)...); code != 0 {
			t.Fatalf("pairing %d: exit %d, stderr %q", run, code, stderr)
		}
		gotSet(t, dev)
		offer := dev.offer(t)
		if !barNN.MatchString(offer.Name) {
			t.Errorf("pairing %d: the prov_offer names %q; want a bar-NN", run, offer.Name)
		}
		devs, err := devices.Load(filepath.Join(configDirOf(home), "devices.toml"))
		if err != nil || len(devs) != 1 || devs[0].Fingerprint() != devFP || devs[0].Name != offer.Name {
			t.Errorf("pairing %d: devices.toml holds %v (%v); want the one device, %s, with the fixture device's key", run, devs, err, offer.Name)
		}
	}
}
