package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/MaverickHQ/llm-bar/core/config"
)

// keyApp is the example app, whose config names its keys' places (D40).
const keyApp = "../../apps/travel-bar/llm-bar.toml"

// keySecretsOf is the secrets file under home (D14).
func keySecretsOf(home string) string { return filepath.Join(configDirOf(home), "secrets.toml") }

// keyLoadSecrets loads home's secrets file with the config's own loader, as
// serve does, and fails the test on any problem with the file: a test never
// reads the file's bytes for layout (phase 3's rule).
func keyLoadSecrets(t *testing.T, home string) config.Secrets {
	t.Helper()
	path := keySecretsOf(home)
	a, problems := config.Load(keyApp, "", path, config.WithRegistry(registry()))
	for _, p := range problems {
		if p.File == path {
			t.Fatalf("the secrets file: %s", p.What)
		}
	}
	return a.Secrets
}

// keyNoLeak fails the test if any of outs holds the planted key, or the part
// of it that marks it as planted (N7).
func keyNoLeak(t *testing.T, planted string, outs map[string]string) {
	t.Helper()
	for what, out := range outs {
		for _, part := range []string{planted, "PLANTED"} {
			if strings.Contains(out, part) {
				t.Errorf("%s holds %q:\n%s", what, part, out)
			}
		}
	}
}

// TestKeySetFromStdin (S3-2, S1-1) sets TfL's key from stdin on a temp
// HOME: the config's loader reads it at [tfl] app_key (0.1's record, D40),
// the file is 0600, and stdout says "set" and nothing else of the key. The
// key as an argument is refused, and nothing is written (R6.3, R6.7).
func TestKeySetFromStdin(t *testing.T) {
	const planted = "tfl-PLANTED-1"
	home := newHome(t)
	stdout, stderr, code := llmBarIn(t, planted+"\n", "key", "set", "tfl")
	if code != 0 {
		t.Fatalf("key set tfl: exit %d, stdout %q, stderr %q; want 0", code, stdout, stderr)
	}
	if got := keyLoadSecrets(t, home)["tfl"]["app_key"]; got != planted {
		t.Errorf("the loader's [tfl] app_key is %d characters; want the planted key", len(got))
	}
	info, err := os.Stat(keySecretsOf(home))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the secrets file's mode is %04o; want 0600", mode)
	}
	if !strings.Contains(stdout, "set") {
		t.Errorf("stdout %q doesn't say set", stdout)
	}
	keyNoLeak(t, planted, map[string]string{"stdout": stdout, "stderr": stderr})

	home = newHome(t)
	stdout, stderr, code = llmBarIn(t, "", "key", "set", "tfl", planted)
	if code == 0 {
		t.Errorf("key set tfl <key>: exit 0; want the argument refused")
	}
	if _, err := os.Stat(keySecretsOf(home)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("key set tfl <key> left a secrets file (%v); want none", err)
	}
	keyNoLeak(t, planted, map[string]string{"stdout": stdout, "stderr": stderr})
}

// TestSecretsWriterIsAtomic (S3-2): with the secrets file's folder made
// read-only, key set fails with an error that names the folder, and the
// old file still loads whole, with nothing new beside it: no temp file and
// no .bak (R6.3).
func TestSecretsWriterIsAtomic(t *testing.T) {
	home := newHome(t)
	if _, stderr, code := llmBarIn(t, "tfl-PLANTED-9\n", "key", "set", "tfl"); code != 0 {
		t.Fatalf("key set tfl: exit %d, stderr %q", code, stderr)
	}
	dir := configDirOf(home)
	before, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })

	stdout, stderr, code := llmBarIn(t, "tfl-PLANTED-10\n", "key", "set", "tfl")
	if code == 0 {
		t.Errorf("key set in a read-only folder: exit 0, stdout %q; want it to fail", stdout)
	}
	if !strings.Contains(stderr, dir) {
		t.Errorf("key set's error %q doesn't name the folder %s", stderr, dir)
	}
	keyNoLeak(t, "tfl-PLANTED-10", map[string]string{"stdout": stdout, "stderr": stderr})
	keyNoLeak(t, "tfl-PLANTED-9", map[string]string{"stdout": stdout, "stderr": stderr})

	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := keyLoadSecrets(t, home)["tfl"]["app_key"]; got != "tfl-PLANTED-9" {
		t.Errorf("after the failed set, the loader's [tfl] app_key is %d characters; want the old key, whole", len(got))
	}
	after, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if keyDirNames(after) != keyDirNames(before) {
		t.Errorf("llm-bar's folder holds %s after the failed set; want %s, as before", keyDirNames(after), keyDirNames(before))
	}
}

// TestKeyListAndRemove (S3-2, S1-1): with the example app, key list shows
// each key it uses, TfL's and each provider's, set or not, and where it's
// kept, at the places D40 gives (claude's [llm] anthropic_api_key, from the
// app's key = "secret:anthropic_api_key"); key rm removes one and keeps the
// rest (R6.6, R6.7).
func TestKeyListAndRemove(t *testing.T) {
	home := newHome(t)
	planted := map[string]string{"tfl": "tfl-PLANTED-11", "claude": "sk-ant-PLANTED-12"}
	for _, name := range []string{"tfl", "claude"} {
		if _, stderr, code := llmBarIn(t, planted[name]+"\n", "key", "set", "-c", keyApp, name); code != 0 {
			t.Fatalf("key set %s: exit %d, stderr %q", name, code, stderr)
		}
	}
	if got := keyLoadSecrets(t, home); got["tfl"]["app_key"] != planted["tfl"] || got["llm"]["anthropic_api_key"] != planted["claude"] {
		t.Fatalf("the loader doesn't read both keys at [tfl] app_key and [llm] anthropic_api_key")
	}

	list := func() map[string]string {
		t.Helper()
		stdout, stderr, code := llmBar(t, "key", "list", "-c", keyApp)
		if code != 0 {
			t.Fatalf("key list: exit %d, stderr %q", code, stderr)
		}
		t.Logf("key list:\n%s", stdout)
		keyNoLeak(t, planted["tfl"], map[string]string{"key list": stdout, "its stderr": stderr})
		keyNoLeak(t, planted["claude"], map[string]string{"key list": stdout, "its stderr": stderr})
		rows := map[string]string{}
		for _, l := range strings.Split(stdout, "\n") {
			if f := strings.Fields(l); len(f) > 0 {
				rows[f[0]] = l
			}
		}
		return rows
	}
	want := func(rows map[string]string, name, where string, set bool) {
		t.Helper()
		row, ok := rows[name]
		switch {
		case !ok:
			t.Errorf("key list has no row for %s", name)
		case strings.Contains(row, " not set ") == set:
			t.Errorf("key list's %s: %q; want set %v", name, row, set)
		case !strings.Contains(row, where) || !strings.Contains(row, "secrets.toml"):
			t.Errorf("key list's %s: %q; want it kept at %s in the secrets file", name, row, where)
		}
	}
	rows := list()
	want(rows, "tfl", "[tfl] app_key", true)
	want(rows, "claude", "[llm] anthropic_api_key", true)
	want(rows, "minimax", "[llm] minimax_api_key", false)

	stdout, stderr, code := llmBar(t, "key", "rm", "-c", keyApp, "claude")
	if code != 0 {
		t.Fatalf("key rm claude: exit %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	got := keyLoadSecrets(t, home)
	if got["llm"]["anthropic_api_key"] != "" {
		t.Errorf("after key rm claude, the loader still reads [llm] anthropic_api_key")
	}
	if got["tfl"]["app_key"] != planted["tfl"] {
		t.Errorf("key rm claude didn't keep [tfl] app_key")
	}
	rows = list()
	want(rows, "tfl", "[tfl] app_key", true)
	want(rows, "claude", "[llm] anthropic_api_key", false)
}

// TestKeySetFromATerminalHidesTheKey (S3-2, S1-1): typed at a terminal,
// key set asks for the key with echo off, as `read -s` would (design
// §Usage), so the key never reaches the screen or its scrollback (N7).
func TestKeySetFromATerminalHidesTheKey(t *testing.T) {
	const planted = "tfl-PLANTED-13"
	home := newHome(t)
	owner, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	cmd := exec.Command(os.Args[0], "key", "set", "tfl")
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	tty.Close()
	var mu sync.Mutex
	var screen bytes.Buffer
	go func() {
		buf := make([]byte, 1024)
		for {
			n, err := owner.Read(buf)
			mu.Lock()
			screen.Write(buf[:n])
			mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	seen := func() string { mu.Lock(); defer mu.Unlock(); return screen.String() }
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(seen(), "Return"); {
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			t.Fatalf("key set on a terminal asked for nothing; the screen:\n%s", seen())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := owner.Write([]byte(planted + "\n")); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("key set on a terminal: %v; the screen:\n%s", err, seen())
	}
	time.Sleep(50 * time.Millisecond) // the last of the screen
	keyNoLeak(t, planted, map[string]string{"the terminal": seen()})
	if !strings.Contains(seen(), "set") {
		t.Errorf("the terminal doesn't say set:\n%s", seen())
	}
	if got := keyLoadSecrets(t, home)["tfl"]["app_key"]; got != planted {
		t.Errorf("the loader's [tfl] app_key is %d characters; want the typed key", len(got))
	}
}

// TestKeySetsAtOnceKeepEachOther (S3-2, S1-1; 3.5's review, finding 1):
// key set's processes run at once, as the terminal's beside the page's,
// each keep the others' keys: the writer locks llm-bar's folder across
// processes, not only within one.
func TestKeySetsAtOnceKeepEachOther(t *testing.T) {
	names := []string{"tfl", "claude", "minimax"}
	for round := range 8 {
		home := newHome(t)
		var wg sync.WaitGroup
		for _, name := range names {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, stderr, code := llmBarIn(t, name+"-PLANTED-6"+fmt.Sprint(round)+"\n", "key", "set", "-c", keyApp, name); code != 0 {
					t.Errorf("key set %s: exit %d, stderr %q", name, code, stderr)
				}
			}()
		}
		wg.Wait()
		got := keyLoadSecrets(t, home)
		for name, place := range map[string][2]string{"tfl": {"tfl", "app_key"}, "claude": {"llm", "anthropic_api_key"}, "minimax": {"llm", "minimax_api_key"}} {
			if got[place[0]][place[1]] != name+"-PLANTED-6"+fmt.Sprint(round) {
				t.Errorf("round %d: %s's key was lost to another key set", round, name)
			}
		}
	}
}

// TestKeyFlagsAnywhere (S1-1; 3.5's review, findings 6 and 7): flags may
// follow the name, as `key set claude -c app.toml`; a flag's value that
// names no file, which could be a key typed in the wrong place, is refused
// without being echoed; and a second word is still refused as a key.
func TestKeyFlagsAnywhere(t *testing.T) {
	home := newHome(t)
	if _, stderr, code := llmBarIn(t, "sk-ant-PLANTED-80\n", "key", "set", "claude", "-c", keyApp); code != 0 {
		t.Fatalf("key set claude -c <app>: exit %d, stderr %q; want 0", code, stderr)
	}
	if got := keyLoadSecrets(t, home)["llm"]["anthropic_api_key"]; got != "sk-ant-PLANTED-80" {
		t.Errorf("key set claude -c <app> didn't set [llm] anthropic_api_key")
	}
	for _, args := range [][]string{
		{"key", "set", "-c", "tfl-PLANTED-81", "tfl"},
		{"key", "set", "tfl", "-c", "tfl-PLANTED-82"},
		{"key", "set", "-c", keyApp, "--profile", "tfl-PLANTED-83", "tfl"},
		{"key", "list", "-c", "tfl-PLANTED-84"},
		{"key", "rm", "tfl", "--profile", "tfl-PLANTED-85"},
		{"key", "set", "tfl", "tfl-PLANTED-86", "-c", keyApp},
		{"key", "set", "-tfl-PLANTED-87", "tfl"},
	} {
		stdout, stderr, code := llmBarIn(t, "tfl-PLANTED-88\n", args...)
		if code == 0 {
			t.Errorf("%q: exit 0; want it refused", args)
		}
		keyNoLeak(t, "tfl-PLANTED-8", map[string]string{fmt.Sprintf("%q's stdout", args): stdout, fmt.Sprintf("%q's stderr", args): stderr})
	}
	if got := keyLoadSecrets(t, home)["tfl"]["app_key"]; got != "" {
		t.Errorf("a refused key set set [tfl] app_key")
	}
}

// TestKeyWithABrokenProfile (S1-1; 3.5's review, finding 8): a profile
// that doesn't load doesn't stop key set; the app's own keys are known
// without it, as on the page.
func TestKeyWithABrokenProfile(t *testing.T) {
	home := newHome(t)
	if err := os.MkdirAll(configDirOf(home), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(configDirOf(home), "travel-bar.toml"), []byte("[places\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, stderr, code := llmBarIn(t, "sk-ant-PLANTED-89\n", "key", "set", "-c", keyApp, "claude"); code != 0 {
		t.Fatalf("key set claude with a broken profile: exit %d, stderr %q; want 0", code, stderr)
	}
	if got := keyLoadSecrets(t, home)["llm"]["anthropic_api_key"]; got != "sk-ant-PLANTED-89" {
		t.Errorf("key set claude with a broken profile didn't set it")
	}
}

// endless is stdin that never ends a line, as /dev/zero would be, up to a
// megabyte; n counts what was read.
type endless struct{ n int }

func (e *endless) Read(p []byte) (int, error) {
	if e.n >= 1<<20 {
		return 0, io.EOF
	}
	for i := range p {
		p[i] = 'x'
	}
	e.n += len(p)
	return len(p), nil
}

// TestKeyReadsAtMostOneKey (S1-1; 11.1's review, finding 8): key set reads
// at most a key's length and a line end from stdin, the 4,096 bytes the
// secrets writer takes: a stdin that never ends a line is refused, without
// being read on and kept.
func TestKeyReadsAtMostOneKey(t *testing.T) {
	in := &endless{}
	if _, err := readKey(in); err == nil {
		t.Errorf("readKey of a line that never ends: no error; want it refused")
	}
	if in.n > 8192 {
		t.Errorf("readKey read %d bytes of a line that never ends; want at most 8,192", in.n)
	}
}

// TestKeyWithABrokenApp (S1-1, N7; lane keys' review, findings 1 and 4): an
// app file that isn't TOML is refused in fixed words. go-toml's own message
// names a key or a table written twice, so a key pasted there as a TOML
// key name would be quoted. And with a profile there too, it doesn't blame
// the profile, which is fine.
func TestKeyWithABrokenApp(t *testing.T) {
	const planted = "tfl-PLANTED-97"
	home := newHome(t)
	if err := os.MkdirAll(configDirOf(home), 0o700); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	app := filepath.Join(dir, "llm-bar.toml")
	if err := os.WriteFile(app, []byte(planted+" = 1\n"+planted+" = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The app's default profile, beside it: a fine one.
	if err := os.WriteFile(filepath.Join(dir, "travel-bar.toml"), []byte("[places]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"key", "set", "-c", app, "tfl"},
		{"key", "list", "-c", app},
		{"key", "rm", "-c", app, "tfl"},
		{"key", "set", "-c", app, "--profile", filepath.Join(dir, "travel-bar.toml"), "tfl"},
	} {
		_, stderr, code := llmBarIn(t, "tfl-other-key\n", args...)
		if code == 0 || !strings.Contains(stderr, "llm-bar check") {
			t.Errorf("%q with an app that isn't TOML: exit %d, stderr %q; want it refused, sending to llm-bar check", args, code, stderr)
		}
		if strings.Contains(stderr, "profile") {
			t.Errorf("%q with an app that isn't TOML blames the profile: %q", args, stderr)
		}
		keyNoLeak(t, planted, map[string]string{fmt.Sprintf("%q's stderr", args): stderr})
	}
}

// TestKeyListSaysWhatItCant (S1-1; 3.5's review, finding 11): a secrets
// file serve would refuse, at 0644, makes key list say so and exit 1; and
// with no app, key list doesn't call TfL's key unused, which it can't know.
func TestKeyListSaysWhatItCant(t *testing.T) {
	home := newHome(t)
	if _, stderr, code := llmBarIn(t, "tfl-PLANTED-90\n", "key", "set", "tfl"); code != 0 {
		t.Fatalf("key set tfl: exit %d, stderr %q", code, stderr)
	}
	stdout, stderr, code := llmBar(t, "key", "list")
	if code != 0 || strings.Contains(stdout, "unused") {
		t.Errorf("key list with no app: exit %d, stdout %q, stderr %q; want 0, and no key called unused", code, stdout, stderr)
	}
	if err := os.Chmod(keySecretsOf(home), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code = llmBar(t, "key", "list", "-c", keyApp)
	if code != 1 || !strings.Contains(stderr, "chmod 600") {
		t.Errorf("key list with the file at 0644: exit %d, stderr %q; want 1, saying chmod 600", code, stderr)
	}
	keyNoLeak(t, "tfl-PLANTED-90", map[string]string{"stdout": stdout, "stderr": stderr})
}

// TestKeyFromTheEnvironment (S3-2, S1-1; the lane's review, after 3.5): a
// provider whose key the app takes from env:ANTHROPIC_API_KEY is listed by
// key list as the environment's, set or not as the environment has it, and
// never with its value; key set and key rm refuse it, saying it's the
// environment's, and write no secrets file (R6.5, R6.7).
func TestKeyFromTheEnvironment(t *testing.T) {
	const planted = "sk-ant-PLANTED-61"
	home := newHome(t)
	b, err := os.ReadFile(keyApp)
	if err != nil {
		t.Fatal(err)
	}
	envApp := strings.Replace(string(b), `key = "secret:anthropic_api_key"`, `key = "env:ANTHROPIC_API_KEY"`, 1)
	if envApp == string(b) {
		t.Fatal(`the example app has no key = "secret:anthropic_api_key" to make env:`)
	}
	app := filepath.Join(t.TempDir(), "llm-bar.toml")
	if err := os.WriteFile(app, []byte(envApp), 0o600); err != nil {
		t.Fatal(err)
	}
	claude := func() string {
		t.Helper()
		stdout, stderr, code := llmBar(t, "key", "list", "-c", app)
		if code != 0 {
			t.Fatalf("key list: exit %d, stderr %q", code, stderr)
		}
		keyNoLeak(t, planted, map[string]string{"key list": stdout, "its stderr": stderr})
		for _, l := range strings.Split(stdout, "\n") {
			if f := strings.Fields(l); len(f) > 0 && f[0] == "claude" {
				return l
			}
		}
		t.Fatalf("key list has no row for claude:\n%s", stdout)
		return ""
	}
	t.Setenv("ANTHROPIC_API_KEY", "")
	if row := claude(); !strings.Contains(row, " not set ") || !strings.Contains(row, "ANTHROPIC_API_KEY") {
		t.Errorf("key list's claude with ANTHROPIC_API_KEY empty: %q; want not set, from the environment's ANTHROPIC_API_KEY", row)
	}
	t.Setenv("ANTHROPIC_API_KEY", planted)
	if row := claude(); strings.Contains(row, " not set ") || !strings.Contains(row, "ANTHROPIC_API_KEY") {
		t.Errorf("key list's claude with ANTHROPIC_API_KEY set: %q; want set, from the environment's ANTHROPIC_API_KEY", row)
	}

	for _, args := range [][]string{{"key", "set", "-c", app, "claude"}, {"key", "rm", "-c", app, "claude"}} {
		stdout, stderr, code := llmBarIn(t, "sk-ant-PLANTED-62\n", args...)
		if code == 0 || !strings.Contains(stderr, "environment") {
			t.Errorf("%q for an env: key: exit %d, stderr %q; want it refused, saying it's the environment's", args, code, stderr)
		}
		keyNoLeak(t, "PLANTED", map[string]string{fmt.Sprintf("%q's stdout", args): stdout, fmt.Sprintf("%q's stderr", args): stderr})
	}
	if _, err := os.Stat(keySecretsOf(home)); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused key set or rm left a secrets file (%v); want none", err)
	}
}

// keyDirNames are a folder's entries' names, joined.
func keyDirNames(entries []os.DirEntry) string {
	var ns []string
	for _, e := range entries {
		ns = append(ns, e.Name())
	}
	return strings.Join(ns, " ")
}
