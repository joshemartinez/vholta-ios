//go:build windows

package winutil

import (
	"bytes"
	"testing"
)

func TestGuard(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	box, err := Guard{}.Protect(secret)
	if err != nil || bytes.Contains(box, secret) {
		t.Fatal(err)
	}
	if back, err := (Guard{}).Unprotect(box); err != nil || !bytes.Equal(back, secret) {
		t.Fatal(back, err)
	}
	box[len(box)-1] ^= 1
	if _, err := (Guard{}).Unprotect(box); err == nil {
		t.Fatal("a changed box opened")
	}
}
