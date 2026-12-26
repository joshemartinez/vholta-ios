package vault

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func lived(t *testing.T, guard Guard) (program string, v *Vault) {
	t.Helper()
	program = t.TempDir()
	dir := filepath.Join(program, "vholta-data")
	v, err := Open(dir, guard)
	must(t, err)
	must(t, v.Create(random(32)))
	must(t, v.SaveDoc("ui", map[string]string{"hello": "there"}))
	for name, body := range map[string]string{"files/a/b.bin": "sealed", "tor-data/state": "guards", "tor-data/lock": "", "webview/Cookies": "x", "settings.json": "{}"} {
		must(t, os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o700))
		must(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))
	}
	return program, v
}

func TestBringMovesTheAccount(t *testing.T) {
	program, v := lived(t, fake)
	to := filepath.Join(t.TempDir(), "Vholta", "vholta-data")
	must(t, os.MkdirAll(filepath.Join(to, "webview"), 0o700)) // opened once, without anybody
	must(t, os.WriteFile(filepath.Join(to, "settings.json"), []byte("{}"), 0o600))
	old, err := Bring(program, to, fake)
	must(t, err)
	if old != filepath.Join(program, "vholta-data-moved") {
		t.Fatalf("the old one is in %s", old)
	}
	w, err := Open(to, fake)
	must(t, err)
	if !bytes.Equal(w.ring.Seed, v.ring.Seed) || w.State().New {
		t.Fatal("it is not the same person")
	}
	var ui map[string]string
	if ok, err := w.LoadDoc("ui", &ui); err != nil || !ok || ui["hello"] != "there" {
		t.Fatalf("documents: %v %v %v", ok, err, ui)
	}
	for name, want := range map[string]bool{"files/a/b.bin": true, "tor-data/state": true, "settings.json": true, "tor-data/lock": false, "webview": false} {
		if _, err := os.Stat(filepath.Join(to, name)); (err == nil) != want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if HasIdentity(filepath.Join(program, "vholta-data")) || !HasIdentity(old) {
		t.Error("the portable copy must start empty and keep the old folder aside")
	}
	if _, err := os.Stat(to + ".new"); err == nil {
		t.Error("something was left behind")
	}
}

func TestBringRefuses(t *testing.T) {
	program, _ := lived(t, fake)
	other, w := lived(t, fake)
	to := filepath.Join(other, "vholta-data")
	if _, err := Bring(program, to, fake); !errors.Is(err, ErrTaken) {
		t.Errorf("over somebody else: %v", err)
	}
	if _, err := Bring(program, filepath.Join(program, "vholta-data"), fake); !errors.Is(err, ErrTaken) {
		t.Errorf("over itself: %v", err)
	}
	if _, err := Bring(t.TempDir(), filepath.Join(t.TempDir(), "x"), fake); !errors.Is(err, ErrNothing) {
		t.Errorf("from nowhere: %v", err)
	}
	must(t, os.WriteFile(filepath.Join(program, "vholta-data", guardFile), []byte("rubbish"), 0o600))
	empty := filepath.Join(t.TempDir(), "x")
	if _, err := Bring(program, empty, fake); err == nil || HasIdentity(empty) || !HasIdentity(filepath.Join(program, "vholta-data")) {
		t.Errorf("damaged: %v", err)
	}
	if again, err := Open(to, fake); err != nil || !bytes.Equal(again.ring.Seed, w.ring.Seed) {
		t.Error("whoever was there changed")
	}
}
