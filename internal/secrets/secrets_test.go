package secrets_test

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/internal/secrets"
)

// app is the example app, whose config names its keys' places (D40).
const app = "../../apps/travel-bar/llm-bar.toml"

// load loads the secrets file at path with the config's own loader, as
// serve does, and fails the test on any problem with the file: a test never
// reads the file's bytes for layout (phase 3's rule).
func load(t *testing.T, path string) config.Secrets {
	t.Helper()
	a, problems := config.Load(app, "", path)
	for _, p := range problems {
		if p.File == path {
			t.Fatalf("the secrets file: %s", p.What)
		}
	}
	return a.Secrets
}

// plant writes a secrets file at path holding s, at mode 0600, through the
// writer, entry by entry.
func plant(t *testing.T, path string, s map[string]map[string]string) {
	t.Helper()
	for table, keys := range s {
		for name, value := range keys {
			if err := secrets.Set(path, secrets.Place{Table: table, Name: name}, value); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// TestSecretsWriterKeepsTheRest (S3-2): setting one key keeps every other
// entry of the file, in its own table and in others, as the config's
// loader reads them back (R6.3).
func TestSecretsWriterKeepsTheRest(t *testing.T) {
	path := secrets.Path(t.TempDir())
	before := map[string]map[string]string{
		"tfl":     {"app_key": "tfl-" + "PLANTED-4"},
		"llm":     {"anthropic_api_key": "sk-ant-" + "PLANTED-5", "minimax_api_key": "mm-" + "PLANTED-6"},
		"weather": {"token": "wx-PLANTED-7"},
	}
	plant(t, path, before)
	if got := load(t, path); !equal(got, before) {
		t.Fatalf("after planting, the loader reads %d tables; want %d, each entry kept", len(got), len(before))
	}

	if err := secrets.Set(path, secrets.Place{Table: "llm", Name: "anthropic_api_key"}, "sk-ant-"+"PLANTED-8"); err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]string{
		"tfl":     {"app_key": "tfl-" + "PLANTED-4"},
		"llm":     {"anthropic_api_key": "sk-ant-" + "PLANTED-8", "minimax_api_key": "mm-" + "PLANTED-6"},
		"weather": {"token": "wx-PLANTED-7"},
	}
	got := load(t, path)
	for table, keys := range want {
		for name := range keys {
			if got[table][name] != keys[name] {
				t.Errorf("[%s] %s isn't as it should be after setting [llm] anthropic_api_key", table, name)
			}
		}
	}
	if !equal(got, want) {
		t.Errorf("the loader reads entries that weren't set")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the secrets file's mode is %04o; want 0600", mode)
	}
	if dir, err := os.Stat(filepath.Dir(path)); err != nil || dir.Mode().Perm() != 0o700 {
		t.Errorf("llm-bar's folder: %v, mode %v; want 0700", err, dir.Mode().Perm())
	}
}

// TestSecretsWriterSerialisesWriters (S3-2; 3.5's review, finding 1):
// writers at once, as the page's two keys saved a moment apart or the
// terminal and the page together, each keep the others' keys: none is
// lost to another's read and rename (R6.3).
func TestSecretsWriterSerialisesWriters(t *testing.T) {
	path := secrets.Path(t.TempDir())
	const n = 24
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := secrets.Set(path, secrets.Place{Table: "llm", Name: fmt.Sprintf("key_%02d", i)}, fmt.Sprintf("PLANTED-%02d", i)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	got := load(t, path)
	for i := range n {
		if name := fmt.Sprintf("key_%02d", i); got["llm"][name] != fmt.Sprintf("PLANTED-%02d", i) {
			t.Errorf("[llm] %s was lost to another writer", name)
		}
	}
}

// TestSecretsWriterRefusesBadKeys (S3-2; 3.5's review, findings 2 and 12):
// an empty key, one holding a control character or bytes that aren't
// UTF-8, which TOML can't hold, or one over 4 KB, is refused with
// ErrBadKey, quoting none of it, and the file keeps loading whole.
func TestSecretsWriterRefusesBadKeys(t *testing.T) {
	path := secrets.Path(t.TempDir())
	plant(t, path, map[string]map[string]string{"tfl": {"app_key": "tfl-" + "PLANTED-41"}})
	for what, value := range map[string]string{
		"empty":         "  \n",
		"a tab":         "tfl-" + "PLANTED\t42",
		"a line break":  "tfl-" + "PLANTED-43\nmore",
		"not UTF-8":     "tfl-" + "PLANTED-\xff\xfe44",
		"over 4 KB":     "tfl-" + "PLANTED-45" + strings.Repeat("x", 4096),
		"an escape":     "tfl-" + "PLANTED-\x1b[2J46",
		"a NUL":         "tfl-" + "PLANTED-\x0047",
		"a DEL":         "tfl-" + "PLANTED-\x7f48",
		"a C1 control":  "tfl-" + "PLANTED-\u008549",
		"only a CR end": "\r",
	} {
		err := secrets.Set(path, secrets.TfL, value)
		if !errors.Is(err, secrets.ErrBadKey) {
			t.Errorf("%s: %v; want ErrBadKey", what, err)
		}
		if err != nil && strings.Contains(err.Error(), "PLANTED") {
			t.Errorf("%s: the error %q quotes the key", what, err)
		}
	}
	if got := load(t, path)["tfl"]["app_key"]; got != "tfl-"+"PLANTED-41" {
		t.Errorf("after the refusals, [tfl] app_key isn't the key set before them")
	}
}

// TestSecretsWriterRefusesWhatItCantKeep (S3-2; 3.5's review, findings 10
// and 12): a secrets file that isn't TOML, or a symlink at its place, is
// refused, the error quoting nothing of the file, and the file and the
// link are left as they were.
func TestSecretsWriterRefusesWhatItCantKeep(t *testing.T) {
	path := secrets.Path(t.TempDir())
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	broken := "app_key = \"tfl-" + "PLANTED-50\"\n[tfl\n"
	if err := os.WriteFile(path, []byte(broken), 0o600); err != nil {
		t.Fatal(err)
	}
	err := secrets.Set(path, secrets.TfL, "tfl-"+"PLANTED-51")
	if err == nil || strings.Contains(err.Error(), "PLANTED") || !strings.Contains(err.Error(), path) {
		t.Errorf("Set on a file that isn't TOML: %v; want an error naming the file and quoting none of it", err)
	}
	if b, _ := os.ReadFile(path); string(b) != broken {
		t.Errorf("Set changed a file it couldn't read")
	}

	target := filepath.Join(t.TempDir(), "elsewhere.toml")
	plant(t, target, map[string]map[string]string{"tfl": {"app_key": "tfl-" + "PLANTED-52"}})
	link := secrets.Path(t.TempDir())
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := secrets.Set(link, secrets.TfL, "tfl-"+"PLANTED-53"); err == nil || !strings.Contains(err.Error(), "link") {
		t.Errorf("Set on a symlink: %v; want it refused, saying it's a link", err)
	}
	if info, err := os.Lstat(link); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the symlink was replaced: %v", err)
	}
	if got := load(t, target)["tfl"]["app_key"]; got != "tfl-"+"PLANTED-52" {
		t.Errorf("the link's target changed")
	}
}

// TestSecretsWriterMendsTheMode (S3-2; 3.5's review, finding 12): a
// secrets file at 0644, which the loader refuses, is written at 0600 with
// its entries kept, so the loader takes it again.
func TestSecretsWriterMendsTheMode(t *testing.T) {
	path := secrets.Path(t.TempDir())
	plant(t, path, map[string]map[string]string{"llm": {"anthropic_api_key": "sk-ant-" + "PLANTED-54"}})
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := secrets.Set(path, secrets.TfL, "tfl-"+"PLANTED-55"); err != nil {
		t.Fatal(err)
	}
	got := load(t, path)
	if got["llm"]["anthropic_api_key"] != "sk-ant-"+"PLANTED-54" || got["tfl"]["app_key"] != "tfl-"+"PLANTED-55" {
		t.Errorf("after mending the mode, the loader doesn't read both keys")
	}
}

// TestSecretsWriterClearsLeftovers (S3-2; 3.5's review, finding 3): a temp
// file a write left when its process was killed between making it and the
// rename, which holds every key, is gone after the next write.
func TestSecretsWriterClearsLeftovers(t *testing.T) {
	path := secrets.Path(t.TempDir())
	plant(t, path, map[string]map[string]string{"tfl": {"app_key": "tfl-" + "PLANTED-56"}})
	left := filepath.Join(filepath.Dir(path), ".secrets-123456.tmp")
	if err := os.WriteFile(left, []byte("[tfl]\napp_key = \"tfl-"+"PLANTED-57\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(path), "devices.toml")
	if err := os.WriteFile(other, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := secrets.Set(path, secrets.TfL, "tfl-"+"PLANTED-58"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(left); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the leftover temp file is still there (%v)", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("the write removed another file of llm-bar's folder: %v", err)
	}
}

// equal is whether a and b hold the same entries.
func equal(a config.Secrets, b map[string]map[string]string) bool {
	return maps.EqualFunc(map[string]map[string]string(a), b, maps.Equal)
}
