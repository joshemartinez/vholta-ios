package vault

import (
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unicode/utf8"

	"acr/internal/core"
)

const (
	recordFile = "vault.json"   // password, PIN and the sealed keyring
	openFile   = "keyring.json" // how version 2 kept the keyring without password: readable
	dataFolder = "data"
	blobFolder = "files"

	maxPinTries = 5
	minPassword = 6
)

var (
	ErrPanic    = errors.New("wiped")
	ErrPinTries = errors.New("pin_blocked")
	ErrShort    = errors.New("password_short")
	ErrPin      = errors.New("pin_format")
	ErrSamePin  = errors.New("pin_same")
	ErrExists   = errors.New("vault_exists")
)

// keyring is everything that must never be readable by others.
type keyring struct {
	Seed   []byte `json:"seed"`
	Data   []byte `json:"data"`
	Device string `json:"device"`
	Onion  string `json:"onion,omitempty"`
	Host   string `json:"host,omitempty"` // the address that belongs to Onion
	Panic  bool   `json:"panic,omitempty"`
	Rescue string `json:"rescue,omitempty"` // the recovery code, only of use without password
	Noted  bool   `json:"noted,omitempty"`  // the person says it is written down
}

type slot struct {
	Salt []byte `json:"salt"`
	Box  []byte `json:"box"`
}

type record struct {
	V         int    `json:"v"`
	Scheme    string `json:"scheme"`
	Argon     argon  `json:"argon"`
	Lock      lock   `json:"lock"`
	Pass      slot   `json:"password"`
	Biometric []byte `json:"biometric,omitempty"`
	Pin       *slot  `json:"pin,omitempty"`
	PinLen    int    `json:"pinLen,omitempty"`
	Fails     int    `json:"fails,omitempty"`
	Panic     slot   `json:"check"` // always present, so its existence says nothing
	Ring      []byte `json:"ring"`
	Created   int64  `json:"created"`
}

type Vault struct {
	dir   string
	guard Guard

	mu     sync.Mutex
	ring   *keyring
	master []byte
	rec    *record
	free   *openRecord // without password
	key    []byte      // opens free
	plain  bool        // the keyring is still readable on disk
	logs   map[string]*journal
}

type State struct {
	New       bool   `json:"new"`
	Locked    bool   `json:"locked"`
	Password  bool   `json:"password"`
	Biometry  string `json:"biometry,omitempty"`
	Biometric bool   `json:"biometric,omitempty"`
	Pin       int    `json:"pin"` // how many digits, 0 without PIN
	PinDead   bool   `json:"pinDead,omitempty"`
	Panic     bool   `json:"panic"`

	Foreign bool   `json:"foreign,omitempty"` // it came from another computer: the recovery code opens it
	Guard   string `json:"guard,omitempty"`   // what protects the keys without password, or "none"
	Noted   bool   `json:"noted,omitempty"`   // the recovery code is written down
}

// Open looks at a data folder. Without a password the vault is ready at once. guard may be nil.
func Open(dir string, guard Guard) (*Vault, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	v := &Vault{dir: dir, guard: guard, logs: map[string]*journal{}}
	raw, err := os.ReadFile(filepath.Join(dir, recordFile))
	switch {
	case err == nil:
		var r record
		if err := json.Unmarshal(raw, &r); err != nil || r.V != 2 || !r.Argon.valid() {
			return nil, ErrDamaged
		}
		v.rec = &r
		for _, name := range []string{openFile, guardFile} { // left behind if we were interrupted
			if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
				shred(filepath.Join(dir, name))
			}
		}
		return v, nil
	case !os.IsNotExist(err):
		return nil, err
	}
	if err := v.loadOpen(); err != nil {
		return nil, err
	}
	return v, nil
}

func (k *keyring) ok() bool { return len(k.Seed) == 32 && len(k.Data) == 32 && k.Device != "" }

func (v *Vault) Dir() string { return v.dir }

func (v *Vault) State() State {
	v.mu.Lock()
	defer v.mu.Unlock()
	s := State{New: v.ring == nil && v.rec == nil && v.free == nil, Locked: v.ring == nil && v.rec != nil, Password: v.rec != nil,
		Foreign: v.ring == nil && v.rec == nil && v.free != nil, Guard: v.guardedBy()}
	if v.rec != nil && v.rec.Pin != nil {
		s.Pin, s.PinDead = v.rec.PinLen, v.rec.Fails >= maxPinTries
	}
	if guard, ok := v.guard.(biometricGuard); ok {
		s.Biometry = guard.Biometry()
		s.Biometric = v.rec != nil && len(v.rec.Biometric) != 0
	}
	if v.ring != nil {
		s.Panic, s.Noted = v.ring.Panic, v.ring.Noted
	}
	return s
}

// Create makes a new identity, or takes the given one.
func (v *Vault) Create(seed []byte) error { return v.CreateAs(seed, NewDevice()) }

// CreateAs is Create for a device whose name the others already know.
func (v *Vault) CreateAs(seed []byte, device string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring != nil || v.rec != nil || v.free != nil {
		return ErrExists
	}
	if len(seed) != 32 {
		seed = random(32)
	}
	k := &keyring{Seed: append([]byte{}, seed...), Data: random(32), Device: device}
	if err := v.saveOpen(k); err != nil {
		return err
	}
	v.ring = k
	return nil
}

// NewDevice is a name for a device that nobody has used.
func NewDevice() string { return hex.EncodeToString(random(8)) }

func (v *Vault) saveRecord(r *record) error {
	raw, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(v.dir, recordFile), raw); err != nil {
		return err
	}
	v.rec = r
	return nil
}

// saveRing stores the keyring again after it changed.
func (v *Vault) saveRing() error {
	if v.rec == nil {
		return v.saveOpen(v.ring)
	}
	r := *v.rec
	if err := v.sealRing(&r, v.ring, v.master); err != nil {
		return err
	}
	return v.saveRecord(&r)
}

func (v *Vault) sealRing(r *record, k *keyring, master []byte) error {
	raw, err := json.Marshal(k)
	if err != nil {
		return err
	}
	defer clear(raw)
	r.Ring = newBox(master, "ring").seal(raw, []byte("ring"))
	return nil
}

func (r *record) wrap(name, secret string, private []byte) slot {
	s := slot{Salt: random(32)}
	root := r.Argon.root(secret, s.Salt)
	defer clear(root)
	s.Box = newBox(root, name).seal(private, []byte(name))
	return s
}

func (r *record) unwrap(name, secret string, s *slot) ([]byte, error) {
	root := r.Argon.root(secret, s.Salt)
	defer clear(root)
	return newBox(root, name).open(s.Box, []byte(name))
}

func (r *record) isPanic(secret string) bool {
	root := r.Argon.root(secret, r.Panic.Salt)
	defer clear(root)
	return subtle.ConstantTimeCompare(derive(root, nil, "panic"), r.Panic.Box) == 1
}

func validPin(pin string) bool {
	if len(pin) < 4 || len(pin) > 8 {
		return false
	}
	for _, c := range pin {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// checkPassword returns the private half of the lock.
func (v *Vault) checkPassword(password string) ([]byte, error) {
	if v.rec == nil || password == "" {
		return nil, ErrWrong
	}
	private, err := v.rec.unwrap("password", password, &v.rec.Pass)
	if err != nil {
		return nil, ErrWrong
	}
	return private, nil
}

func (v *Vault) enter(private []byte) error {
	defer clear(private)
	master, err := v.rec.Lock.master(private)
	if err != nil {
		return err
	}
	raw, err := newBox(master, "ring").open(v.rec.Ring, []byte("ring"))
	if err != nil {
		return err
	}
	defer clear(raw)
	var k keyring
	if err := json.Unmarshal(raw, &k); err != nil || !k.ok() {
		return ErrDamaged
	}
	v.ring, v.master = &k, master
	if v.rec.Fails > 0 {
		r := *v.rec
		r.Fails = 0
		_ = v.saveRecord(&r)
	}
	return nil
}

// Unlock opens the vault with the password or the PIN. The panic PIN destroys everything.
func (v *Vault) Unlock(secret string, isPin bool) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring != nil {
		return nil
	}
	if v.rec == nil {
		return ErrLocked
	}
	if validPin(secret) && v.rec.isPanic(secret) {
		v.wipe()
		return ErrPanic
	}
	if !isPin {
		private, err := v.checkPassword(secret)
		if err != nil {
			return err
		}
		return v.enter(private)
	}
	if v.rec.Pin == nil || v.rec.Fails >= maxPinTries {
		return ErrPinTries
	}
	private, err := v.rec.unwrap("pin", secret, v.rec.Pin)
	if err != nil {
		r := *v.rec
		r.Fails++ // on disk, so closing the app does not give more tries
		_ = v.saveRecord(&r)
		if r.Fails >= maxPinTries {
			return ErrPinTries
		}
		return ErrWrong
	}
	return v.enter(private)
}

// Lock forgets the keys. The engine must be closed before.
func (v *Vault) Lock() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.rec == nil || v.ring == nil {
		return false
	}
	v.forget()
	return true
}

func (v *Vault) forget() {
	for _, l := range v.logs {
		_ = l.Close()
	}
	v.logs = map[string]*journal{}
	if v.ring != nil {
		clear(v.ring.Seed)
		clear(v.ring.Data)
		v.ring = nil
	}
	clear(v.master)
	v.master = nil
}

// SetPassword adds a password or changes it. The PIN has to be chosen again.
func (v *Vault) SetPassword(current, next string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return ErrLocked
	}
	if utf8.RuneCountInString(next) < minPassword {
		return ErrShort
	}
	if v.rec != nil {
		private, err := v.checkPassword(current)
		if err != nil {
			return err
		}
		clear(private)
	}
	l, private, master, err := newLock()
	if err != nil {
		return err
	}
	defer clear(private)
	r := &record{V: 2, Scheme: Scheme, Argon: argon{argonTime, argonMemory, argonThreads}, Lock: l, Created: time.Now().Unix(),
		Panic: slot{random(32), random(32)}}
	r.Pass = r.wrap("password", next, private)
	k := *v.ring
	k.Panic = false
	if err := v.sealRing(r, &k, master); err != nil {
		return err
	}
	old := v.rec
	if err := v.saveRecord(r); err != nil {
		return err
	}
	v.dropBiometric(old)
	v.ring, v.master = &k, master
	v.dropOpen()
	return nil
}

// dropOpen forgets the way in without password.
func (v *Vault) dropOpen() {
	clear(v.key)
	v.free, v.key, v.plain = nil, nil, false
	for _, name := range []string{openFile, guardFile} {
		if _, err := os.Stat(filepath.Join(v.dir, name)); err == nil {
			shred(filepath.Join(v.dir, name))
		}
	}
}

// RemovePassword leaves the keys in the hands of the system.
func (v *Vault) RemovePassword(current string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return ErrLocked
	}
	if v.rec == nil {
		return nil
	}
	private, err := v.checkPassword(current)
	if err != nil {
		return err
	}
	clear(private)
	k := *v.ring
	k.Panic = false
	if err := v.saveOpen(&k); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(v.dir, recordFile)); err != nil {
		return err
	}
	v.dropBiometric(v.rec)
	v.ring, v.rec, v.master = &k, nil, nil
	return nil
}

func (v *Vault) SetPin(password, pin string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return ErrLocked
	}
	if pin != "" && !validPin(pin) {
		return ErrPin
	}
	private, err := v.checkPassword(password)
	if err != nil {
		return err
	}
	defer clear(private)
	r := *v.rec
	r.Fails = 0
	if pin == "" {
		r.Pin, r.PinLen = nil, 0
		return v.saveRecord(&r)
	}
	if r.isPanic(pin) {
		return ErrSamePin
	}
	s := r.wrap("pin", pin, private)
	r.Pin, r.PinLen = &s, len(pin)
	return v.saveRecord(&r)
}

// SetPanic chooses the PIN that destroys everything when it is typed to unlock.
func (v *Vault) SetPanic(password, pin string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return ErrLocked
	}
	if pin != "" && !validPin(pin) {
		return ErrPin
	}
	private, err := v.checkPassword(password)
	if err != nil {
		return err
	}
	clear(private)
	r := *v.rec
	r.Panic = slot{random(32), random(32)}
	if pin != "" {
		if pin == password {
			return ErrSamePin
		}
		if r.Pin != nil {
			if private, err := r.unwrap("pin", pin, r.Pin); err == nil {
				clear(private)
				return ErrSamePin
			}
		}
		root := r.Argon.root(pin, r.Panic.Salt)
		r.Panic.Box = derive(root, nil, "panic")
	}
	k := *v.ring
	k.Panic = pin != ""
	if err := v.sealRing(&r, &k, v.master); err != nil {
		return err
	}
	if err := v.saveRecord(&r); err != nil {
		return err
	}
	v.ring = &k
	return nil
}

// Wipe destroys the keys first, so whatever cannot be erased is already unreadable.
func (v *Vault) Wipe() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.wipe()
}

func (v *Vault) wipe() {
	v.forget()
	v.dropBiometric(v.rec)
	v.rec = nil
	shred(filepath.Join(v.dir, recordFile))
	v.dropOpen()
	list, _ := os.ReadDir(v.dir)
	for _, e := range list {
		p := filepath.Join(v.dir, e.Name())
		if e.IsDir() {
			_ = os.RemoveAll(p) // encrypted, or remade when needed
		} else {
			shred(p)
		}
	}
}

func (v *Vault) Identity() (*core.Identity, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return nil, ErrLocked
	}
	return core.IdentityFromSeed(v.ring.Seed)
}

func (v *Vault) Device() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return ""
	}
	return v.ring.Device
}

// OnionKey is the key of our Tor address.
func (v *Vault) OnionKey() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return ""
	}
	return v.ring.Onion
}

func (v *Vault) SetOnionKey(key string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return ErrLocked
	}
	if v.ring.Onion == key {
		return nil
	}
	old := *v.ring
	v.ring.Onion, v.ring.Host = key, ""
	return v.keepRing(&old)
}

func (v *Vault) keepRing(old *keyring) error {
	err := v.saveRing()
	if err != nil {
		v.ring = old
	}
	return err
}

// OnionName is our Tor address, known even before Tor starts.
func (v *Vault) OnionName() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return ""
	}
	return v.ring.Host
}

func (v *Vault) SetOnionName(host string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.ring == nil {
		return ErrLocked
	}
	if v.ring.Host == host {
		return nil
	}
	old := *v.ring
	v.ring.Host = host
	return v.keepRing(&old)
}

// Check tells whether the password is right.
func (v *Vault) Check(password string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	private, err := v.checkPassword(password)
	clear(private)
	return err
}
