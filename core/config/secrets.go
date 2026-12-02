package config

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/pelletier/go-toml/v2"
)

// readSecrets reads the secrets file at path (D14). A file that isn't there
// is no secrets, and no problem: every secret is optional. A file group or
// others may read is refused. A problem never quotes the file's contents.
func readSecrets(path string) (Secrets, *Problem) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, &Problem{File: path, What: err.Error()}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, &Problem{File: path, What: err.Error()}
	}
	if mode := info.Mode().Perm(); mode&0o077 != 0 {
		return nil, &Problem{File: path, What: fmt.Sprintf("mode %04o lets group or others read it; refused until it's 0600 (chmod 600)", mode)}
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return nil, &Problem{File: path, What: err.Error()}
	}
	var s Secrets
	if err := toml.Unmarshal(data, &s); err != nil {
		return nil, &Problem{File: path, What: "want a table of strings for each pack"}
	}
	return s, nil
}
