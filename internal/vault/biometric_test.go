package vault

import (
	"bytes"
	"errors"
	"testing"
)

type testBiometry struct {
	fakeGuard
	key    []byte
	denied bool
}

func (g *testBiometry) Biometry() string { return "Face ID" }

func (g *testBiometry) SaveBiometric(key []byte) error {
	if g.denied {
		return errBiometric
	}
	g.key = bytes.Clone(key)
	return nil
}

func (g *testBiometry) LoadBiometric() ([]byte, error) {
	if g.denied {
		return nil, errBiometric
	}
	return bytes.Clone(g.key), nil
}

func (g *testBiometry) DeleteBiometric() error {
	g.key = nil
	return nil
}

func TestBiometricUnlock(t *testing.T) {
	const password = "vault password"
	dir := t.TempDir()
	guard := &testBiometry{}
	v, err := Open(dir, guard)
	must(t, err)
	must(t, v.Create(nil))
	id := who(t, v)
	if err := v.SetBiometric("", true); err == nil {
		t.Fatal("enrolled without a password")
	}
	must(t, v.SetPassword("", password))
	if err := v.SetBiometric("wrong", true); !errors.Is(err, ErrWrong) {
		t.Fatal(err)
	}
	guard.denied = true
	if err := v.SetBiometric(password, true); err == nil || v.State().Biometric {
		t.Fatal("enrolled after cancellation")
	}
	guard.denied = false
	must(t, v.SetBiometric(password, true))
	must(t, v.SetPin(password, "1234"))
	if leaks(t, dir, guard.key) {
		t.Fatal("Keychain key written to disk")
	}
	v.Lock()
	v, err = Open(dir, guard)
	must(t, err)
	if s := v.State(); !s.Locked || !s.Biometric || s.Biometry != "Face ID" {
		t.Fatal(s)
	}
	guard.denied = true
	for i := 0; i < maxPinTries; i++ {
		if err := v.UnlockBiometric(); err == nil || !v.State().Locked {
			t.Fatal("unlocked after denial")
		}
	}
	must(t, v.Unlock("1234", true))
	v.Lock()
	guard.denied = false
	original := guard.key
	guard.key = random(32)
	if err := v.UnlockBiometric(); err == nil || !v.State().Locked {
		t.Fatal("unlocked with a different key")
	}
	guard.key = original
	must(t, v.UnlockBiometric())
	if who(t, v) != id {
		t.Fatal("identity changed")
	}
	must(t, v.SetBiometric(password, false))
	if guard.key != nil || v.State().Biometric {
		t.Fatal("biometry still enabled")
	}
	must(t, v.SetBiometric(password, true))
	must(t, v.SetPassword(password, "new password"))
	if guard.key != nil || v.State().Biometric {
		t.Fatal("old key survived password change")
	}
	must(t, v.SetBiometric("new password", true))
	must(t, v.SetPanic("new password", "9999"))
	v.Lock()
	if err := v.Unlock("9999", true); !errors.Is(err, ErrPanic) || guard.key != nil {
		t.Fatal("panic PIN failed to remove biometric key", err)
	}
}
