package release

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// Checked is what Verify found in a complete release.
type Checked struct {
	Version       string // the release's
	LibsshVersion string
	Bottle        string // the bottle's file name, if it checked one
}

var (
	archiveRE = regexp.MustCompile(`^` + Project + `-(.+)-darwin-arm64\.tar\.gz$`)
	bottleRE  = regexp.MustCompile(`^` + Project + `-(.+)\.arm64_sequoia\.bottle\.tar\.gz$`)
	libsshRE  = regexp.MustCompile(`^libssh-(.+)-source\.tar\.gz$`)
	sumLineRE = regexp.MustCompile(`^([0-9a-fA-F]{64}) [ *](.+)$`)
)

// Verify checks the release's files in dir (S4-3): exactly the archive,
// libssh's source, THIRD_PARTY.md and SHA256SUMS, and Homebrew's bottle if
// withBottle; each file's sha256 as SHA256SUMS lists it; the archive holding
// llm-bar, the app and the firmware in its share folder (the manifest and
// the images it names, the app at the release's version), the notices and
// the licence texts; libssh's source holding its full source and build
// files; and the bottle holding llm-bar's keg at the archive's version. It
// returns every problem it finds, or none; err is for a dir it can't read.
func Verify(dir string, withBottle bool) (Checked, []string, error) {
	var c Checked
	var problems []string
	add := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }

	ents, err := os.ReadDir(dir)
	if err != nil {
		return c, nil, err
	}
	inDir := map[string]bool{}
	for _, e := range ents {
		if !e.Type().IsRegular() {
			add("%s isn't a file", e.Name())
			continue
		}
		inDir[e.Name()] = true
	}

	sums := map[string]string{}
	if !inDir[SumsName] {
		add("%s is missing", SumsName)
	} else {
		b, err := os.ReadFile(filepath.Join(dir, SumsName))
		if err != nil {
			return c, nil, err
		}
		for i, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
			m := sumLineRE.FindStringSubmatch(line)
			switch {
			case m == nil:
				add("%s line %d isn't sha256sum's form: %q", SumsName, i+1, line)
			case strings.ContainsAny(m[2], `/\`):
				add("%s lists %q, which isn't a file in the release's folder", SumsName, m[2])
			case sums[m[2]] != "":
				add("%s lists %s twice", SumsName, m[2])
			default:
				sums[m[2]] = strings.ToLower(m[1])
			}
		}
	}

	// Every name in the folder or SHA256SUMS.
	all := map[string]bool{}
	for n := range inDir {
		all[n] = true
	}
	for n := range sums {
		all[n] = true
	}

	// Which archive, which libssh source, and which bottle.
	pick := func(re *regexp.Regexp, what string) (name, version string) {
		var names []string
		for _, n := range slices.Sorted(maps.Keys(all)) {
			if re.MatchString(n) {
				names = append(names, n)
			}
		}
		switch len(names) {
		case 0:
			add("no %s", what)
			return "", ""
		case 1:
			return names[0], re.FindStringSubmatch(names[0])[1]
		default:
			add("more than one %s: %s", what, strings.Join(names, ", "))
			return "", ""
		}
	}
	archive, version := pick(archiveRE, "archive ("+ArchiveName("<version>")+")")
	source, libsshVersion := pick(libsshRE, "libssh source ("+LibsshSourceName("<version>")+"), which the release must carry (LGPL-2.1, D61)")
	c.Version, c.LibsshVersion = version, libsshVersion
	if version != "" {
		if err := CheckVersion(version); err != nil {
			add("%s: %v", archive, err)
		}
	}
	var bottle, bottleVersion string
	if withBottle {
		bottle, bottleVersion = pick(bottleRE, "bottle ("+BottleName("<version>")+"), which --with-bottle wants")
		if bottle != "" && version != "" && bottleVersion != version {
			add("%s is the bottle of %s, but the archive is %s", bottle, bottleVersion, version)
		}
		c.Bottle = bottle
	}

	// Exactly the release's files, each as SHA256SUMS says.
	want := map[string]bool{ThirdParty: true, SumsName: true}
	for _, n := range []string{archive, source, bottle} {
		if n != "" {
			want[n] = true
		}
	}
	for _, n := range slices.Sorted(maps.Keys(all)) {
		picked := archiveRE.MatchString(n) || libsshRE.MatchString(n) || (withBottle && bottleRE.MatchString(n))
		switch {
		case want[n] || picked:
		case bottleRE.MatchString(n):
			add("%s isn't one of the release's files: a bottle is checked with --with-bottle", n)
		default:
			add("%s isn't one of the release's files", n)
		}
	}
	read := map[string][]byte{}
	for _, n := range slices.Sorted(maps.Keys(want)) {
		if !inDir[n] {
			if n != SumsName {
				add("%s is missing", n)
			}
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, n))
		if err != nil {
			return c, nil, err
		}
		read[n] = b
		if n == SumsName {
			continue
		}
		listed, ok := sums[n]
		if !ok {
			if inDir[SumsName] {
				add("%s doesn't list %s", SumsName, n)
			}
			continue
		}
		if got := sha256.Sum256(b); hex.EncodeToString(got[:]) != listed {
			add("%s doesn't match SHA256SUMS: its sha256 is %x; SHA256SUMS says %s", n, got, listed)
		}
	}

	if b, ok := read[archive]; ok {
		for _, p := range checkArchive(b, version, read[ThirdParty]) {
			add("%s: %s", archive, p)
		}
	}
	if b, ok := read[source]; ok {
		if err := checkLibsshArchive(b, libsshVersion); err != nil {
			add("%s: %v", source, err)
		}
	}
	if b, ok := read[bottle]; ok {
		if err := checkBottle(b, bottleVersion); err != nil {
			add("%s: %v", bottle, err)
		}
	}
	return c, problems, nil
}

// VerifyArchive checks make dist's archive for version in dir, as the phase
// gate runs it: the archive, as Verify checks a release's, and its .sha256
// beside it, in shasum's form, if make dist wrote one. Other files in dir,
// such as an older version's archive, are left alone. err is for a dir it
// can't read.
func VerifyArchive(dir, version string) ([]string, error) {
	if err := CheckVersion(version); err != nil {
		return []string{"PROJECT_VER: " + err.Error()}, nil
	}
	if _, err := os.ReadDir(dir); err != nil {
		return nil, err
	}
	name := ArchiveName(version)
	b, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return []string{fmt.Sprintf("no %s in %s: make dist writes it for PROJECT_VER, %s", name, dir, version)}, nil
	}
	if err != nil {
		return nil, err
	}
	var problems []string
	for _, p := range checkArchive(b, version, nil) {
		problems = append(problems, name+": "+p)
	}
	sum, err := os.ReadFile(filepath.Join(dir, name+".sha256"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		got := sha256.Sum256(b)
		if want := hex.EncodeToString(got[:]) + "  " + name + "\n"; string(sum) != want {
			problems = append(problems, fmt.Sprintf("%s.sha256 says %q; the archive's is %q", name, sum, want))
		}
	}
	return problems, nil
}

// tarFile is a regular file in a gzipped tar.
type tarFile struct {
	mode int64
	data []byte
}

// readTarGz reads the regular files of a gzipped tar under root/, by their
// paths below it.
func readTarGz(b []byte, root string) (map[string]tarFile, error) {
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("not gzip: %w", err)
	}
	tr := tar.NewReader(zr)
	files := map[string]tarFile{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, fmt.Errorf("not a tar archive: %w", err)
		}
		rel, ok := strings.CutPrefix(h.Name, root+"/")
		if (!ok && h.Name != root) || (rel != "" && !filepath.IsLocal(rel)) { // not root/../x either
			return nil, fmt.Errorf("%s is outside its folder, %s/", h.Name, root)
		}
		switch h.Typeflag {
		case tar.TypeDir:
		case tar.TypeReg:
			data, err := io.ReadAll(tr)
			if err != nil {
				return nil, err
			}
			files[path.Clean(rel)] = tarFile{mode: h.Mode, data: data}
		default:
			return nil, fmt.Errorf("%s isn't a file or a folder", h.Name)
		}
	}
}

// checkArchive checks the archive of version, whose THIRD_PARTY.md should be
// the release's, thirdParty (nil if there's none to compare with): R13.1's
// layout, each file in it, and nothing else but licence texts.
func checkArchive(b []byte, version string, thirdParty []byte) []string {
	files, err := readTarGz(b, Root(version))
	if err != nil {
		return []string{err.Error()}
	}
	var problems []string
	add := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }
	fwVersion := ReleasePart(version)

	known := map[string]bool{HostPath: true, "LICENSE": true, ThirdParty: true, FirmwareDir + "/" + ManifestName: true}
	if f, ok := files[HostPath]; !ok {
		add("no %s", HostPath)
	} else if err := checkHost(f.data); err != nil {
		add("%s %v", HostPath, err)
	} else if f.mode&0o111 == 0 {
		add("%s isn't executable (mode %o)", HostPath, f.mode)
	}

	for _, n := range []string{"LICENSE", ThirdParty} {
		if f, ok := files[n]; !ok || len(f.data) == 0 {
			add("no %s", n)
		}
	}
	if f, ok := files[ThirdParty]; ok && thirdParty != nil && !bytes.Equal(f.data, thirdParty) {
		add("its %s isn't the release's", ThirdParty)
	}
	licences := 0
	for n, f := range files {
		if dir, _ := path.Split(n); dir == LicensesDir+"/" {
			known[n] = true
			if len(f.data) > 0 {
				licences++
			} else {
				add("%s is empty", n)
			}
		}
	}
	if licences == 0 {
		add("no third-party licences in %s/", LicensesDir)
	}

	for _, name := range AppFiles {
		n := AppDir + "/" + name
		known[n] = true
		if f, ok := files[n]; !ok || len(f.data) == 0 {
			add("no %s: the app is missing from the share folder", n)
		}
	}

	if mf, ok := files[FirmwareDir+"/"+ManifestName]; !ok {
		add("no firmware: %s/%s is missing", FirmwareDir, ManifestName)
	} else {
		var m setup.Manifest
		if err := json.Unmarshal(mf.data, &m); err != nil {
			add("the firmware's %s: %v", ManifestName, err)
		} else if want := NewManifest(fwVersion); !reflect.DeepEqual(m, want) {
			add("the firmware's %s isn't travel-bar's at %s: %s", ManifestName, fwVersion, mf.data)
		}
	}
	for _, img := range Images {
		n := FirmwareDir + "/" + img.Name
		known[n] = true
		f, ok := files[n]
		if !ok {
			add("no firmware image %s", n)
			continue
		}
		if err := checkImage(img, f.data, fwVersion); err != nil {
			add("the firmware: %v", err)
		}
	}

	for _, n := range slices.Sorted(maps.Keys(files)) {
		if !known[n] {
			add("%s isn't one of the archive's files", n)
		}
	}
	return problems
}

// checkLibsshArchive checks libssh's source, at version, with how to relink
// the firmware against a changed libssh.
func checkLibsshArchive(b []byte, version string) error {
	files, err := readTarGz(b, LibsshRoot(version))
	if err != nil {
		return err
	}
	if f, ok := files[RelinkName]; !ok || len(bytes.TrimSpace(f.data)) == 0 {
		return fmt.Errorf("no %s: how to build the firmware again against a changed libssh (R4.4)", RelinkName)
	}
	src := map[string][]byte{}
	for n, f := range files {
		src[n] = f.data
	}
	got, err := CheckLibsshSource(src)
	if err != nil {
		return err
	}
	if got != version {
		return fmt.Errorf("it holds libssh %s, not %s", got, version)
	}
	return nil
}

// checkBottle checks Homebrew's bottle of version: llm-bar's keg, with
// llm-bar in its bin/, as brew bottle tars it. Homebrew itself is tried on a
// Mac at 13.4 and 13.5.
func checkBottle(b []byte, version string) error {
	keg := Keg(version)
	// The keg's files, by their paths below llm-bar/: <version>/bin/llm-bar.
	files, err := readTarGz(b, Project)
	if err != nil {
		return err
	}
	f, ok := files[version+"/"+HostPath]
	if !ok {
		return fmt.Errorf("no %s/%s: it isn't llm-bar's keg at %s", keg, HostPath, version)
	}
	if err := checkHost(f.data); err != nil {
		return fmt.Errorf("%s/%s %v", keg, HostPath, err)
	}
	return nil
}
