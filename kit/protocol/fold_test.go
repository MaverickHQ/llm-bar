package protocol_test

import (
	"maps"
	"slices"
	"testing"
	"unicode"
)

// TestOnlyLongSAndKelvinFoldToASCII pins what the firmware's codec assumes
// (device/main/app/codec.c's same_key, the code review's C36): Go's decoder
// matches a key to a field as strings.EqualFold folds it, and of the runes
// beyond ASCII only the long s (U+017F) and the Kelvin sign (U+212A) fold to
// an ASCII letter. Every field's name is ASCII, so the firmware folds those
// two and ASCII's letters, and two keys Go would take for one field, the bar
// refuses too. If a Unicode update adds a third, same_key must learn it.
func TestOnlyLongSAndKelvinFoldToASCII(t *testing.T) {
	got := map[rune]rune{} // a rune beyond ASCII: the ASCII letter it folds to
	for a := 'a'; a <= 'z'; a++ {
		for r := unicode.SimpleFold(a); r != a; r = unicode.SimpleFold(r) {
			if r > unicode.MaxASCII {
				got[r] = a
			}
		}
	}
	want := map[rune]rune{'ſ': 's', 'K': 'k'}
	if !maps.Equal(got, want) {
		t.Errorf("the runes beyond ASCII that fold to an ASCII letter are %q; want %q", slices.Sorted(maps.Keys(got)), slices.Sorted(maps.Keys(want)))
	}
}
