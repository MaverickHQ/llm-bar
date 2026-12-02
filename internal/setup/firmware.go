package setup

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"

	"github.com/MaverickHQ/llm-bar/device"
)

// The firmware for ESP Web Tools (phase 3's D45, R3.2; lane flash's 6.1 and
// 6.2). It's written to herdr-pager's design for bridge/internal/setup/
// firmware.go (design §What comes from herdr-pager), with product llm-bar:
// lane flash's session couldn't read herdr-pager, so nothing is copied.
//
// The page's firmware folder is either a release folder, the archive's
// share/llm-bar/firmware/ with its manifest.json (R13.1), or an ESP-IDF
// build directory, given with setup --firmware, whose flasher_args.json and
// project_description.json the page turns into the same manifest. Either
// way, the page serves ESP Web Tools two manifests, and only the images they
// name, beside them, at /firmware/<name>:
//   - /firmware/manifest.json, the Flash station's: a first install erases;
//   - /firmware/update.json, Manage's update: ESP Web Tools asks whether to
//     erase, and the page recommends Keep (R3.3, ADR 0016).
//
// GET /api/firmware gives the version and the folder, or why there's none.

// FirmwareProduct is the only firmware the page flashes: llm-bar's (R3.2).
const FirmwareProduct = "llm-bar"

// FirmwareChip is the only chip it flashes, as ESP Web Tools names it, and
// as ESP-IDF's target names it.
const (
	FirmwareChip   = "ESP32-S3"
	firmwareTarget = "esp32s3"
)

// The files that make a folder a release folder or a build directory.
const (
	manifestFile    = "manifest.json"
	flasherArgsFile = "flasher_args.json"
	projectFile     = "project_description.json"
	sdkconfigFile   = "config/sdkconfig.json"
)

// updateFile is Manage's update manifest, which the page serves beside
// manifest.json and no folder holds (D45, ADR 0016): the same manifest,
// with new_install_prompt_erase set, so ESP Web Tools asks whether to erase
// and the page recommends Keep. The Flash station's manifest.json never
// sets it, so a first install erases.
const updateFile = "update.json"

// Manifest is ESP Web Tools' manifest (10.4.0's format).
type Manifest struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// NewInstallPromptErase makes ESP Web Tools ask whether to erase. The
	// bar doesn't speak Improv, so ESP Web Tools sees every install as a
	// new one, and erases without asking unless this is set (ADR 0016).
	NewInstallPromptErase bool            `json:"new_install_prompt_erase,omitempty"`
	Builds                []ManifestBuild `json:"builds"`
}

// A ManifestBuild is the images for one chip.
type ManifestBuild struct {
	ChipFamily string         `json:"chipFamily"`
	Parts      []ManifestPart `json:"parts"`
}

// A ManifestPart is one image, its path relative to the manifest's, and
// where in flash it goes.
type ManifestPart struct {
	Path   string `json:"path"`
	Offset int64  `json:"offset"`
}

// Firmware is a firmware folder the page can serve: llm-bar for the
// ESP32-S3, at a version, with its images.
type Firmware struct {
	// Dir is the folder it's from.
	Dir string
	// Version is the firmware's, PROJECT_VER, as its hello's fw says it.
	Version string
	// Parts are its images in flash order, by offset.
	Parts []FirmwarePart
}

// A FirmwarePart is one image: the name the manifest gives it, where it
// goes in flash, and its file, relative to the folder.
type FirmwarePart struct {
	Name   string
	Offset int64
	File   string
}

// LoadFirmware reads the firmware folder dir: a release folder, with
// manifest.json, or an ESP-IDF build directory, with flasher_args.json and
// project_description.json. Its error says, in plain words, why there's no
// firmware to serve.
func LoadFirmware(dir string) (*Firmware, error) {
	if dir == "" {
		return nil, errors.New("no firmware folder: run llm-bar setup from the archive, or with --firmware <an ESP-IDF build directory>")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("the firmware folder %s: %w", dir, err)
	}
	defer root.Close()
	var fw *Firmware
	switch {
	case exists(root, manifestFile):
		fw, err = fromRelease(root)
	case exists(root, flasherArgsFile):
		fw, err = fromBuild(root)
	default:
		return nil, fmt.Errorf("%s has neither a %s nor an ESP-IDF build's %s", dir, manifestFile, flasherArgsFile)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", dir, err)
	}
	fw.Dir = dir
	for _, p := range fw.Parts {
		info, err := root.Stat(p.File)
		if err != nil {
			return nil, fmt.Errorf("%s: the image %s: %w", dir, p.File, err)
		}
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("%s: the image %s isn't a file", dir, p.File)
		}
	}
	return fw, nil
}

// fromBuild reads an ESP-IDF build directory: the images and their offsets
// from flasher_args.json, the project, its version and its target from
// project_description.json. Each image is named in the manifest by its base
// name, as the archive's firmware/ holds it (R13.1).
func fromBuild(root *os.Root) (*Firmware, error) {
	var project struct {
		Name    string `json:"project_name"`
		Version string `json:"project_version"`
		Target  string `json:"target"`
	}
	if err := readJSON(root, projectFile, &project); err != nil {
		return nil, err
	}
	var args struct {
		FlashFiles map[string]string `json:"flash_files"`
		Extra      struct {
			Chip string `json:"chip"`
		} `json:"extra_esptool_args"`
	}
	if err := readJSON(root, flasherArgsFile, &args); err != nil {
		return nil, err
	}
	if project.Name != FirmwareProduct {
		return nil, fmt.Errorf("it's a build of %q, not of %s", project.Name, FirmwareProduct)
	}
	if project.Target != firmwareTarget {
		return nil, fmt.Errorf("it's a build for %q, not for the %s", project.Target, FirmwareChip)
	}
	if chip := args.Extra.Chip; chip != "" && chip != firmwareTarget {
		return nil, fmt.Errorf("its %s flashes a %q, not the %s", flasherArgsFile, chip, FirmwareChip)
	}
	// llm-bar's own build options (device/main/Kconfig.projbuild), from the
	// sdkconfig.json idf.py writes for every build: a test build's fw is
	// PROJECT_VER+test (device/main/CMakeLists.txt), and a UI demo never
	// links to serve.
	var config struct {
		TestHooks *bool `json:"LLMBAR_TEST_HOOKS"`
		UIDemo    *bool `json:"LLMBAR_UI_DEMO"`
	}
	if err := readJSON(root, sdkconfigFile, &config); err != nil {
		return nil, fmt.Errorf("it can't say whether it's a test build: %w", err)
	}
	if config.TestHooks == nil || config.UIDemo == nil {
		return nil, fmt.Errorf("its %s has no LLMBAR_TEST_HOOKS or LLMBAR_UI_DEMO: it isn't a build of llm-bar's device/", sdkconfigFile)
	}
	if *config.UIDemo {
		return nil, errors.New("it's a build with LLMBAR_UI_DEMO, which draws fixtures and never links: build it without")
	}
	fw := &Firmware{Version: project.Version}
	if *config.TestHooks {
		fw.Version += "+test"
	}
	for at, file := range args.FlashFiles {
		offset, err := strconv.ParseInt(at, 0, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: the offset %q isn't a number", flasherArgsFile, at)
		}
		if !filepath.IsLocal(filepath.FromSlash(file)) {
			return nil, fmt.Errorf("%s: the image %q isn't in the build directory", flasherArgsFile, file)
		}
		fw.Parts = append(fw.Parts, FirmwarePart{Name: path.Base(file), Offset: offset, File: filepath.FromSlash(file)})
	}
	return fw, fw.check()
}

// fromRelease reads a release folder's manifest.json, as tools/dist writes
// it: one build, for the ESP32-S3, of llm-bar, whose images lie beside it.
func fromRelease(root *os.Root) (*Firmware, error) {
	var m Manifest
	if err := readJSON(root, manifestFile, &m); err != nil {
		return nil, err
	}
	if m.Name != FirmwareProduct {
		return nil, fmt.Errorf("its manifest is for %q, not for %s", m.Name, FirmwareProduct)
	}
	if len(m.Builds) != 1 || m.Builds[0].ChipFamily != FirmwareChip {
		var chips []string
		for _, b := range m.Builds {
			chips = append(chips, b.ChipFamily)
		}
		return nil, fmt.Errorf("its manifest's builds are for %q; want one, for the %s", chips, FirmwareChip)
	}
	fw := &Firmware{Version: m.Version}
	for _, p := range m.Builds[0].Parts {
		if p.Path != path.Base(p.Path) || p.Path == "." || p.Path == ".." || p.Path == "/" {
			return nil, fmt.Errorf("its manifest names %q, which isn't an image beside it", p.Path)
		}
		fw.Parts = append(fw.Parts, FirmwarePart{Name: p.Path, Offset: p.Offset, File: p.Path})
	}
	return fw, fw.check()
}

// check is what a firmware needs whatever its folder: a version the bar's
// hello can carry, and images, each with its own name and offset.
func (fw *Firmware) check() error {
	if len(fw.Version) < 1 || len(fw.Version) > 32 {
		return fmt.Errorf("the version %q isn't 1 to 32 bytes, as the bar's hello carries it", fw.Version)
	}
	if len(fw.Parts) == 0 {
		return errors.New("it names no images")
	}
	slices.SortFunc(fw.Parts, func(a, b FirmwarePart) int { return cmp.Compare(a.Offset, b.Offset) })
	for i, p := range fw.Parts {
		if p.Offset < 0 {
			return fmt.Errorf("%s is at %d, before the flash's start", p.Name, p.Offset)
		}
		if p.Name == manifestFile || p.Name == updateFile {
			return fmt.Errorf("an image is named %s, as a manifest is", p.Name)
		}
		if i > 0 && fw.Parts[i-1].Offset == p.Offset {
			return fmt.Errorf("two images are at %#x", p.Offset)
		}
		if slices.ContainsFunc(fw.Parts[:i], func(q FirmwarePart) bool { return q.Name == p.Name }) {
			return fmt.Errorf("two images are named %s", p.Name)
		}
	}
	return nil
}

// Manifest is fw's manifest for ESP Web Tools, its parts named as the
// images beside it.
func (fw *Firmware) Manifest() Manifest {
	b := ManifestBuild{ChipFamily: FirmwareChip}
	for _, p := range fw.Parts {
		b.Parts = append(b.Parts, ManifestPart{Path: p.Name, Offset: p.Offset})
	}
	return Manifest{Name: FirmwareProduct, Version: fw.Version, Builds: []ManifestBuild{b}}
}

// part is fw's image named name, if the manifest names it.
func (fw *Firmware) part(name string) (FirmwarePart, bool) {
	i := slices.IndexFunc(fw.Parts, func(p FirmwarePart) bool { return p.Name == name })
	if i < 0 {
		return FirmwarePart{}, false
	}
	return fw.Parts[i], true
}

// exists reports whether name is in root.
func exists(root *os.Root, name string) bool {
	_, err := root.Stat(name)
	return err == nil
}

// readJSON decodes root's file name into v.
func readJSON(root *os.Root, name string, v any) error {
	b, err := root.ReadFile(name)
	if err != nil {
		return fmt.Errorf("reading %s: %w", name, err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("reading %s: %w", name, err)
	}
	return nil
}

// firmware answers GET /api/firmware, as a FirmwareAnswer: the version the
// page flashes and the folder it's from, or, when it flashes none, why not,
// in words the page shows as they are (R3.2).
func (s *Server) firmware(w http.ResponseWriter, r *http.Request) {
	fw, err := LoadFirmware(s.cfg.Firmware)
	if err != nil {
		writeJSON(w, http.StatusOK, FirmwareAnswer{Problem: err.Error(), LLMBar: device.Version()})
		return
	}
	writeJSON(w, http.StatusOK, FirmwareAnswer{Version: fw.Version, From: fw.Dir, LLMBar: device.Version()})
}

// noFirmware is /firmware/'s answer when there's none to serve. It names no
// folder: these routes need the cookie alone (D53), so why there's none is
// /api/firmware's to say, behind the key.
const noFirmware = "no firmware to flash: the page's Flash station says why"

// firmwareFile answers GET /firmware/<file>: the manifest, and only the
// images it names. It's ESP Web Tools' to fetch, so it needs the cookie
// alone, as the page's own files do (D53). The folder is read on every
// request, so a build made while the page is open is the one it serves.
func (s *Server) firmwareFile(w http.ResponseWriter, r *http.Request) {
	fw, err := LoadFirmware(s.cfg.Firmware)
	if err != nil {
		http.Error(w, noFirmware, http.StatusNotFound)
		return
	}
	name := r.PathValue("file")
	if name == manifestFile || name == updateFile {
		m := fw.Manifest()
		m.NewInstallPromptErase = name == updateFile
		b, err := json.Marshal(m)
		if err != nil {
			http.Error(w, noFirmware, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(append(b, '\n'))
		return
	}
	p, ok := fw.part(name)
	if !ok {
		http.NotFound(w, r)
		return
	}
	root, err := os.OpenRoot(fw.Dir)
	if err != nil {
		http.Error(w, noFirmware, http.StatusNotFound)
		return
	}
	defer root.Close()
	f, err := root.Open(p.File)
	if err != nil {
		http.Error(w, noFirmware, http.StatusNotFound)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, p.Name, info.ModTime(), f)
}
