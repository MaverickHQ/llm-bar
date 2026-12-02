package repocheck

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// sshLink is the one firmware file that may include the SSH library's
// headers and check the target (R1.3).
const sshLink = "device/main/net/ssh_link.c"

// cSources calls fn with each C source or header under device/main, by its
// slash path from root. A tree without device/main has none.
func cSources(root string, fn func(rel string, data []byte)) error {
	dir := filepath.Join(root, "device", "main")
	if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return walk(dir, func(rel string, data []byte) error {
		if ext := path.Ext(rel); ext == ".c" || ext == ".h" {
			fn("device/main/"+rel, data)
		}
		return nil
	})
}

var (
	libsshInclude = regexp.MustCompile(`#\s*include\s*[<"]libssh/`)
	targetCheck   = regexp.MustCompile(`CONFIG_IDF_TARGET`)
)

// FirmwareTargets is R1.3's rule, the phase's gate G2 (TRACE.md): the
// firmware builds from one source tree for esp32s3 and the kit's emulator,
// so under device/main only net/ssh_link.c includes libssh's headers, and no
// other C file checks the target with CONFIG_IDF_TARGET.
func FirmwareTargets(root string) ([]Violation, error) {
	var vs []Violation
	err := cSources(root, func(rel string, data []byte) {
		if rel == sshLink {
			return
		}
		for _, m := range libsshInclude.FindAllIndex(data, -1) {
			vs = append(vs, Violation{rel, lineOf(data, m[0]), "includes libssh's headers, which only " + sshLink + " may"})
		}
		for _, m := range targetCheck.FindAllIndex(data, -1) {
			vs = append(vs, Violation{rel, lineOf(data, m[0]), "checks the target, which only " + sshLink + " may"})
		}
	})
	return vs, err
}

// serverCall is a call that only a network server makes: a TCP server
// listens and a UDP one binds (lwIP's names too), and ESP-IDF's HTTP server,
// libssh's server side and mDNS's service records are servers.
var serverCall = regexp.MustCompile(`\b(?:lwip_)?(?:listen|bind)\s*\(|\bssh_bind_\w+|\bhttpd_start\b|esp_http_server\.h|\bmdns_service_add\b`)

// DeviceServers is R9.7's rule: the device dials out and never runs a
// network server, so no firmware source makes a server's call. The board's
// own check is the checkpoint's K10.
func DeviceServers(root string) ([]Violation, error) {
	var vs []Violation
	err := cSources(root, func(rel string, data []byte) {
		for _, m := range serverCall.FindAllIndex(data, -1) {
			vs = append(vs, Violation{rel, lineOf(data, m[0]), "makes a server's call: " + strings.TrimSpace(string(data[m[0]:m[1]]))})
		}
	})
	return vs, err
}

// kitManifest is the firmware's component manifest, which pins the kit.
const kitManifest = "device/main/idf_component.yml"

// kitVersion is the kit's tag the firmware builds on (R1.1).
const kitVersion = "v0.2.2"

// kitURL is the kit's public git repository, which a clone of llm-bar
// builds from (phase 4's R5.1, D59).
const kitURL = "https://github.com/MaverickHQ/lcd349-kit.git"

// KitPin is R1.1's rule, the pin half of the phase's gate G1: the firmware
// reaches the board only through lcd349-kit, as a git dependency on the
// kit's public repository at v0.2.2 (phase 3's decision 13; phase 4's R5.1,
// R5.2), never a local file:// repository and never through override_path.
// The manifest's lcd349 entry is read by its indentation, as the component
// manager writes it.
func KitPin(root string) ([]Violation, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(kitManifest)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var vs []Violation
	entry, in, git, version := 0, false, false, false
	for i, line := range strings.Split(string(data), "\n") {
		text, _, _ := strings.Cut(line, "#")
		if strings.TrimSpace(text) == "" {
			continue
		}
		key, val, _ := strings.Cut(strings.TrimSpace(text), ":")
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		indent := len(line) - len(strings.TrimLeft(line, " "))
		if key == "override_path" {
			vs = append(vs, Violation{kitManifest, i + 1, "overrides a component's path: the kit is pinned by git and tag"})
		}
		switch {
		case indent == 2 && key == "lcd349":
			entry, in = i+1, true
		case indent <= 2:
			in = false
		case in && key == "git":
			if git = val == kitURL; !git {
				vs = append(vs, Violation{kitManifest, i + 1, "takes the kit from " + val + ", not its public repository " + kitURL})
			}
		case in && key == "version":
			if version = val == kitVersion; !version {
				vs = append(vs, Violation{kitManifest, i + 1, "pins the kit at " + val + ", not " + kitVersion})
			}
		}
	}
	switch {
	case entry == 0:
		vs = append(vs, Violation{kitManifest, 1, "has no lcd349 dependency"})
	case len(vs) == 0 && !(git && version):
		vs = append(vs, Violation{kitManifest, entry, "lcd349 lacks its git source or its version " + kitVersion})
	}
	return vs, nil
}
