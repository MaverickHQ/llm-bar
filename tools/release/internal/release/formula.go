package release

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"
)

// Homepage is the public repository. A release's files are published at
// Homepage/releases/download/v<version>/<name>.
const Homepage = "https://github.com/MaverickHQ/llm-bar"

// DownloadDir is where the release of version publishes its files: the
// bottle's root_url too.
func DownloadDir(version string) string { return Homepage + "/releases/download/v" + version }

// DownloadURL is where the release of version publishes the file name.
func DownloadURL(version, name string) string { return DownloadDir(version) + "/" + name }

// BottleTag is the one Mac the release workflow bottles for: macOS 15,
// Sequoia, on Apple Silicon (D62).
const BottleTag = "arm64_sequoia"

// FormulaOptions are the formula's inputs.
type FormulaOptions struct {
	Version      string // the formula's version: the tag without its v
	Sums         string // the release's SHA256SUMS
	Bottle       string // brew bottle --json's file, or ""
	LocalArchive string // the archive, for a file:// URL, or ""
	Template     []byte // contrib/homebrew/llm-bar.rb.tmpl
}

// FormulaData is what the formula's template is filled with.
type FormulaData struct {
	Version string // the formula's version: 1.0.0-rc.1, then 1.0.0
	Release string // its release part, which llm-bar --version says
	URL     string // the archive's download URL, or its file:// path
	SHA256  string // the archive's sha256, in hex
	Bottle  *BottleData
}

// BottleData is the formula's bottle block.
type BottleData struct {
	RootURL string
	Rebuild int
	Tags    []BottleSum
}

// BottleSum is one of the bottle block's sha256 lines.
type BottleSum struct {
	Cellar string // as Ruby writes it: :any_skip_relocation, or a quoted path
	Tag    string
	SHA256 string
}

// Formula fills the formula's template for the release of o.Version (R8.1
// to R8.5): the archive SHA256SUMS lists, by its download URL (or, with
// LocalArchive, its file:// path, after checking it's the one SHA256SUMS
// lists) and sha256; with Bottle, the bottle brew bottle --json describes,
// which must be the release's arm64_sequoia bottle at its download URL, and
// the one SHA256SUMS lists if it lists one. It refuses a template whose
// formula wouldn't pin the archive.
func Formula(o FormulaOptions) ([]byte, error) {
	if err := CheckVersion(o.Version); err != nil {
		return nil, err
	}
	if o.Bottle != "" && o.LocalArchive != "" {
		return nil, errors.New("--bottle and --local-archive: a bottle is for the released archive, and --local-archive's formula is the one the bottle is built from")
	}
	sumsData, err := os.ReadFile(o.Sums)
	if err != nil {
		return nil, err
	}
	sums, err := parseSums(sumsData)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", o.Sums, err)
	}
	name := ArchiveName(o.Version)
	sum, ok := sums[name]
	if !ok {
		return nil, fmt.Errorf("%s lists no %s", SumsName, name)
	}
	d := FormulaData{Version: o.Version, Release: ReleasePart(o.Version), URL: DownloadURL(o.Version, name), SHA256: sum}

	if o.LocalArchive != "" {
		if filepath.Base(o.LocalArchive) != name {
			return nil, fmt.Errorf("--local-archive %s isn't %s", o.LocalArchive, name)
		}
		b, err := os.ReadFile(o.LocalArchive)
		if err != nil {
			return nil, err
		}
		if got := fmt.Sprintf("%x", sha256.Sum256(b)); got != sum {
			return nil, fmt.Errorf("--local-archive %s's sha256 is %s, but %s says %s: it isn't the release's archive", o.LocalArchive, got, SumsName, sum)
		}
		abs, err := filepath.Abs(o.LocalArchive)
		if err != nil {
			return nil, err
		}
		d.URL = "file://" + abs
	}
	if o.Bottle != "" {
		b, err := readBottle(o.Bottle, o.Version, sums)
		if err != nil {
			return nil, fmt.Errorf("the bottle, %s: %w", o.Bottle, err)
		}
		d.Bottle = b
	}

	t, err := template.New("llm-bar.rb").Option("missingkey=error").Parse(string(o.Template))
	if err != nil {
		return nil, fmt.Errorf("the template: %w", err)
	}
	var out bytes.Buffer
	if err := t.Execute(&out, d); err != nil {
		return nil, fmt.Errorf("the template: %w", err)
	}
	rb := out.String()
	if !strings.Contains(rb, `url "`+d.URL+`"`) || !strings.Contains(rb, `sha256 "`+d.SHA256+`"`) {
		return nil, fmt.Errorf("the template's formula doesn't pin the archive: it needs url %q and sha256 %q", d.URL, d.SHA256)
	}
	return out.Bytes(), nil
}

// parseSums reads sha256sum's lines, by file name.
func parseSums(b []byte) (map[string]string, error) {
	sums := map[string]string{}
	for i, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		m := sumLineRE.FindStringSubmatch(line)
		if m == nil {
			return nil, fmt.Errorf("line %d isn't sha256sum's form: %q", i+1, line)
		}
		sums[m[2]] = strings.ToLower(m[1])
	}
	return sums, nil
}

// bottleJSON is the part of brew bottle --json's file the formula takes: one
// formula, keyed by its full name in its tap.
type bottleJSON map[string]bottleEntry

// bottleEntry is one formula's entry in brew bottle --json's file.
type bottleEntry struct {
	Formula struct {
		Name       string `json:"name"`
		PkgVersion string `json:"pkg_version"`
	} `json:"formula"`
	Bottle struct {
		RootURL string `json:"root_url"`
		Cellar  string `json:"cellar"`
		Rebuild int    `json:"rebuild"`
		Tags    map[string]struct {
			Filename string `json:"filename"`
			SHA256   string `json:"sha256"`
		} `json:"tags"`
	} `json:"bottle"`
}

// readBottle reads brew bottle --json's file at path, for llm-bar at
// version: one formula, llm-bar at version, its bottle for arm64_sequoia
// alone, named as the release carries it, at the release's download URL,
// and the one sums lists, if it lists one.
func readBottle(path, version string, sums map[string]string) (*BottleData, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var j bottleJSON
	if err := json.Unmarshal(raw, &j); err != nil {
		return nil, err
	}
	if len(j) != 1 {
		return nil, fmt.Errorf("it describes %d formulae, %q; want llm-bar alone", len(j), slices.Sorted(maps.Keys(j)))
	}
	f := j[slices.Collect(maps.Keys(j))[0]]
	if f.Formula.Name != Project || f.Formula.PkgVersion != version {
		return nil, fmt.Errorf("it's %s %s's, not %s %s's", f.Formula.Name, f.Formula.PkgVersion, Project, version)
	}
	if f.Bottle.RootURL != DownloadDir(version) {
		return nil, fmt.Errorf("its root_url is %q; want the release's download URL, %s", f.Bottle.RootURL, DownloadDir(version))
	}
	tag, ok := f.Bottle.Tags[BottleTag]
	if !ok || len(f.Bottle.Tags) != 1 {
		return nil, fmt.Errorf("its bottles are for %q; want %s alone (macOS 15 on Apple Silicon)", slices.Sorted(maps.Keys(f.Bottle.Tags)), BottleTag)
	}
	if tag.Filename != BottleName(version) {
		return nil, fmt.Errorf("its bottle is %s; want %s, as the release carries it", tag.Filename, BottleName(version))
	}
	if len(tag.SHA256) != 64 {
		return nil, fmt.Errorf("its bottle's sha256 is %q", tag.SHA256)
	}
	if listed, ok := sums[tag.Filename]; ok && listed != strings.ToLower(tag.SHA256) {
		return nil, fmt.Errorf("its bottle's sha256 is %s, but %s says %s", tag.SHA256, SumsName, listed)
	}
	// brew bottle --json writes a relocatable bottle's cellar as its symbol's
	// name, without the colon (any, any_skip_relocation), and any other as a
	// path; the bottle block wants the symbol, or the path quoted.
	cellar := f.Bottle.Cellar
	switch {
	case cellar == "any" || cellar == "any_skip_relocation":
		cellar = ":" + cellar
	case strings.HasPrefix(cellar, ":") && cellar[1:] != "" && strings.Trim(cellar[1:], "abcdefghijklmnopqrstuvwxyz_") == "":
	case strings.HasPrefix(cellar, "/"):
		cellar = strconv.Quote(cellar)
	default:
		return nil, fmt.Errorf("its cellar is %q; want any_skip_relocation or any, as brew bottle writes them, or a path", cellar)
	}
	return &BottleData{
		RootURL: f.Bottle.RootURL,
		Rebuild: f.Bottle.Rebuild,
		Tags:    []BottleSum{{Cellar: cellar, Tag: BottleTag, SHA256: strings.ToLower(tag.SHA256)}},
	}, nil
}
