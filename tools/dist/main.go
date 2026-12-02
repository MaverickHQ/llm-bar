// Command dist builds llm-bar's archive for a newcomer's Mac (phase 3's D50,
// R13.1–R13.4): everything travel-bar needs, with no Go, ESP-IDF, Node or
// checkout. make dist runs it from the module's root. It's adapted to D50
// from herdr-pager's tools/release/pack's job (the archive, no signing, no
// upload); lane flash's session couldn't read herdr-pager, so nothing is
// copied.
//
//	dist [-out dist] [-firmware <ESP-IDF build directory>] [-idf-export <export.sh>]
//
// It:
//  1. builds llm-bar for darwin/arm64 as the release workflow does (phase 4's
//     D62: no cgo, -trimpath, no VCS stamp or build ID), whose version is
//     device/CMakeLists.txt's PROJECT_VER, embedded at build time (llm-bar
//     --version says it);
//  2. builds the firmware with idf.py from device/, into build/dist-firmware
//     with its own sdkconfig from the defaults, unless -firmware names a build
//     directory; checks it's llm-bar's, for the ESP32-S3, at the same version
//     (R13.4), with no credential in it (tools/imagecheck, N6); and writes the
//     Flash station's manifest beside its images, as internal/setup serves it;
//  3. copies the app and its tested models, LICENSE, THIRD_PARTY.md and
//     licenses/;
//  4. writes <out>/llm-bar-<version>-darwin-arm64.tar.gz, and its sha256 in
//     shasum's form beside it.
//
// The archive's layout is R13.1's:
//
//	llm-bar-<version>-darwin-arm64/
//	  bin/llm-bar
//	  share/llm-bar/apps/travel-bar/llm-bar.toml, models.toml
//	  share/llm-bar/firmware/manifest.json, bootloader.bin, partition-table.bin, llm-bar.bin
//	  LICENSE  THIRD_PARTY.md  licenses/
//
// It never uploads anything, and nothing leaves the Mac. Its archive has the
// release's layout: tools/release/verify --archive-only checks it, and the
// release workflow's tools/release/pack writes the same from CI's builds.
package main

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/device"
	"github.com/MaverickHQ/llm-bar/internal/setup"
	"github.com/MaverickHQ/llm-bar/internal/share"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

// run is dist's whole job, for args, with its progress on stderr and the
// archive's name and sha256 on stdout. It exits 0 with the archive written,
// 1 when it couldn't build it, and 2 on a usage error.
func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("dist", flag.ContinueOnError)
	flags.SetOutput(stderr)
	out := flags.String("out", "dist", "the `folder` the archive and its sha256 are written to")
	firmware := flags.String("firmware", "", "an ESP-IDF build `directory` to take the firmware from, instead of building it with idf.py")
	idfExport := flags.String("idf-export", "", "ESP-IDF's `export.sh`, to build the firmware with idf.py when -firmware isn't given")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 || (*firmware == "" && *idfExport == "") {
		fmt.Fprintln(stderr, "usage: dist [-out <folder>] (-firmware <ESP-IDF build directory> | -idf-export <export.sh>)")
		return 2
	}
	root, err := moduleRoot()
	if err != nil {
		fmt.Fprintln(stderr, "dist:", err)
		return 1
	}
	archive, sum, err := build(root, *out, *firmware, *idfExport, stderr)
	if err != nil {
		fmt.Fprintln(stderr, "dist:", err)
		return 1
	}
	fmt.Fprintf(stdout, "%s\nsha256 %s\n", archive, sum)
	return 0
}

// build makes the archive of the module at root in out, with the firmware
// from the build directory firmware, or built with idf.py after sourcing
// idfExport, and gives its path and sha256.
func build(root, out, firmware, idfExport string, log io.Writer) (string, string, error) {
	version := device.Version()
	if version == "" {
		return "", "", errors.New("device/CMakeLists.txt sets no PROJECT_VER")
	}
	if firmware == "" {
		firmware = filepath.Join(root, "build", "dist-firmware")
		if err := buildFirmware(root, firmware, idfExport, log); err != nil {
			return "", "", err
		}
	}
	fw, err := setup.LoadFirmware(firmware)
	if err != nil {
		return "", "", fmt.Errorf("the firmware: %w", err)
	}
	if fw.Version == version+"+test" {
		return "", "", fmt.Errorf("the firmware in %s is a test build (%s, with LLMBAR_TEST_HOOKS): the archive takes a release build", firmware, fw.Version)
	}
	if fw.Version != version {
		return "", "", fmt.Errorf("the firmware in %s is %s, and llm-bar is %s: they must be one version (R13.4); rebuild the firmware", firmware, fw.Version, version)
	}
	if err := imageCheck(root, fw, log); err != nil {
		return "", "", err
	}

	name := "llm-bar-" + version + "-darwin-arm64"
	stage, err := os.MkdirTemp("", "llm-bar-dist-")
	if err != nil {
		return "", "", err
	}
	defer os.RemoveAll(stage)
	top := filepath.Join(stage, name)
	shareDir := filepath.Join(top, "share", "llm-bar")

	fmt.Fprintf(log, "dist: building llm-bar %s for darwin/arm64\n", version)
	if err := goBuild(root, filepath.Join(top, "bin", "llm-bar"), log); err != nil {
		return "", "", err
	}
	app := filepath.Join(root, "apps", "travel-bar")
	for _, f := range []struct{ from, to string }{
		{filepath.Join(app, "llm-bar.toml"), share.App(shareDir)},
		{filepath.Join(app, "models.toml"), share.Models(shareDir)},
		{filepath.Join(root, "LICENSE"), filepath.Join(top, "LICENSE")},
		{filepath.Join(root, "THIRD_PARTY.md"), filepath.Join(top, "THIRD_PARTY.md")},
	} {
		if err := copyFile(f.from, f.to, 0o644); err != nil {
			return "", "", err
		}
	}
	if err := copyTree(filepath.Join(root, "licenses"), filepath.Join(top, "licenses")); err != nil {
		return "", "", err
	}
	if err := writeFirmware(fw, share.Firmware(shareDir)); err != nil {
		return "", "", err
	}

	if err := os.MkdirAll(out, 0o755); err != nil {
		return "", "", err
	}
	archive := filepath.Join(out, name+".tar.gz")
	sum, err := writeArchive(stage, name, archive)
	if err != nil {
		return "", "", err
	}
	line := sum + "  " + filepath.Base(archive) + "\n"
	if err := os.WriteFile(archive+".sha256", []byte(line), 0o644); err != nil {
		return "", "", err
	}
	return archive, sum, nil
}

// moduleRoot is the working folder, which must be llm-bar's module root, as
// make runs dist from it.
func moduleRoot() (string, error) {
	root, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for _, f := range []string{"go.mod", filepath.Join("device", "CMakeLists.txt"), filepath.Join("apps", "travel-bar", "llm-bar.toml")} {
		if _, err := os.Stat(filepath.Join(root, f)); err != nil {
			return "", fmt.Errorf("run dist from llm-bar's root, with make dist: %w", err)
		}
	}
	return root, nil
}

// buildFirmware builds the board's firmware from root's device/ with idf.py,
// after sourcing ESP-IDF's export.sh, into dir, with its own sdkconfig there
// from device/'s defaults, so no local sdkconfig nor test build gets into the
// archive. dir is dist's own, and it's emptied first: ESP-IDF keeps an
// existing sdkconfig's values over changed defaults, so only a clean build
// is the defaults' (lane flash's review). The paths go to the shell as its
// arguments, never in its script.
func buildFirmware(root, dir, export string, log io.Writer) error {
	if export == "" {
		return errors.New("no firmware build directory and no ESP-IDF export.sh to build one with")
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("emptying %s for a clean build: %w", dir, err)
	}
	fmt.Fprintf(log, "dist: building the firmware with idf.py into %s, from device/'s defaults\n", dir)
	const script = `. "$1" >/dev/null && exec idf.py -C "$2" -B "$3" -D SDKCONFIG="$3/sdkconfig" -D IDF_TARGET=esp32s3 build`
	cmd := exec.Command("/bin/sh", "-c", script, "sh", export, filepath.Join(root, "device"), dir)
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building the firmware with idf.py: %w", err)
	}
	return nil
}

// imageCheck runs tools/imagecheck over fw's images, against travel-bar's
// partition table: no credential may be on the device (N6, make
// image-check), and the archive is what a newcomer flashes.
func imageCheck(root string, fw *setup.Firmware, log io.Writer) error {
	args := []string{"run", "./tools/imagecheck", "-partitions", filepath.Join(root, "device", "partitions.csv")}
	for _, p := range fw.Parts {
		args = append(args, filepath.Join(fw.Dir, p.File))
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("the firmware's images failed tools/imagecheck: %w", err)
	}
	return nil
}

// hostEnv and hostFlags are how llm-bar is built for darwin/arm64, here and
// in the release workflow's host job (.github/workflows/release.yml; phase
// 4's D62, R7.2): no cgo, no path of the machine (-trimpath), no VCS stamp,
// no build ID, no symbol table or DWARF, so one commit gives one binary on
// the Mac and in CI. There's no -X: llm-bar's version is embedded from
// device/CMakeLists.txt (device.Version). TestDistAndReleaseBuildAlike
// checks the two places agree.
var (
	hostEnv   = map[string]string{"CGO_ENABLED": "0", "GOOS": "darwin", "GOARCH": "arm64"}
	hostFlags = []string{"-trimpath", "-buildvcs=false", "-ldflags", "-buildid= -s -w"}
)

// goBuild builds llm-bar for darwin/arm64 to bin, as the release workflow
// does (hostEnv, hostFlags).
func goBuild(root, bin string, log io.Writer) error {
	cmd := exec.Command("go", slices.Concat([]string{"build"}, hostFlags, []string{"-o", bin, "./cmd/llm-bar"})...)
	cmd.Dir = root
	cmd.Env = os.Environ()
	for _, k := range slices.Sorted(maps.Keys(hostEnv)) {
		cmd.Env = append(cmd.Env, k+"="+hostEnv[k])
	}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building llm-bar: %w", err)
	}
	return nil
}

// writeFirmware writes fw's images into dir by the names its manifest gives
// them, and the Flash station's manifest.json beside them. The page serves
// Manage's update manifest from it (internal/setup).
func writeFirmware(fw *setup.Firmware, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	src, err := os.OpenRoot(fw.Dir)
	if err != nil {
		return err
	}
	defer src.Close()
	for _, p := range fw.Parts {
		in, err := src.Open(p.File)
		if err != nil {
			return err
		}
		err = writeFrom(in, filepath.Join(dir, p.Name), 0o644)
		in.Close()
		if err != nil {
			return err
		}
	}
	b, err := json.MarshalIndent(fw.Manifest(), "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "manifest.json"), append(b, '\n'), 0o644)
}

// copyFile copies from to to, making to's folder, with mode.
func copyFile(from, to string, mode fs.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	return writeFrom(in, to, mode)
}

// writeFrom writes r's bytes to the file to, making its folder, with mode.
func writeFrom(r io.Reader, to string, mode fs.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, r); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// copyTree copies from's regular files into to, keeping their places,
// without hidden ones, such as Finder's .DS_Store: they're not the folder's
// to ship.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		switch {
		case path != from && strings.HasPrefix(d.Name(), ".") && d.IsDir():
			return filepath.SkipDir
		case strings.HasPrefix(d.Name(), ".") && path != from:
			return nil
		case d.IsDir():
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		case d.Type().IsRegular():
			return copyFile(path, filepath.Join(to, rel), 0o644)
		default:
			return fmt.Errorf("%s isn't a file or a folder", path)
		}
	})
}

// writeArchive writes stage's folder name as a gzipped tar to archive, with
// every entry under name/, folders and bin/llm-bar at 0755 and the rest at
// 0644, owned by nobody in particular, in a stable order. It writes beside
// archive, then renames, and gives the archive's sha256.
func writeArchive(stage, name, archive string) (string, error) {
	tmp, err := os.CreateTemp(filepath.Dir(archive), ".dist-*.tar.gz")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name())
	sum := sha256.New()
	gz := gzip.NewWriter(io.MultiWriter(tmp, sum))
	tw := tar.NewWriter(gz)
	now := time.Now().Truncate(time.Second)
	var paths []string
	err = filepath.WalkDir(filepath.Join(stage, name), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		paths = append(paths, path)
		return nil
	})
	if err != nil {
		tmp.Close()
		return "", err
	}
	slices.Sort(paths)
	for _, path := range paths {
		if err := addEntry(tw, stage, path, now); err != nil {
			tmp.Close()
			return "", err
		}
	}
	if err := tw.Close(); err != nil {
		tmp.Close()
		return "", err
	}
	if err := gz.Close(); err != nil {
		tmp.Close()
		return "", err
	}
	// A download, for anyone to read: CreateTemp made it 0600.
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), archive); err != nil {
		return "", err
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

// addEntry writes stage's file or folder path to tw, named by its place in
// stage.
func addEntry(tw *tar.Writer, stage, path string, at time.Time) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(stage, path)
	if err != nil {
		return err
	}
	hdr := &tar.Header{Name: filepath.ToSlash(rel), ModTime: at, Format: tar.FormatPAX}
	switch {
	case info.IsDir():
		hdr.Typeflag, hdr.Name, hdr.Mode = tar.TypeDir, hdr.Name+"/", 0o755
	case info.Mode().IsRegular():
		hdr.Typeflag, hdr.Size, hdr.Mode = tar.TypeReg, info.Size(), 0o644
		if filepath.Base(filepath.Dir(path)) == "bin" {
			hdr.Mode = 0o755
		}
	default:
		return fmt.Errorf("%s isn't a file or a folder", path)
	}
	if err := tw.WriteHeader(hdr); err != nil {
		return err
	}
	if hdr.Typeflag != tar.TypeReg {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = io.Copy(tw, f)
	return err
}
