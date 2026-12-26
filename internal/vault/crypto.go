// Package vault keeps the identity, the conversations and the files of this device encrypted on
// disk, and opens them with a password, a PIN or nothing at all.
package vault

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha3"
	"errors"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"
)

// Scheme names the whole construction: a hybrid post-quantum key pair whose private half is wrapped
// with the password, and two independent ciphers over everything stored.
const Scheme = "ML-KEM-1024+X25519+Argon2id+SHA3-512+AES-256-GCM+XChaCha20-Poly1305"

const (
	argonTime    = 3
	argonMemory  = 64 << 10 // KiB
	argonThreads = 4

	aesNonce = 12
	xcNonce  = chacha20poly1305.NonceSizeX
	boxExtra = aesNonce + xcNonce + 32
)

var (
	ErrDamaged = errors.New("vault_damaged")
	ErrLocked  = errors.New("vault_locked")
	ErrWrong   = errors.New("wrong_password")
)

func random(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func derive(secret, salt []byte, info string) []byte {
	k, err := hkdf.Key(sha3.New512, secret, salt, info, 32)
	if err != nil {
		panic(err) // only possible with an absurd length
	}
	return k
}

// box seals with AES-256-GCM inside XChaCha20-Poly1305, with unrelated keys.
type box struct{ inner, outer cipher.AEAD }

func newBox(key []byte, label string) *box {
	a, x := derive(key, nil, label+"/aes-256-gcm"), derive(key, nil, label+"/xchacha20-poly1305")
	defer clear(a)
	defer clear(x)
	block, err := aes.NewCipher(a)
	if err != nil {
		panic(err)
	}
	inner, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	outer, err := chacha20poly1305.NewX(x)
	if err != nil {
		panic(err)
	}
	return &box{inner, outer}
}

func (b *box) seal(plain, aad []byte) []byte {
	out := make([]byte, aesNonce+xcNonce, len(plain)+boxExtra)
	copy(out, random(aesNonce+xcNonce))
	in := b.inner.Seal(nil, out[:aesNonce], plain, aad)
	return b.outer.Seal(out, out[aesNonce:aesNonce+xcNonce], in, append(aad[:len(aad):len(aad)], out[:aesNonce]...))
}

func (b *box) open(raw, aad []byte) ([]byte, error) {
	if len(raw) < boxExtra {
		return nil, ErrDamaged
	}
	in, err := b.outer.Open(nil, raw[aesNonce:aesNonce+xcNonce], raw[aesNonce+xcNonce:], append(aad[:len(aad):len(aad)], raw[:aesNonce]...))
	if err != nil {
		return nil, ErrDamaged
	}
	plain, err := b.inner.Open(in[:0], raw[:aesNonce], in, aad)
	if err != nil {
		return nil, ErrDamaged
	}
	return plain, nil
}

type argon struct {
	Time    uint32 `json:"time"`
	Memory  uint32 `json:"memory"`
	Threads uint8  `json:"threads"`
}

func (a argon) valid() bool {
	return a.Time > 0 && a.Time <= 20 && a.Memory >= 1024 && a.Memory <= 1<<20 && a.Threads > 0 && a.Threads <= 64
}

func (a argon) root(secret string, salt []byte) []byte {
	return argon2.IDKey([]byte(secret), salt, a.Time, a.Memory, a.Threads, 64)
}

// lock is a hybrid key pair with a secret already sent to it.
type lock struct {
	KEM []byte `json:"kem"`
	Eph []byte `json:"eph"`
}

func newLock() (l lock, private, master []byte, err error) {
	dk, err := mlkem.GenerateKey1024()
	if err != nil {
		return l, nil, nil, err
	}
	x, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return l, nil, nil, err
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return l, nil, nil, err
	}
	pq, ct := dk.EncapsulationKey().Encapsulate()
	classic, err := eph.ECDH(x.PublicKey())
	if err != nil {
		return l, nil, nil, err
	}
	l = lock{KEM: ct, Eph: eph.PublicKey().Bytes()}
	return l, append(dk.Bytes(), x.Bytes()...), l.combine(pq, classic), nil
}

func (l lock) combine(pq, classic []byte) []byte {
	secret := append(append([]byte{}, pq...), classic...)
	defer clear(secret)
	defer clear(pq)
	defer clear(classic)
	return derive(secret, append(append([]byte{}, l.KEM...), l.Eph...), "vholta-2/vault")
}

func (l lock) master(private []byte) ([]byte, error) {
	if len(private) != mlkem.SeedSize+32 {
		return nil, ErrDamaged
	}
	dk, err := mlkem.NewDecapsulationKey1024(private[:mlkem.SeedSize])
	if err != nil {
		return nil, ErrDamaged
	}
	pq, err := dk.Decapsulate(l.KEM)
	if err != nil {
		return nil, ErrDamaged
	}
	x, err := ecdh.X25519().NewPrivateKey(private[mlkem.SeedSize:])
	if err != nil {
		return nil, ErrDamaged
	}
	pub, err := ecdh.X25519().NewPublicKey(l.Eph)
	if err != nil {
		return nil, ErrDamaged
	}
	classic, err := x.ECDH(pub)
	if err != nil {
		return nil, ErrDamaged
	}
	return l.combine(pq, classic), nil
}
