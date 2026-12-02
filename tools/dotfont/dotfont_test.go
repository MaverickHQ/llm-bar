package dotfont

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The repository's root, from this package's directory.
const root = "../.."

// TestDotFontGenUpToDate (S2-1, phase 2's task 3.1): generating from the font sources gives the committed
// dotfont_gen.c, byte for byte. Regenerate it with `go run ./tools/dotfont/cmd/dotfont`.
func TestDotFontGenUpToDate(t *testing.T) {
	set, err := Load(filepath.Join(root, FontsDir))
	if err != nil {
		t.Fatal(err)
	}
	want := set.C()
	got, err := os.ReadFile(filepath.Join(root, CFile))
	if err != nil {
		t.Fatalf("%v: run go run ./tools/dotfont/cmd/dotfont", err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is out of date with %s: run go run ./tools/dotfont/cmd/dotfont", CFile, FontsDir)
	}
}
