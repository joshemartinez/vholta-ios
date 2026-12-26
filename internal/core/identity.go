// Package core is Vholta's peer-to-peer engine. Every running copy of the app is an equal node:
// there is no server, no host and no hub.
package core

import (
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math/big"
	"strings"
	"sync"

	"golang.org/x/crypto/chacha20poly1305"
)

var (
	errBadKey  = errors.New("invalid public key")
	errBadBox  = errors.New("sealed message could not be opened")
	b64        = base64.RawURLEncoding
	b32        = base32.StdEncoding.WithPadding(base32.NoPadding)
	fieldPrime = func() *big.Int {
		p := new(big.Int).Lsh(big.NewInt(1), 255)
		return p.Sub(p, big.NewInt(19))
	}()
)

// Identity is a person's long-term key pair. The public key in hex is the user ID.
type Identity struct {
	ID   string
	pub  ed25519.PublicKey
	priv ed25519.PrivateKey
	box  *ecdh.PrivateKey

	mu     sync.Mutex
	shared map[string][32]byte
}

func NewIdentity() (*Identity, error) {
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, err
	}
	return IdentityFromSeed(seed)
}

func IdentityFromSeed(seed []byte) (*Identity, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, errBadKey
	}
	priv := ed25519.NewKeyFromSeed(seed)
	pub := priv.Public().(ed25519.PublicKey)
	h := sha512.Sum512(seed)
	h[0] &= 248
	h[31] &= 127
	h[31] |= 64
	box, err := ecdh.X25519().NewPrivateKey(h[:32])
	if err != nil {
		return nil, err
	}
	return &Identity{ID: hex.EncodeToString(pub), pub: pub, priv: priv, box: box, shared: map[string][32]byte{}}, nil
}

func (id *Identity) Seed() []byte { return id.priv.Seed() }

// Sign signs msg under a domain label so a signature made for one purpose is useless for another.
func (id *Identity) Sign(domain string, msg []byte) []byte {
	return ed25519.Sign(id.priv, signInput(domain, msg))
}

func signInput(domain string, msg []byte) []byte {
	buf := make([]byte, 0, len(domain)+5+len(msg))
	buf = append(buf, "vh2/"...)
	buf = append(buf, domain...)
	buf = append(buf, 0)
	return append(buf, msg...)
}

func Verify(userID, domain string, msg, sig []byte) bool {
	pub, err := parseUserID(userID)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return false
	}
	return ed25519.Verify(pub, signInput(domain, msg), sig)
}

func parseUserID(id string) (ed25519.PublicKey, error) {
	if len(id) != ed25519.PublicKeySize*2 || strings.ToLower(id) != id {
		return nil, errBadKey
	}
	raw, err := hex.DecodeString(id)
	if err != nil {
		return nil, errBadKey
	}
	return ed25519.PublicKey(raw), nil
}

func ValidUserID(id string) bool {
	_, err := parseUserID(id)
	return err == nil
}

// boxKeyOf maps an Ed25519 public key to its X25519 counterpart: u = (1+y)/(1-y) mod p.
func boxKeyOf(userID string) (*ecdh.PublicKey, error) {
	pub, err := parseUserID(userID)
	if err != nil {
		return nil, err
	}
	le := make([]byte, 32)
	for i := range le {
		le[i] = pub[31-i]
	}
	le[0] &= 0x7f
	y := new(big.Int).SetBytes(le)
	if y.Cmp(fieldPrime) >= 0 {
		return nil, errBadKey
	}
	one := big.NewInt(1)
	den := new(big.Int).Sub(one, y)
	den.Mod(den, fieldPrime)
	if den.Sign() == 0 {
		return nil, errBadKey
	}
	den.ModInverse(den, fieldPrime)
	num := new(big.Int).Add(one, y)
	u := num.Mul(num, den)
	u.Mod(u, fieldPrime)
	out := make([]byte, 32)
	u.FillBytes(out)
	for i, j := 0, 31; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return ecdh.X25519().NewPublicKey(out)
}

// SealTo encrypts plain so only userID can read it. The sender stays anonymous unless plain says so.
func SealTo(userID string, plain, aad []byte) ([]byte, error) {
	to, err := boxKeyOf(userID)
	if err != nil {
		return nil, err
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	secret, err := eph.ECDH(to)
	if err != nil {
		return nil, err
	}
	ephPub := eph.PublicKey().Bytes()
	aead, err := boxCipher(secret, ephPub, to.Bytes())
	if err != nil {
		return nil, err
	}
	return aead.Seal(ephPub, make([]byte, chacha20poly1305.NonceSize), plain, aad), nil
}

func (id *Identity) OpenBox(box, aad []byte) ([]byte, error) {
	if len(box) < 32+chacha20poly1305.Overhead {
		return nil, errBadBox
	}
	eph, err := ecdh.X25519().NewPublicKey(box[:32])
	if err != nil {
		return nil, errBadBox
	}
	secret, err := id.box.ECDH(eph)
	if err != nil {
		return nil, errBadBox
	}
	aead, err := boxCipher(secret, box[:32], id.box.PublicKey().Bytes())
	if err != nil {
		return nil, err
	}
	plain, err := aead.Open(nil, make([]byte, chacha20poly1305.NonceSize), box[32:], aad)
	if err != nil {
		return nil, errBadBox
	}
	return plain, nil
}

func boxCipher(secret, ephPub, toPub []byte) (interface {
	Seal(dst, nonce, plaintext, additionalData []byte) []byte
	Open(dst, nonce, ciphertext, additionalData []byte) ([]byte, error)
}, error) {
	salt := append(append([]byte{}, ephPub...), toPub...)
	key, err := hkdf.Key(sha256.New, secret, salt, "vh2/box", 32)
	if err != nil {
		return nil, err
	}
	return chacha20poly1305.New(key)
}

// SharedKey returns the secret two people share for a purpose, e.g. their direct-message space.
func (id *Identity) SharedKey(userID, purpose string) ([32]byte, error) {
	cacheKey := purpose + "|" + userID
	id.mu.Lock()
	if k, ok := id.shared[cacheKey]; ok {
		id.mu.Unlock()
		return k, nil
	}
	id.mu.Unlock()
	var out [32]byte
	to, err := boxKeyOf(userID)
	if err != nil {
		return out, err
	}
	secret, err := id.box.ECDH(to)
	if err != nil {
		return out, err
	}
	key, err := hkdf.Key(sha256.New, secret, nil, "vh2/shared/"+purpose, 32)
	if err != nil {
		return out, err
	}
	copy(out[:], key)
	id.mu.Lock()
	id.shared[cacheKey] = out
	id.mu.Unlock()
	return out, nil
}

// ShortTag is the friendly 4-digit-style tag shown next to a name (#A1B2).
func ShortTag(userID string) string {
	sum := sha256.Sum256([]byte("vh2/tag|" + userID))
	return strings.ToUpper(hex.EncodeToString(sum[:2]))
}

func randBytes(n int) []byte {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b
}

func randID(n int) string { return b64.EncodeToString(randBytes(n)) }

func deriveKey(secret []byte, label string) []byte {
	key, err := hkdf.Key(sha256.New, secret, nil, label, 32)
	if err != nil {
		panic(err)
	}
	return key
}

// sealKey encrypts with XChaCha20-Poly1305 and a random nonce, which is stored in front.
func sealKey(key, plain, aad []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	nonce := randBytes(chacha20poly1305.NonceSizeX)
	return aead.Seal(nonce, nonce, plain, aad), nil
}

func openKey(key, box, aad []byte) ([]byte, error) {
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	if len(box) < chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead {
		return nil, errBadBox
	}
	plain, err := aead.Open(nil, box[:chacha20poly1305.NonceSizeX], box[chacha20poly1305.NonceSizeX:], aad)
	if err != nil {
		return nil, errBadBox
	}
	return plain, nil
}
