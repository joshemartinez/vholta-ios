package release

import (
	"crypto/ed25519"
	"encoding/hex"
)

// publicKeys are the ones whose signature this program accepts. The private half never lives in
// the source: see cmd/vholta-sign. A second key can be added to replace the first one some day.
var publicKeys = []string{
	"867c4bcfbe73f5a4c2dda9efc310dce946781753b6826e6a77773b1728a40422",
}

func trusted() (out []ed25519.PublicKey) {
	for _, s := range publicKeys {
		if k, err := hex.DecodeString(s); err == nil && len(k) == ed25519.PublicKeySize {
			out = append(out, k)
		}
	}
	return out
}
