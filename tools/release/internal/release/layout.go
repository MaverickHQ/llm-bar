// Package release is a published version's files (phase 4's R7.3, D61 and
// D62): what a release holds, the packer that makes it, and the checker that
// checks it. It's adapted from herdr-pager's tools/release (this spec's
// reference/ folder) into llm-bar's root module, for llm-bar's archive, the
// one make dist writes (phase 3's R13.1).
//
// A release is exactly these files:
//
//	llm-bar-<version>-darwin-arm64.tar.gz   the archive, below
//	libssh-<libssh version>-source.tar.gz   the david-cermak/libssh component as the component
//	                                        manager fetched it: libssh's source, its ESP-IDF port
//	                                        and their build files (LGPL-2.1, D61)
//	THIRD_PARTY.md                          the third-party notices
//	SHA256SUMS                              sha256sum's lines for the other three, sorted by name
//
// The release workflow's bottle job adds Homebrew's bottle, and its line in
// SHA256SUMS (D62).
//
// The archive holds one folder, llm-bar-<version>-darwin-arm64/, laid out as
// an install prefix, so the formula installs bin/ and share/ as they are, and
// llm-bar finds its share folder at ../share/llm-bar from its own executable
// (internal/share):
//
//	LICENSE                                 llm-bar's licence (Apache-2.0)
//	THIRD_PARTY.md                          the third-party notices
//	licenses/                               the third-party licence texts (the repository's licenses/)
//	bin/llm-bar                             llm-bar, macOS arm64
//	share/llm-bar/apps/travel-bar/
//	    llm-bar.toml, models.toml           the app and its tested models
//	share/llm-bar/firmware/
//	    manifest.json                       ESP Web Tools' manifest, as internal/setup reads it
//	    bootloader.bin                      at 0x0
//	    partition-table.bin                 at 0x8000
//	    llm-bar.bin                         at 0x10000, the app
package release

import (
	"fmt"
	"regexp"

	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// Project is the product's name: the archive's, the binary's and the
// firmware project's (device/CMakeLists.txt's project()).
const Project = "llm-bar"

// Paths inside the archive's folder.
const (
	HostPath    = "bin/llm-bar"
	ShareDir    = "share/llm-bar"
	AppDir      = ShareDir + "/apps/travel-bar"
	FirmwareDir = ShareDir + "/firmware"
	LicensesDir = "licenses"
)

// ManifestName is ESP Web Tools' manifest, beside the firmware's images.
const ManifestName = "manifest.json"

// AppFiles are the app's files, in the repository's apps/travel-bar/ and the
// archive's AppDir.
var AppFiles = []string{"llm-bar.toml", "models.toml"}

// Where the packer takes the app and the licence texts from, in the
// repository.
const (
	AppSource      = "apps/travel-bar"
	LicensesSource = "licenses"
)

// The release's other files.
const (
	ThirdParty = "THIRD_PARTY.md"
	SumsName   = "SHA256SUMS"
)

// Root is the archive's one top-level folder for version.
func Root(version string) string { return Project + "-" + version + "-darwin-arm64" }

// ArchiveName is the archive's file name for version.
func ArchiveName(version string) string { return Root(version) + ".tar.gz" }

// BottleName is the file name of Homebrew's bottle of version, as the
// release carries it: brew bottle --json's filename, with one dash, which is
// the name brew install downloads from the bottle's root_url (D62).
func BottleName(version string) string {
	return Project + "-" + version + ".arm64_sequoia.bottle.tar.gz"
}

// Keg is the bottle's one top-level folder for version: llm-bar's keg, as
// brew bottle tars it from the Cellar.
func Keg(version string) string { return Project + "/" + version }

// LibsshSourceName is the file name of libssh's source at version.
func LibsshSourceName(version string) string { return "libssh-" + version + "-source.tar.gz" }

// LibsshRoot is the one top-level folder of libssh's source at version.
func LibsshRoot(version string) string { return "libssh-" + version }

// Image is one of the images the bar is flashed with.
type Image struct {
	Role   string // its key in ESP-IDF's flasher_args.json
	Name   string // its name in the archive and the manifest
	Offset int64
}

// Images is the bar's flash layout, travel-bar's partition table
// (device/partitions.csv: one factory app at 0x10000): exactly these three,
// no more. A build with another layout is refused, not packed with a
// manifest that would flash it wrong.
var Images = []Image{
	{Role: "bootloader", Name: "bootloader.bin", Offset: 0x0},
	{Role: "partition-table", Name: "partition-table.bin", Offset: 0x8000},
	{Role: "app", Name: "llm-bar.bin", Offset: 0x10000},
}

// NewManifest is the firmware's manifest at version, its release part, as
// internal/setup writes it for travel-bar's flash layout: the Flash
// station's, which never sets new_install_prompt_erase.
func NewManifest(version string) setup.Manifest {
	b := setup.ManifestBuild{ChipFamily: setup.FirmwareChip}
	for _, img := range Images {
		b.Parts = append(b.Parts, setup.ManifestPart{Path: img.Name, Offset: img.Offset})
	}
	return setup.Manifest{Name: setup.FirmwareProduct, Version: version, Builds: []setup.ManifestBuild{b}}
}

// versionRE is a release's version: x.y.z, or a release candidate,
// x.y.z-rc.n (R7.1's tags, without their v). Its release part is x.y.z.
var versionRE = regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+)(-rc\.[0-9]+)?$`)

// CheckVersion refuses a version that isn't a release's.
func CheckVersion(v string) error {
	if !versionRE.MatchString(v) {
		return fmt.Errorf("version %q: want x.y.z or x.y.z-rc.n, as a release's tag without its v", v)
	}
	return nil
}

// ReleasePart is version's x.y.z: the firmware's own version, PROJECT_VER,
// which can't carry a release candidate's suffix (D72). It's version itself
// if version isn't a release's.
func ReleasePart(version string) string {
	if m := versionRE.FindStringSubmatch(version); m != nil {
		return m[1]
	}
	return version
}
