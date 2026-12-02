package surface

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/crypto/ssh"
)

// HostKeyFile is the host's ed25519 SSH host key in llm-bar's config
// directory: an OpenSSH private key (mode 0600), beside HostKeyFile+".pub"
// (0644, one authorized_keys line), laid out as herdr-pager keeps its own.
// provision gives devices its public half to pin (R9.7), and serve presents
// it.
const HostKeyFile = "host_ed25519"

// HostKey is the host key in dir, made there on first use. dir is made, or
// set, mode 0700. A key that's there is never replaced, so paired devices
// keep trusting the host; only a missing .pub is written again from it.
func HostKey(dir string) (ssh.Signer, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, HostKeyFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if err := newHostKey(path); err != nil {
			return nil, err
		}
		data, err = os.ReadFile(path) // another process may have made it first
	}
	if err != nil {
		return nil, err
	}
	signer, err := ssh.ParsePrivateKey(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if t := signer.PublicKey().Type(); t != ssh.KeyAlgoED25519 {
		return nil, fmt.Errorf("%s: an %s key; the host key is ssh-ed25519", path, t)
	}
	if err := createFile(path+".pub", ssh.MarshalAuthorizedKey(signer.PublicKey()), 0o644); err != nil {
		return nil, err
	}
	return signer, nil
}

// newHostKey writes a new ed25519 private key at path, unless one is there.
func newHostKey(path string) error {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		return err
	}
	return createFile(path, pem.EncodeToMemory(block), 0o600)
}

// createFile makes path hold data with exactly mode, whatever the umask,
// unless path exists, when it's left alone. The file appears whole or not
// at all: it's written as a temporary file and linked into place.
func createFile(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".hostkey-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Link(tmp.Name(), path); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}
