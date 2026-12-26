package vault

import (
	"bytes"
	"encoding/base32"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Guard is what the system offers to protect a small secret, so that only this user of this device
// can read it: DPAPI on Windows, the Keystore on Android.
type Guard interface {
	Name() string
	Protect(secret []byte) ([]byte, error)
	Unprotect(box []byte) ([]byte, error)
}

// Without a password the keyring is sealed with a random key, and that key is kept twice: in the
// hands of the system, and wrapped with a recovery code for the day the folder wakes up on another
// computer.
type openRecord struct {
	V      int        `json:"v"`
	Argon  argon      `json:"argon"`
	Keys   []guardKey `json:"keys"` // one for each computer where the folder has been opened
	Rescue slot       `json:"rescue"`
	Ring   []byte     `json:"ring"`
}

type guardKey struct {
	By  string `json:"by"`
	Box []byte `json:"box"`
}

const (
	guardFile    = "keys.json"
	noGuard      = "none"
	maxComputers = 8
)

var ErrRescue = errors.New("wrong_rescue")

var rescueAlphabet = base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").WithPadding(base32.NoPadding)

func newRescue() string {
	s := rescueAlphabet.EncodeToString(random(15))
	var parts []string
	for i := 0; i < len(s); i += 4 {
		parts = append(parts, s[i:i+4])
	}
	return strings.Join(parts, "-")
}

// cleanRescue forgives what people get wrong when they copy a code by hand.
func cleanRescue(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == 'O':
			return '0'
		case r == 'I' || r == 'L':
			return '1'
		case r >= '0' && r <= '9' || r >= 'A' && r <= 'Z':
			return r
		}
		return -1
	}, strings.ToUpper(s))
}

func (v *Vault) protect(key []byte) (guardKey, error) {
	if v.guard == nil {
		return guardKey{noGuard, append([]byte{}, key...)}, nil
	}
	box, err := v.guard.Protect(key)
	if err != nil {
		return guardKey{}, err
	}
	back, err := v.guard.Unprotect(box) // before trusting everything to it
	if err != nil || !bytes.Equal(back, key) {
		return guardKey{}, errors.New("guard_failed")
	}
	clear(back)
	return guardKey{v.guard.Name(), box}, nil
}

// mine finds the key that this computer can open.
func (v *Vault) mine(r *openRecord) (key []byte, by string) {
	for _, k := range r.Keys {
		switch {
		case k.By == noGuard && len(k.Box) == 32:
			return append([]byte{}, k.Box...), noGuard
		case v.guard != nil && k.By == v.guard.Name():
			if key, err := v.guard.Unprotect(k.Box); err == nil && len(key) == 32 {
				return key, k.By
			}
		}
	}
	return nil, ""
}

func (r *openRecord) ringWith(key []byte) (*keyring, error) {
	raw, err := newBox(key, "ring").open(r.Ring, []byte("ring"))
	if err != nil {
		return nil, err
	}
	defer clear(raw)
	var k keyring
	if json.Unmarshal(raw, &k) != nil || !k.ok() {
		return nil, ErrDamaged
	}
	return &k, nil
}

// loadOpen reads the keyring of a folder without password. A folder of version 2 kept it in clear:
// it is sealed now, and the old file is only destroyed when the new one was read back.
func (v *Vault) loadOpen() error {
	raw, err := os.ReadFile(filepath.Join(v.dir, guardFile))
	if err == nil {
		var r openRecord
		if json.Unmarshal(raw, &r) != nil || r.V != 3 || !r.Argon.valid() {
			return ErrDamaged
		}
		v.free = &r
		key, by := v.mine(&r)
		if key == nil {
			return nil // it came from another computer: the recovery code opens it
		}
		k, err := r.ringWith(key)
		if err != nil {
			return err
		}
		v.ring, v.key = k, key
		if by == noGuard && v.guard != nil { // the system can protect it now
			_ = v.saveOpen(k)
		}
		v.dropPlain(k)
		return nil
	}
	if !os.IsNotExist(err) {
		return err
	}
	raw, err = os.ReadFile(filepath.Join(v.dir, openFile))
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var k keyring
	if json.Unmarshal(raw, &k) != nil || !k.ok() {
		return ErrDamaged
	}
	v.ring = &k
	if err := v.saveOpen(&k); err != nil {
		v.plain = true // a read-only folder, for example: go on as before
		return nil
	}
	v.dropPlain(&k)
	return nil
}

// dropPlain destroys the readable keyring, once what replaces it was read from disk.
func (v *Vault) dropPlain(k *keyring) {
	path := filepath.Join(v.dir, openFile)
	old, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var plain keyring
	if json.Unmarshal(old, &plain) != nil || !bytes.Equal(plain.Seed, k.Seed) || !bytes.Equal(plain.Data, k.Data) {
		return // it belongs to someone else
	}
	raw, err := os.ReadFile(filepath.Join(v.dir, guardFile))
	var r openRecord
	if err != nil || json.Unmarshal(raw, &r) != nil {
		return
	}
	key, _ := v.mine(&r)
	if key == nil {
		return
	}
	if back, err := r.ringWith(key); err == nil && bytes.Equal(back.Seed, k.Seed) && bytes.Equal(back.Data, k.Data) {
		shred(path)
	}
}

// saveOpen stores the keyring for a folder without password.
func (v *Vault) saveOpen(k *keyring) error {
	if k.Rescue == "" {
		k.Rescue, k.Noted = newRescue(), false
	}
	r := openRecord{V: 3, Argon: argon{argonTime, argonMemory, argonThreads}}
	key := v.key
	if v.free != nil && key != nil {
		r = *v.free
		r.Keys = append([]guardKey{}, v.free.Keys...)
	} else {
		key = random(32)
		r.Rescue = v.wrapRescue(&r, k.Rescue, key)
	}
	have, by := v.mine(&r)
	clear(have)
	if have == nil || by == noGuard && v.guard != nil {
		mine, err := v.protect(key)
		if err != nil { // better a readable key than losing everything
			mine = guardKey{noGuard, append([]byte{}, key...)}
		}
		keep := []guardKey{mine}
		for _, x := range r.Keys {
			if x.By != noGuard && len(keep) < maxComputers {
				keep = append(keep, x)
			}
		}
		r.Keys = keep
	}
	raw, err := json.Marshal(k)
	if err != nil {
		return err
	}
	defer clear(raw)
	r.Ring = newBox(key, "ring").seal(raw, []byte("ring"))
	out, err := json.MarshalIndent(&r, "", " ")
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(v.dir, guardFile), out); err != nil {
		return err
	}
	v.free, v.key, v.plain = &r, key, false
	return nil
}

func (v *Vault) wrapRescue(r *openRecord, code string, key []byte) slot {
	s := slot{Salt: random(32)}
	root := r.Argon.root(cleanRescue(code), s.Salt)
	defer clear(root)
	s.Box = newBox(root, "rescue").seal(key, []byte("rescue"))
	return s
}

// OpenRescue opens a folder that came from another computer. From then on this one opens it alone.
func (v *Vault) OpenRescue(code string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring != nil {
		return nil
	}
	if v.free == nil {
		return ErrLocked
	}
	root := v.free.Argon.root(cleanRescue(code), v.free.Rescue.Salt)
	defer clear(root)
	key, err := newBox(root, "rescue").open(v.free.Rescue.Box, []byte("rescue"))
	if err != nil || len(key) != 32 {
		return ErrRescue
	}
	k, err := v.free.ringWith(key)
	if err != nil {
		return err
	}
	v.key = key
	if err := v.saveOpen(k); err != nil {
		v.key = nil
		return err
	}
	v.ring = k
	return nil
}

// Rescue is the recovery code, to be written on paper. It only exists without a password.
func (v *Vault) Rescue() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil || v.rec != nil {
		return ""
	}
	return v.ring.Rescue
}

// RescueNoted remembers that the person already kept the code.
func (v *Vault) RescueNoted() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return ErrLocked
	}
	if v.ring.Noted {
		return nil
	}
	old := *v.ring
	v.ring.Noted = true
	return v.keepRing(&old)
}

// guardedBy tells who protects the keys when there is no password.
func (v *Vault) guardedBy() string {
	if v.ring == nil || v.rec != nil || v.free == nil {
		return ""
	}
	if v.plain {
		return noGuard
	}
	for _, k := range v.free.Keys {
		if k.By == noGuard {
			return noGuard
		}
	}
	if v.guard == nil {
		return noGuard
	}
	return v.guard.Name()
}
