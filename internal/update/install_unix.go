//go:build !windows

package update

import (
	"fmt"
	"os"
	"path/filepath"
)

func replacePreferences(from, to string) error { return os.Rename(from, to) }
func installBinary(binary []byte, exe, _ string) error {
	info, err := os.Stat(exe)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(exe), ".dwshell-update-*")
	if err != nil {
		return fmt.Errorf("stage update (no privilege escalation): %w", err)
	}
	defer os.Remove(f.Name())
	_, err = f.Write(binary)
	if err == nil {
		err = f.Chmod(info.Mode().Perm() & 0777)
	}
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), exe)
}
