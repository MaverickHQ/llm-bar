package measure

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// A Network is a Wi-Fi network the board joins for the checks. Neither field
// is ever printed: the harness masks both in everything it logs.
type Network struct{ SSID, Pass string }

// wifiPath is LLMBAR_TEST_WIFI, or ~/.config/herdr-pager/test-wifi.toml, the
// file the kit's boardtest reads (lcd349-kit tools/boardtest). Never
// ~/.config/llm-bar/: that's the owner's.
func wifiPath() string {
	if p := os.Getenv("LLMBAR_TEST_WIFI"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "herdr-pager", "test-wifi.toml")
}

// Wifi reads the file's [[network]] tables, in order, refusing it unless
// it's a regular file of mode 0600. Its errors never quote the file.
func Wifi(t testing.TB) []Network {
	t.Helper()
	nets, err := readWifi(wifiPath())
	if err != nil {
		t.Fatal(err)
	}
	if len(nets) == 0 {
		t.Fatalf("%s has no [[network]] with an ssid", wifiPath())
	}
	return nets
}

// readWifiIfAny is Wifi for masking: nothing if the file can't be read.
func readWifiIfAny() []Network {
	nets, _ := readWifi(wifiPath())
	return nets
}

func readWifi(path string) ([]Network, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("the Wi-Fi file: %w", err)
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0o600 {
		return nil, errors.New("the Wi-Fi file " + path + " must be a regular file of mode 0600")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("the Wi-Fi file: %w", err)
	}
	var nets []Network
	in := false
	for i, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case line == "[[network]]":
			nets, in = append(nets, Network{}), true
		case strings.HasPrefix(line, "["):
			in = false
		case in:
			key, val, ok := strings.Cut(line, "=")
			if !ok {
				return nil, fmt.Errorf("the Wi-Fi file, line %d: not key = value", i+1)
			}
			s, err := tomlString(strings.TrimSpace(val))
			if err != nil {
				return nil, fmt.Errorf("the Wi-Fi file, line %d: %v", i+1, err)
			}
			switch strings.TrimSpace(key) {
			case "ssid":
				nets[len(nets)-1].SSID = s
			case "password":
				nets[len(nets)-1].Pass = s
			}
		}
	}
	var out []Network
	for _, n := range nets {
		if n.SSID != "" {
			out = append(out, n)
		}
	}
	return out, nil
}

// tomlString decodes a basic ("...") or literal ('...') TOML string.
func tomlString(v string) (string, error) {
	switch {
	case len(v) >= 2 && v[0] == '\'' && v[len(v)-1] == '\'':
		return v[1 : len(v)-1], nil
	case len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"':
		s, err := strconv.Unquote(v)
		if err != nil {
			return "", errors.New("a string the reader can't decode")
		}
		return s, nil
	}
	return "", errors.New("not a quoted string")
}

// secrets is the networks' names and passwords, longest first, so no piece
// of a longer one is left after a shorter one is masked.
func secrets(nets []Network) []string {
	var s []string
	for _, n := range nets {
		s = append(s, n.SSID, n.Pass)
	}
	slices.SortFunc(s, func(a, b string) int { return len(b) - len(a) })
	return s
}

// mask replaces each secret of 3 bytes or more in text with [network].
func mask(text string, secret []string) string {
	for _, s := range secret {
		if len(s) >= 3 {
			text = strings.ReplaceAll(text, s, "[network]")
		}
	}
	return text
}

// TestMask needs no board: the longer secret goes first, so no piece of it is
// left, and secrets under 3 bytes aren't masked.
func TestMask(t *testing.T) {
	nets := []Network{{"Home", "Home-password"}, {"ab", "xy"}}
	if got, want := mask("joined Home with Home-password; ab xy", secrets(nets)), "joined [network] with [network]; ab xy"; got != want {
		t.Errorf("mask = %q, want %q", got, want)
	}
}

// TestReadWifi needs no board: the file's networks in order; a file that
// isn't 0600, or is a symlink, is refused, and errors never quote it.
func TestReadWifi(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test-wifi.toml")
	data := "# a comment\n[[network]]\nssid = \"Home-2G\"\npassword = 'pa\"ss'\n\n[other]\nssid = \"not a network\"\n\n[[network]]\nssid = \"Phone\"\npassword = \"\"\n"
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	nets, err := readWifi(path)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Network{{"Home-2G", `pa"ss`}, {"Phone", ""}}; !slices.Equal(nets, want) {
		t.Errorf("readWifi = %q, want %q", nets, want)
	}
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readWifi(path); err == nil || strings.Contains(err.Error(), "Home-2G") {
		t.Errorf("mode 0644: err %v, want a refusal that doesn't quote the file", err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link.toml")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readWifi(link); err == nil {
		t.Error("a symlink was read")
	}
}
