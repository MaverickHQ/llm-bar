package repocheck_test

import (
	"go/version"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/mod/modfile"
)

// publicModule is the module path a public clone is fetched by (phase 4's
// R5.4, D58): `go install github.com/MaverickHQ/llm-bar/cmd/llm-bar@…`.
const publicModule = "github.com/MaverickHQ/llm-bar"

// leastToolchain is the oldest Go the module may pin (phase 4's D72): the
// first release with the standard library's fixes the public build needs.
// 1.0.2 raised it to go1.26.12, for GO-2026-7049, GO-2026-7051 and
// GO-2026-7052 in net/http, which llm-bar's code reaches.
const leastToolchain = "go1.26.12"

// TestGoModIsPublic (S4-1, R5.4, R15.2): go.mod names the public module
// path, and pins a toolchain no older than leastToolchain. It reads go.mod
// with x/mod's own parser, which is also why the module requires x/mod
// (task 1.2): 9.5's module-zip check uses x/mod/zip.
func TestGoModIsPublic(t *testing.T) {
	data, err := os.ReadFile(filepath.Join(repo, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := modfile.Parse("go.mod", data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if f.Module == nil || f.Module.Mod.Path != publicModule {
		got := ""
		if f.Module != nil {
			got = f.Module.Mod.Path
		}
		t.Errorf("go.mod's module is %q, want %q", got, publicModule)
	}
	switch {
	case f.Toolchain == nil:
		t.Errorf("go.mod has no toolchain line; want %s or later", leastToolchain)
	case !version.IsValid(f.Toolchain.Name):
		t.Errorf("go.mod's toolchain %q isn't a Go version", f.Toolchain.Name)
	case version.Compare(f.Toolchain.Name, leastToolchain) < 0:
		t.Errorf("go.mod's toolchain is %s; want %s or later", f.Toolchain.Name, leastToolchain)
	}
}
