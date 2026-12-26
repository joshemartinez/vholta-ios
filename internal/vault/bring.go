package vault

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var (
	ErrNothing = errors.New("no_data_there")
	ErrTaken   = errors.New("already_has_data")
	ErrInUse   = errors.New("in_use")
)

// HasIdentity tells whether somebody lives in a data folder.
func HasIdentity(dir string) bool {
	for _, name := range []string{recordFile, openFile, guardFile} {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil && !st.IsDir() {
			return true
		}
	}
	return false
}

// Bring moves an account of this computer from one data folder to another, such as from the portable copy to
// the installed one. Every file is read back before anything changes. The old folder is only renamed, so that
// the same device is never open twice and nothing is lost. It returns where the old one is now.
func Bring(from, to string, guard Guard) (string, error) {
	from, to = filepath.Clean(from), filepath.Clean(to)
	if !HasIdentity(from) {
		from = filepath.Join(from, "vholta-data") // they chose the folder of the program
	}
	if !HasIdentity(from) {
		return "", ErrNothing
	}
	if HasIdentity(to) || strings.EqualFold(from, to) {
		return "", ErrTaken
	}
	fresh := to + ".new"
	if err := os.RemoveAll(fresh); err != nil { // ours, from a time that did not finish
		return "", err
	}
	if err := copyTree(from, fresh); err != nil {
		_ = os.RemoveAll(fresh)
		return "", err
	}
	v, err := Open(fresh, guard)
	if err == nil {
		if v.State().New {
			err = ErrDamaged
		}
	}
	if err != nil {
		_ = os.RemoveAll(fresh)
		return "", err
	}
	if _, err := os.Stat(to); err == nil { // it was opened, but nobody lives there
		if err := os.Rename(to, free(to+"-before")); err != nil {
			_ = os.RemoveAll(fresh)
			return "", err
		}
	}
	old := free(from + "-moved")
	if err := os.Rename(from, old); err != nil { // Windows refuses while somebody has a file of it open
		_ = os.RemoveAll(fresh)
		return "", ErrInUse
	}
	if err := os.Rename(fresh, to); err != nil {
		_ = os.Rename(old, from) // as it was
		_ = os.RemoveAll(fresh)
		return "", err
	}
	return old, nil
}

// free finds a name that nobody uses.
func free(path string) string {
	for name := path; ; name += "-" {
		if _, err := os.Lstat(name); os.IsNotExist(err) {
			return name
		}
	}
}

// copyTree copies everything but what the browser inside the app keeps and what belongs to a running Tor.
func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		switch slash := filepath.ToSlash(rel); {
		case slash == "webview":
			return filepath.SkipDir
		case slash == "tor-data/lock" || slash == "tor-data/control_auth_cookie":
			return nil
		case d.IsDir():
			return os.MkdirAll(filepath.Join(to, rel), 0o700)
		case !d.Type().IsRegular():
			return nil // the app does not make links
		}
		return copyChecked(path, filepath.Join(to, rel))
	})
}

func copyChecked(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer out.Close()
	read, written := sha256.New(), sha256.New()
	if _, err := io.Copy(out, io.TeeReader(in, read)); err != nil {
		return err
	}
	if err := out.Sync(); err != nil {
		return err
	}
	if _, err := out.Seek(0, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.Copy(written, out); err != nil {
		return err
	}
	if !bytes.Equal(read.Sum(nil), written.Sum(nil)) {
		return ErrDamaged
	}
	return nil
}
