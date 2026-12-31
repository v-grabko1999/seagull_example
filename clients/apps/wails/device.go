package desktop

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Keep the credential outside the webview and scope it to one server URL.
func devicePath(base string) (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "seagull-chat", fmt.Sprintf("%x.ticket", sha256.Sum256([]byte(base)))), nil
}

func (b *Bridge) remember(token string) error {
	if b.device == "" {
		return nil
	}
	if token == "" {
		err := os.Remove(b.device)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	dir := filepath.Dir(b.device)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".login-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(token)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), b.device)
}
