// Package secrets writes llm-bar's secrets file, ~/.config/llm-bar/
// secrets.toml (phase 1's D14; phase 3's D40). A key is written, never read
// back: nothing here returns a key, prints one, or quotes the file. The
// config's loader (core/config) is what reads the file, for serve.
//
// `llm-bar key` and the setup page's keys both write through here (R6.3,
// R6.7).
package secrets

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/pelletier/go-toml/v2"
	"golang.org/x/sys/unix"
)

// File is the secrets file's name, in llm-bar's folder.
const File = "secrets.toml"

// Path is the secrets file under home: ~/.config/llm-bar/secrets.toml.
func Path(home string) string { return filepath.Join(home, ".config", "llm-bar", File) }

// A Place is where a key is kept in the secrets file: a table, and a name
// in it.
type Place struct{ Table, Name string }

// String is the place as the docs write it: "[tfl] app_key".
func (p Place) String() string { return "[" + p.Table + "] " + p.Name }

// TfL is TfL's key's place: the tfl pack's own app_key (packs/tfl; D40).
var TfL = Place{Table: "tfl", Name: "app_key"}

// tables are the secrets file's: each table's keys by name.
type tables map[string]map[string]string

// ErrBadKey is Set's error for a value that can't be a key.
var ErrBadKey = errors.New("a key is one line of printable characters")

// maxKey is the longest key Set takes, in bytes: an API key is well under.
const maxKey = 4096

// Set writes value, without the spaces around it, as the key at place in
// the secrets file at path, keeping every other entry, with mode 0600,
// making llm-bar's folder (0700) if it isn't there. An empty value, or one
// holding a control character or bytes that aren't UTF-8 (which TOML can't
// hold), or longer than 4 KB, is refused (ErrBadKey). Its error never
// holds value.
func Set(path string, at Place, value string) error {
	if at.Table == "" || at.Name == "" {
		return errors.New("this key has no place in the secrets file")
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("%w: this one is empty", ErrBadKey)
	}
	if len(value) > maxKey || !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return ErrBadKey
	}
	_, err := update(path, func(t tables) bool {
		if t[at.Table] == nil {
			t[at.Table] = map[string]string{}
		}
		t[at.Table][at.Name] = value
		return true
	})
	return err
}

// Remove removes the key at place from the secrets file at path, keeping
// every other entry, and a table it leaves empty goes too. It says whether
// the key was there; if it wasn't, the file isn't written.
func Remove(path string, at Place) (bool, error) {
	if _, err := os.Stat(filepath.Dir(path)); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return update(path, func(t tables) bool {
		if _, ok := t[at.Table][at.Name]; !ok {
			return false
		}
		delete(t[at.Table], at.Name)
		if len(t[at.Table]) == 0 {
			delete(t, at.Table)
		}
		return true
	})
}

// writing serialises this process's writers; lock serialises processes.
var writing sync.Mutex

// update changes the secrets file at path with change, which says whether
// it changed anything, and writes it if so, all under a lock: a writer
// reads the file only once the one before it has renamed its own, so no
// key is lost to another's read (3.5's review). A symlink at path is
// refused: the rename would replace the link, not its target.
func update(path string, change func(tables) bool) (bool, error) {
	if info, err := os.Lstat(path); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		return false, fmt.Errorf("%s is a symbolic link, and llm-bar writes the file itself: put the file there in place of the link", path)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, fmt.Errorf("can't make llm-bar's folder %s: %w", dir, cause(err))
	}
	writing.Lock()
	defer writing.Unlock()
	unlock, err := lock(dir)
	if err != nil {
		return false, err
	}
	defer unlock()
	clearLeftovers(dir)
	t, err := read(path)
	if err != nil {
		return false, err
	}
	if !change(t) {
		return false, nil
	}
	return true, write(path, t)
}

// lock takes an exclusive lock on llm-bar's folder dir, held until the
// function it gives is called: the CLI's key set and the page's write the
// same file. It locks the folder itself, so it adds no file (R12.2).
func lock(dir string) (func(), error) {
	d, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("can't lock %s: %w", dir, cause(err))
	}
	if err := unix.Flock(int(d.Fd()), unix.LOCK_EX); err != nil {
		d.Close()
		return nil, fmt.Errorf("can't lock %s: %w", dir, err)
	}
	return func() {
		unix.Flock(int(d.Fd()), unix.LOCK_UN)
		d.Close()
	}, nil
}

// leftover is the name of a temp file write makes.
const leftover = ".secrets-*.tmp"

// clearLeftovers removes the temp files a write left in dir when its
// process was killed between making one and renaming it: each holds every
// key. It's called under the lock, so no write is making one now.
func clearLeftovers(dir string) {
	names, _ := filepath.Glob(filepath.Join(dir, leftover))
	for _, name := range names {
		os.Remove(name)
	}
}

// Present is the places in the secrets file at path that hold a key, and
// never their values; none if there's no file. A file that group or others
// may read is an error, and none is present, since the config's loader
// refuses it, and serve with it (D14).
func Present(path string) (map[Place]bool, error) {
	if info, err := os.Stat(path); err == nil && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s: mode %04o lets group or others read it; refused until it's 0600 (chmod 600)", path, info.Mode().Perm())
	}
	t, err := read(path)
	if err != nil {
		return nil, err
	}
	present := map[Place]bool{}
	for table, keys := range t {
		for name, value := range keys {
			if value != "" {
				present[Place{Table: table, Name: name}] = true
			}
		}
	}
	return present, nil
}

// markKey is this process's key for Mark: made at random, never kept or
// shown.
var markKey = func() []byte {
	b := make([]byte, 32)
	rand.Read(b)
	return b
}()

// Mark is a mark of the key at place in the secrets file at path, or "" if
// none is set there: two marks, made in one process, are equal when the key
// is the same. It's an HMAC-SHA256 under a key this process makes at random
// and never keeps, so it tells nothing of the key, even to whoever sees it;
// and it's for the page's memory of a key's set and test times alone, never
// an answer (D40).
func Mark(path string, at Place) string {
	t, err := read(path)
	if err != nil || t[at.Table][at.Name] == "" {
		return ""
	}
	h := hmac.New(sha256.New, markKey)
	h.Write([]byte(t[at.Table][at.Name]))
	return string(h.Sum(nil))
}

// read is the secrets file at path's tables; none if it isn't there. Its
// error never quotes the file: a TOML error would.
func read(path string) (tables, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return tables{}, nil
	}
	if err != nil {
		return nil, err
	}
	var t tables
	if err := toml.Unmarshal(data, &t); err != nil {
		return nil, fmt.Errorf("%s isn't a table of strings for each pack, so it's left as it is: mend it by hand, or move it away", path)
	}
	if t == nil {
		t = tables{}
	}
	return t, nil
}

// write writes t as the secrets file at path, atomically (R6.3): to a temp
// file in the same folder, with mode 0600, synced, then renamed over the
// old one. On any error the old file is as it was, and the temp file is
// gone. There's no backup copy. The error names the folder, and never
// holds the file's contents.
func write(path string, t tables) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("can't make llm-bar's folder %s: %w", dir, cause(err))
	}
	data, err := toml.Marshal(t)
	if err != nil {
		return fmt.Errorf("can't write %s", path)
	}
	// CreateTemp makes the file with mode 0600, never readable by others.
	f, err := os.CreateTemp(dir, leftover)
	if err != nil {
		return fmt.Errorf("can't write in %s: %w", dir, cause(err))
	}
	err = f.Chmod(0o600)
	if err == nil {
		_, err = f.Write(data)
	}
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
		return fmt.Errorf("can't write %s in %s: %w", File, dir, cause(err))
	}
	syncDir(dir)
	return nil
}

// cause is err without the path an *fs.PathError or *os.LinkError adds,
// since the error that wraps it names the folder: "permission denied".
func cause(err error) error {
	if inner := errors.Unwrap(err); inner != nil {
		return inner
	}
	return err
}

// syncDir syncs the folder dir, so the rename lasts through a power cut;
// at best, since not every file system can.
func syncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}
