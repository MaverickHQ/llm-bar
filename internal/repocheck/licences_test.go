package repocheck_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// TestEveryComponentHasALicence is phase 4's S4-2 (R4.1–R4.3, D60): every
// component of the host binary (the modules go list -deps names for
// ./cmd/llm-bar, and Go itself), of the firmware (the board's lock, and the
// rows of THIRD_PARTY.md's firmware table, the Montserrat font's among them)
// and of the setup page's flasher (its npm lock) has a THIRD_PARTY.md row at
// its version and a licence text in licenses/, which a row of
// licenses/README.md names it in.
func TestEveryComponentHasALicence(t *testing.T) {
	t.Run("the repository", func(t *testing.T) {
		mods, err := repocheck.LinkedModules(repo)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.ContainsFunc(mods, func(m repocheck.Module) bool { return m.Path == "golang.org/x/crypto" }) {
			t.Fatalf("go list -deps ./cmd/llm-bar names %v; want golang.org/x/crypto among them (the SSH server)", mods)
		}
		vs, err := repocheck.Licences(repo, mods)
		if err != nil {
			t.Fatal(err)
		}
		for _, v := range vs {
			t.Errorf("the repository: %s", v)
		}
	})

	t.Run("a planted tree", func(t *testing.T) {
		root := plant(t, map[string]string{
			"go.mod": "module x\n\ngo 1.26.0\n\ntoolchain go1.26.11\n",
			"device/dependencies.lock.esp32s3": "dependencies:\n" +
				"  david-cermak/libssh:\n    component_hash: aa\n    source:\n      type: service\n    version: 0.12.2\n" + // 2: listed, with a text
				"  idf:\n    source:\n      type: idf\n    version: 5.5.6\n" + // 7: listed as v5.5.6, with a text
				"  lcd349:\n    source:\n      git: https://example.invalid/kit.git\n    version: cdc1d8936dd9a565cacefa8c9fa0e432850e5941\n" + // 11: listed by its short commit
				"  lvgl/lvgl:\n    version: 9.6.0\n" + // 15: no text
				"  espressif/sock_utils:\n    version: 0.3.0\n" + // 17: listed at another version
				"direct_dependencies:\n- idf\ntarget: esp32s3\n",
			"internal/setup/web/esp-web-tools/10.4.0/package-lock.json": `{"name": "esp-web-tools", "packages": {
				"": {"name": "esp-web-tools", "version": "10.4.0"},
				"node_modules/lit": {"version": "3.3.3"},
				"node_modules/@types/trusted-types": {"version": "2.0.7"},
				"node_modules/tslib": {"version": "2.8.1"}}}`,
			"THIRD_PARTY.md": "# Third-party software\n\n## Go\n\n| Module | Version | Licence |\n|---|---|---|\n" +
				"| Go (`go`) | go1.26.11 | BSD-3-Clause |\n" +
				"| `github.com/a/one` | v1.1.1 | MIT |\n" +
				"| `github.com/a/two` | v0.2.0 | MIT |\n" +
				"\n## Firmware (`device/`)\n\n| Component | Version | Licence |\n|---|---|---|\n" +
				"| `david-cermak/libssh` | 0.12.2 | LGPL-2.1 |\n" +
				"| ESP-IDF (`idf`) | v5.5.6 | Apache-2.0 |\n" +
				"| lcd349-kit (`lcd349`) | v0.2.2 (`cdc1d89`) | Apache-2.0 |\n" +
				"| `lvgl/lvgl` | 9.6.0 | MIT |\n" +
				"| `espressif/sock_utils` | 0.2.2 | Apache-2.0 |\n" +
				"| `montserrat`, LVGL's built-in font | with LVGL 9.6.0 | OFL-1.1 |\n" +
				"| `fontawesome5`, symbols in it | with LVGL 9.6.0 | OFL-1.1 |\n" +
				"\n### The emulator build\n\n| Library | Licence |\n|---|---|\n| libssh (Homebrew) | LGPL-2.1 |\n" +
				"\n## The flasher\n\n| Package | Version | Licence |\n|---|---|---|\n" +
				"| `esp-web-tools` | 10.4.0 | Apache-2.0 |\n" +
				"| `lit` | 3.3.3 | BSD-3-Clause |\n",
			"licenses/README.md": "| File | Components | Licence |\n|---|---|---|\n" +
				"| `go.txt` | `go` | BSD-3-Clause |\n" +
				"| `github.com-a-one.txt` | `github.com/a/one` | MIT |\n" +
				"| `github.com-a-two.txt` | `github.com/a/two` | MIT |\n" + // its file is empty
				"| `libssh.txt` | `david-cermak/libssh` | LGPL-2.1 |\n" +
				"| `esp-idf.txt` | `idf` | Apache-2.0 |\n" +
				"| `kit.txt` | `lcd349` | Apache-2.0 |\n" +
				"| `sock_utils.txt` | `espressif/sock_utils` | Apache-2.0 |\n" +
				"| `montserrat.txt` | `montserrat` | OFL-1.1 |\n" + // its file is missing
				"| `esp-web-tools.txt` | `esp-web-tools` | Apache-2.0 |\n" +
				"| `npm-lit.txt` | `lit` | BSD-3-Clause |\n" +
				"| `npm-tslib.txt` | `tslib` | 0BSD |\n",
			"licenses/go.txt":               "Go's licence\n",
			"licenses/github.com-a-one.txt": "MIT\n",
			"licenses/github.com-a-two.txt": "",
			"licenses/libssh.txt":           "LGPL\n",
			"licenses/esp-idf.txt":          "Apache\n",
			"licenses/kit.txt":              "Apache\n",
			"licenses/sock_utils.txt":       "Apache\n",
			"licenses/esp-web-tools.txt":    "Apache\n",
			"licenses/npm-lit.txt":          "BSD\n",
			"licenses/npm-tslib.txt":        "0BSD\n",
			"licenses/orphan.txt":           "a text no row names\n",
		})
		mods := []repocheck.Module{
			{Path: "github.com/a/one", Version: "v1.1.1"},
			{Path: "github.com/a/two", Version: "v0.2.0"},
			{Path: "github.com/a/three", Version: "v3.0.0"},
		}
		vs, err := repocheck.Licences(root, mods)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, v := range vs {
			got = append(got, v.String())
		}
		want := []string{
			"github.com/a/two v0.2.0: licenses/github.com-a-two.txt is empty",
			"github.com/a/three v3.0.0: no row in THIRD_PARTY.md",
			"github.com/a/three v3.0.0: no licence text: no row of licenses/README.md names it",
			"lvgl/lvgl 9.6.0: no licence text: no row of licenses/README.md names it",
			"espressif/sock_utils 0.3.0: no row in THIRD_PARTY.md",
			"montserrat: licenses/montserrat.txt is missing",
			"fontawesome5: no licence text: no row of licenses/README.md names it",
			"tslib 2.8.1: no row in THIRD_PARTY.md",
			"licenses/orphan.txt:0: no row of licenses/README.md names it",
		}
		for _, w := range want {
			if !slices.ContainsFunc(got, func(g string) bool { return strings.HasSuffix(g, w) }) {
				t.Errorf("the rule didn't find %q", w)
			}
		}
		if len(got) != len(want) {
			t.Errorf("the rule found %d problems; want %d:\n  %s", len(got), len(want), strings.Join(got, "\n  "))
		}
	})
}
