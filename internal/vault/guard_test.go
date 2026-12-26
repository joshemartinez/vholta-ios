package vault

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeGuard is a computer: what one protects, another cannot open.
type fakeGuard struct {
	pad  byte
	fail bool
}

var fake = &fakeGuard{pad: 0x5a}

func (g *fakeGuard) Name() string { return "fake" }

func (g *fakeGuard) Protect(b []byte) ([]byte, error) {
	if g.fail {
		return nil, errors.New("no")
	}
	out := []byte{g.pad}
	for _, c := range b {
		out = append(out, c^g.pad)
	}
	return out, nil
}

func (g *fakeGuard) Unprotect(b []byte) ([]byte, error) {
	if g.fail || len(b) == 0 || b[0] != g.pad {
		return nil, errors.New("no")
	}
	var out []byte
	for _, c := range b[1:] {
		out = append(out, c^g.pad)
	}
	return out, nil
}

func leaks(t *testing.T, dir string, secret []byte) bool {
	t.Helper()
	return grep(t, dir, base64.StdEncoding.EncodeToString(secret)) || grep(t, dir, string(secret))
}

// plainFolder is a data folder as version 2.0 left it.
func plainFolder(t *testing.T) (string, keyring) {
	t.Helper()
	dir := t.TempDir()
	k := keyring{Seed: random(32), Data: random(32), Device: NewDevice(), Onion: "ED25519-V3:x"}
	raw, err := json.Marshal(map[string]any{"seed": k.Seed, "data": k.Data, "device": k.Device, "onion": k.Onion})
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, openFile), raw, 0o600))
	return dir, k
}

func TestPlainKeysAreSealed(t *testing.T) {
	dir, k := plainFolder(t)
	v, err := Open(dir, fake)
	must(t, err)
	if s := v.State(); s.New || s.Locked || s.Guard != "fake" || s.Noted || s.Foreign {
		t.Fatalf("%+v", s)
	}
	if _, err := os.Stat(filepath.Join(dir, openFile)); err == nil || leaks(t, dir, k.Seed) || leaks(t, dir, k.Data) {
		t.Fatal("the keys can still be read")
	}
	must(t, v.SaveDoc("x", 7))
	must(t, v.SetOnionName("abc"))
	must(t, v.RescueNoted())
	code := v.Rescue()

	// The same computer opens it alone.
	v, err = Open(dir, fake)
	must(t, err)
	n := 0
	if ok, err := v.LoadDoc("x", &n); !ok || err != nil || n != 7 || v.Device() != k.Device || v.OnionKey() != k.Onion || v.OnionName() != "abc" || !v.State().Noted {
		t.Fatal(ok, err, n)
	}

	// Another one asks for the recovery code, and only then learns to open it.
	other := &fakeGuard{pad: 0x33}
	v, err = Open(dir, other)
	must(t, err)
	if s := v.State(); !s.Foreign || s.New || s.Locked {
		t.Fatalf("%+v", s)
	}
	if err := v.Create(nil); !errors.Is(err, ErrExists) {
		t.Fatal("a stranger's folder was overwritten", err)
	}
	if err := v.OpenRescue("AAAA-BBBB"); !errors.Is(err, ErrRescue) {
		t.Fatal(err)
	}
	must(t, v.OpenRescue(" "+strings.ToLower(strings.ReplaceAll(strings.ReplaceAll(code, "-", " "), "0", "o"))))
	for _, g := range []Guard{other, fake} {
		v, err = Open(dir, g)
		must(t, err)
		if s := v.State(); s.Foreign || s.Guard != "fake" || v.Device() != k.Device || v.Rescue() != code {
			t.Fatalf("%+v", s)
		}
	}

	// A password takes the place of all that.
	must(t, v.SetPassword("", "contraseña"))
	if _, err := os.Stat(filepath.Join(dir, guardFile)); err == nil || v.Rescue() != "" || v.State().Guard != "" {
		t.Fatal("there is still a way in without password")
	}
}

func TestGuardThatFails(t *testing.T) {
	dir, k := plainFolder(t)
	v, err := Open(dir, &fakeGuard{pad: 1, fail: true})
	must(t, err)
	if s := v.State(); s.Guard != noGuard || v.Device() != k.Device {
		t.Fatalf("%+v", s)
	}
	code := v.Rescue()
	v, err = Open(dir, fake) // it works again
	must(t, err)
	if s := v.State(); s.Guard != "fake" || v.Device() != k.Device || v.Rescue() != code {
		t.Fatalf("%+v", s)
	}
	raw, err := os.ReadFile(filepath.Join(dir, guardFile))
	must(t, err)
	if bytes.Contains(raw, []byte(noGuard)) {
		t.Fatal("the readable key stayed")
	}
	v, err = Open(t.TempDir(), nil) // a system without protection
	must(t, err)
	must(t, v.Create(nil))
	if v.State().Guard != noGuard {
		t.Fatal(v.State())
	}
}

// If the power goes away in the middle, the old file still opens.
func TestInterruptedSealing(t *testing.T) {
	dir, k := plainFolder(t)
	old, err := os.ReadFile(filepath.Join(dir, openFile))
	must(t, err)
	_, err = Open(dir, fake)
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, openFile), old, 0o600)) // sealed, but the readable one was not destroyed yet
	v, err := Open(dir, fake)
	must(t, err)
	if _, err := os.Stat(filepath.Join(dir, openFile)); err == nil || v.Device() != k.Device {
		t.Fatal("the readable keys stayed")
	}
	other, _ := plainFolder(t) // keys of someone else are not ours to destroy
	raw, err := os.ReadFile(filepath.Join(other, openFile))
	must(t, err)
	must(t, os.WriteFile(filepath.Join(dir, openFile), raw, 0o600))
	_, err = Open(dir, fake)
	must(t, err)
	if _, err := os.Stat(filepath.Join(dir, openFile)); err != nil {
		t.Fatal("other keys were destroyed")
	}
}
