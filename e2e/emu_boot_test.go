package e2e

import (
	"testing"
)

// TestEmuBootsUnpaired: the firmware, with empty storage, boots to the
// unpaired screen, "pair via usb" (R9.7, herdr-pager's behaviour, adapted),
// drawn on the canvas in the dot fonts.
func TestEmuBootsUnpaired(t *testing.T) {
	e := newEmu(t)
	e.waitUnpaired(t)
}
