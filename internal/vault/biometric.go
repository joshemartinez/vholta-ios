package vault

import "errors"

// Only the iOS guard offers this second way to open a password-protected vault.
// The Keychain holds a random wrapping key, never the user's password or PIN.
type biometricGuard interface {
	Biometry() string
	SaveBiometric(key []byte) error
	LoadBiometric() ([]byte, error)
	DeleteBiometric() error
}

var errBiometric = errors.New("biometric_unavailable")

func (v *Vault) dropBiometric(old *record) {
	if guard, ok := v.guard.(biometricGuard); ok && old != nil && len(old.Biometric) != 0 {
		_ = guard.DeleteBiometric()
	}
}

func (v *Vault) SetBiometric(password string, enabled bool) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return ErrLocked
	}
	guard, ok := v.guard.(biometricGuard)
	if !ok || v.rec == nil {
		return errBiometric
	}
	private, err := v.checkPassword(password)
	if err != nil {
		return err
	}
	defer clear(private)
	r := *v.rec
	if !enabled {
		if err := guard.DeleteBiometric(); err != nil {
			return err
		}
		r.Biometric = nil
		return v.saveRecord(&r)
	}
	if len(r.Biometric) != 0 || guard.Biometry() == "" {
		return errBiometric
	}
	key := random(32)
	defer clear(key)
	if err := guard.SaveBiometric(key); err != nil {
		return err
	}
	r.Biometric = newBox(key, "biometric").seal(private, r.Pass.Salt)
	if err := v.saveRecord(&r); err != nil {
		_ = guard.DeleteBiometric()
		return err
	}
	return nil
}

func (v *Vault) UnlockBiometric() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	guard, ok := v.guard.(biometricGuard)
	if !ok || v.ring != nil || v.rec == nil || len(v.rec.Biometric) == 0 {
		return errBiometric
	}
	key, err := guard.LoadBiometric()
	if err != nil {
		return err
	}
	defer clear(key)
	if len(key) != 32 {
		return errBiometric
	}
	private, err := newBox(key, "biometric").open(v.rec.Biometric, v.rec.Pass.Salt)
	if err != nil {
		return errBiometric
	}
	return v.enter(private)
}
