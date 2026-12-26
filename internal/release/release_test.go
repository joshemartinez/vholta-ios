package release

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func testKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()
	pub, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	old := publicKeys
	publicKeys = []string{hex.EncodeToString(pub)}
	t.Cleanup(func() { publicKeys = old })
	return key
}

func signed(t *testing.T, key ed25519.PrivateKey, version, platform, program string) []byte {
	t.Helper()
	var out bytes.Buffer
	if _, err := Sign(key, Sheet{Version: version, Platform: platform, Name: "Vholta.exe", Date: "2026-12-25"}, bytes.NewReader([]byte(program)), &out); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestSignedFiles(t *testing.T) {
	key := testKey(t)
	good := signed(t, key, "3.1.0", Platform(), "MZ program")
	s, err := Check(bytes.NewReader(good))
	if err != nil || s.Version != "3.1.0" || s.Size != 10 || !bytes.HasPrefix(good, []byte("MZ program")) {
		t.Fatal(s, err)
	}
	if again, err := Parse(s.Raw()); err != nil || !bytes.Equal(again.Key(), s.Key()) {
		t.Fatal(err)
	}
	for i := range good { // no byte can change
		bad := append([]byte{}, good...)
		bad[i] ^= 1
		if _, err := Check(bytes.NewReader(bad)); err == nil {
			t.Fatal("a changed file was accepted at byte", i)
		}
	}
	if _, err := Check(bytes.NewReader(good[:len(good)-1])); err == nil {
		t.Fatal("cut")
	}
	if _, err := Check(bytes.NewReader([]byte("MZ program"))); !errors.Is(err, ErrUnsigned) {
		t.Fatal(err)
	}
	_, other, _ := ed25519.GenerateKey(nil)
	if _, err := Check(bytes.NewReader(signed(t, other, "9.0.0", Platform(), "evil"))); !errors.Is(err, ErrForged) {
		t.Fatal("someone else's signature", err)
	}
}

func TestOnlyNewerAndForThisDevice(t *testing.T) {
	key := testKey(t)
	s := func(v, p string) *Sheet {
		x, err := Check(bytes.NewReader(signed(t, key, v, p, "x")))
		if err != nil {
			t.Fatal(err)
		}
		return x
	}
	if err := s("3.0.10", "a").Fits("a", "3.0.9"); err != nil {
		t.Fatal(err)
	}
	for _, v := range []string{"3.0.9", "3.0.8", "2.9.99", "junk"} {
		if err := s(v, "a").Fits("a", "3.0.9"); !errors.Is(err, ErrOld) {
			t.Fatal("a step back", v, err)
		}
	}
	if err := s("4.0.0", "b").Fits("a", "3.0.9"); !errors.Is(err, ErrOther) {
		t.Fatal(err)
	}
}

func TestInstall(t *testing.T) {
	key := testKey(t)
	exe := filepath.Join(t.TempDir(), "Vholta.exe")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Install(bytes.NewReader([]byte("no signature at all")), exe, "3.0.0"); !errors.Is(err, ErrUnsigned) {
		t.Fatal(err)
	}
	if err := Install(bytes.NewReader(signed(t, key, "2.0.0", Platform(), "older")), exe, "3.0.0"); !errors.Is(err, ErrOld) {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(exe); string(raw) != "old" {
		t.Fatal("a refused version touched the program")
	}
	if err := Install(bytes.NewReader(signed(t, key, "3.0.1", Platform(), "new")), exe, "3.0.0"); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(exe); !bytes.HasPrefix(raw, []byte("new")) {
		t.Fatal("not installed")
	}
	if raw, _ := os.ReadFile(OldName(exe)); string(raw) != "old" {
		t.Fatal("the old one was lost")
	}
	Settle(exe)
	list, _ := os.ReadDir(filepath.Dir(exe))
	if len(list) != 1 {
		t.Fatal("leftovers", list)
	}
}
