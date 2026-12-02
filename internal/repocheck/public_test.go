package repocheck_test

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// home is "~/", spelt in two parts so that this file names no home path of
// its own: the rule reads it too.
const home = "~" + "/"

// checkPublic runs rule, one of the public tree's rules, on a planted tree,
// wanting exactly the violations at want (file:line), then on the
// repository, wanting none. The repository's half skips when it has no
// publish.allowlist, as in the public tree, which the export writes without
// it (D56).
func checkPublic(t *testing.T, rule func(string) ([]repocheck.Violation, error), files map[string]string, want []string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	vs, err := rule(plant(t, files))
	if err != nil {
		t.Fatal(err)
	}
	want = slices.Clone(want)
	slices.Sort(want)
	if got := where(vs); !slices.Equal(got, want) {
		t.Errorf("on the planted tree, the rule found %q; want %q", got, want)
	}
	for _, v := range vs {
		t.Logf("planted: %s", v)
	}
	vs, err = rule(repo)
	if errors.Is(err, repocheck.ErrNoAllowlist) {
		t.Skip("no publish.allowlist: the public tree, whose files the export already chose")
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		t.Errorf("the repository: %s", v)
	}
}

// TestPublicFilesNameNoLocalPath is D57's rule (S4-1; phase 4's R1.4, tasks
// 1.8 and 9.5): no file the allowlist names holds a path under a home
// folder but the user folders the docs rightly name. A ~/ path is refused
// unless it starts with one of them; a file the allowlist doesn't name, an
// image, or a binary file isn't read. A "~/" with no path after it isn't a
// path.
func TestPublicFilesNameNoLocalPath(t *testing.T) {
	// D57's allowed folders, one per line.
	allowed := []string{
		".config/llm-bar/travel-bar.toml", ".config/llm-bar", ".local/state/llm-bar/ctl.sock",
		"Library/LaunchAgents/dev.llm-bar.serve.plist", "Library/Logs/llm-bar",
		".claude/settings.json", "esp/v5.5.6/esp-idf", ".espressif", ".lcd349-board.lock",
		".config/herdr/config.toml", ".config/herdr-pager/devices.toml",
		// A folder D57 names with its slash, named without it.
		".claude", "esp", ".config/herdr", ".config/herdr-pager",
	}
	var ok strings.Builder
	for _, p := range allowed {
		ok.WriteString("See `" + home + p + "`.\n")
	}
	// Prose that ends a sentence after "~/" names no path.
	ok.WriteString("The export catches absolute paths; this catches " + home + ".\n")
	checkPublic(t, repocheck.LocalPaths, map[string]string{
		"publish.allowlist": "# The public files.\nREADME.md\ndocs/run.md\ndocs/allowed.md\ndocs/images/\ninternal/\nbin/\n",
		// A file the allowlist names, holding a sibling checkout's path (9.5).
		"README.md":                "# x\n\nThe renders were in `" + home + "llm-bar-p2/build/font-dots/`.\n",
		"docs/run.md":              "The logs are in " + home + ".run-phase/out, the runner's.\n",
		"docs/allowed.md":          ok.String(),
		"internal/doctor/tilde.go": "package doctor\n\nfunc tilde(rel string) string { return \"" + home + "\" + rel }\n",
		"docs/images/shot.png":     "a picture of " + home + "llm-bar\n",
		"bin/blob":                 "\x00 " + home + "llm-bar\n",
		// Files the allowlist doesn't name aren't read: they never go public.
		"notes/scratch.md":           home + ".run-phase/out\n",
		".kiro/specs/x/tasks.md":     home + "other-checkout\n",
		"CLAUDE.md":                  home + "llm-bar\n",
		"spikes/fetch/RESULTS.md":    home + "lcd349-kit\n",
		"docs/adr/0001-x.md":         home + "other-checkout\n",
		"docs/product/backlog.md":    home + "crucible\n",
		"docs/reviews/2026-x.md":     home + "llm-bar\n",
		"docs/research/x.md":         home + "llm-bar\n",
		"docs/archive/pagerkit/x.md": home + "llm-bar\n",
	}, []string{"README.md:3", "docs/run.md:1"})
}

// TestNothingPrivateIsAllowlisted (S4-1; phase 4's R1.5, D56; task 9.5): no
// allowlist line names a private path, is in one, or holds one: .kiro/,
// CLAUDE.md, docs/product/, docs/reviews/, docs/research/, docs/archive/,
// docs/adr/ and spikes/.
func TestNothingPrivateIsAllowlisted(t *testing.T) {
	checkPublic(t, repocheck.PrivateAllowlisted, map[string]string{
		"publish.allowlist": strings.Join([]string{
			"# Public, and private.",
			"README.md",               // 2: public
			"docs/setup.md",           // 3: public
			"docs/",                   // 4: holds docs/adr/ and the rest
			".kiro/",                  // 5: private
			".kiro/specs/x/tasks.md",  // 6: in a private folder
			"CLAUDE.md",               // 7: private
			"docs/product/backlog.md", // 8
			"docs/reviews/",           // 9
			"docs/research/x.md",      // 10
			"docs/archive/",           // 11
			"docs/adr/0024-x.md",      // 12
			"spikes/",                 // 13
			"spikes",                  // 14: the folder, named as a file
			"spikesheet.md",           // 15: only starts like one
			"docs/adrs.md",            // 16: likewise
			"internal/",               // 17: public
		}, "\n") + "\n",
	}, []string{
		"publish.allowlist:4", "publish.allowlist:5", "publish.allowlist:6", "publish.allowlist:7",
		"publish.allowlist:8", "publish.allowlist:9", "publish.allowlist:10", "publish.allowlist:11",
		"publish.allowlist:12", "publish.allowlist:13", "publish.allowlist:14",
	})
}

// r21 are R2.1's root entries: the public tree's root holds exactly these
// files and folders.
var r21 = []string{
	"README.md", "LICENSE", "CHANGELOG.md", "CONTRIBUTING.md", "SECURITY.md", "CODE_OF_CONDUCT.md",
	"THIRD_PARTY.md", "GLOSSARY.md", "go.mod", "go.sum", "Makefile", ".gitignore", ".editorconfig",
	".github/", ".claude-plugin/", "apps/", "cmd/", "contrib/", "core/", "device/", "docs/", "e2e/",
	"eval/", "internal/", "kit/", "licenses/", "llm/", "packs/", "plugin/", "source/", "testdata/", "tools/",
}

// TestPublicRootHoldsItsFiles (S4-1; phase 4's R2.1, D56; task 9.5): the
// allowlist's root entries, each line's first part, are exactly R2.1's
// files and folders; it remaps nothing; and each line names a file or a
// folder that's there.
func TestPublicRootHoldsItsFiles(t *testing.T) {
	files := map[string]string{}
	var lines []string
	for _, e := range r21 {
		if name, folder := strings.CutSuffix(e, "/"); folder {
			files[name+"/x.go"] = "package x\n"
		} else {
			files[e] = "x\n"
		}
		if e != "docs/" {
			lines = append(lines, e)
		}
	}
	files["docs/setup.md"] = "# Setting up\n"
	files["publish.allowlist"] = strings.Join(append(lines, "docs/setup.md"), "\n") + "\n"
	t.Run("R2.1's root", func(t *testing.T) {
		vs, err := repocheck.PublicRoot(plant(t, files))
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range vs {
			t.Errorf("%s", v)
		}
	})

	// R2.1's root less two of its entries, then a fault a line.
	faults := []string{
		"CLAUDE.md",         // a root file R2.1 doesn't list
		"spikes/fetch/x.go", // in a root folder R2.1 doesn't list
		"Makefile/",         // a root file, named as a folder
		"docs/gone.md",      // isn't there
		"skill/ -> plugin/", // a remap
	}
	list := append(slices.DeleteFunc(slices.Clone(lines),
		func(l string) bool { return l == "CODE_OF_CONDUCT.md" || l == "tools/" }), "docs/setup.md")
	list = append(list, faults...)
	list = append(list, "internal/x.go") // public, and there
	files["publish.allowlist"] = strings.Join(list, "\n") + "\n"
	files["CLAUDE.md"] = "x\n"
	files["spikes/fetch/x.go"] = "package x\n"
	want := []string{"publish.allowlist:1", "publish.allowlist:1"} // CODE_OF_CONDUCT.md and tools/, left out
	for _, f := range faults {
		want = append(want, "publish.allowlist:"+strconv.Itoa(slices.Index(list, f)+1))
	}
	checkPublic(t, repocheck.PublicRoot, files, want)
}

// TestTheModuleZipLeavesNothingOut (S4-1; phase 4's R1.7, R1.8, D58; task
// 9.5): golang.org/x/mod/zip.CheckDir, over a copy of the files the
// allowlist names, omits none and finds none invalid, so `go install
// github.com/MaverickHQ/llm-bar/cmd/llm-bar@<version>` gets every file the
// build needs. herdr-pager's tools/release had a go.mod of its own, which
// left it out of the module zip.
func TestTheModuleZipLeavesNothingOut(t *testing.T) {
	checkPublic(t, repocheck.ModuleZip, map[string]string{
		"publish.allowlist":     "go.mod\ncmd/\ntools/\ndocs/\nvendor/\n",
		"go.mod":                "module example.com/m\n\ngo 1.26\n",
		"cmd/m/main.go":         "package main\n\nfunc main() {}\n",
		"tools/release/go.mod":  "module example.com/m/tools/release\n\ngo 1.26\n",
		"tools/release/pack.go": "package release\n",
		"tools/dist/main.go":    "package main\n\nfunc main() {}\n",
		"docs/notes?.md":        "A name a module zip can't hold.\n",
		"docs/setup.md":         "# Setting up\n",
		// Vendored: a module at go 1.24 or later leaves out even modules.txt.
		"vendor/modules.txt": "# example.com/x v1.0.0\n",
		// Not allowlisted, so not in the zip, and not its problem.
		"spikes/fetch/go.mod": "module example.com/m/spikes/fetch\n\ngo 1.26\n",
	}, []string{"docs/notes?.md:1", "tools/release:1", "vendor/modules.txt:1"})
}
