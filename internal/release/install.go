package release

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Install puts a checked program in the place of the one that is running. A running program cannot
// be overwritten but it can be renamed, so the old one stays aside until the new one has started.
func Install(r io.ReadSeeker, exe, version string) error {
	s, err := Check(r)
	if err != nil {
		return err
	}
	if err := s.Fits(Platform(), version); err != nil {
		return err
	}
	return swap(r, exe, func(path string) error {
		written, err := CheckFile(path) // what is on disk, not what we think we wrote
		if err == nil && written.SHA256 != s.SHA256 {
			err = ErrForged
		}
		return err
	})
}

func swap(r io.Reader, exe string, check func(path string) error) error {
	fresh := exe + ".new"
	f, err := os.OpenFile(fresh, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, r)
	if err == nil {
		err = f.Sync()
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err == nil {
		err = check(fresh)
	}
	if err != nil {
		_ = os.Remove(fresh)
		return err
	}
	old := OldName(exe)
	_ = os.Remove(old)
	if err := os.Rename(exe, old); err != nil {
		_ = os.Remove(fresh)
		return err
	}
	if err := os.Rename(fresh, exe); err != nil {
		_ = os.Rename(old, exe) // as it was
		_ = os.Remove(fresh)
		return err
	}
	return nil
}

// OldName is where the previous version waits.
func OldName(exe string) string {
	ext := filepath.Ext(exe)
	return strings.TrimSuffix(exe, ext) + ".old" + ext
}

// Settle deletes the previous version once this one works. It waits until that program has closed.
func Settle(exe string) {
	old := OldName(exe)
	for i := 0; i < 40; i++ {
		if err := os.Remove(old); err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}
