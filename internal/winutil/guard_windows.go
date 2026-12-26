//go:build windows

package winutil

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// Guard keeps small secrets with DPAPI: only this Windows user on this computer can read them.
type Guard struct{}

func (Guard) Name() string { return "windows" }

var guardSalt = []byte("vholta-3/keys")

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func take(d *windows.DataBlob) []byte {
	if d.Data == nil {
		return nil
	}
	in := unsafe.Slice(d.Data, d.Size)
	out := append([]byte{}, in...)
	clear(in)
	_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(d.Data)))
	return out
}

func (Guard) Protect(secret []byte) ([]byte, error) {
	name, _ := windows.UTF16PtrFromString("Vholta")
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob(secret), name, blob(guardSalt), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return take(&out), nil
}

func (Guard) Unprotect(box []byte) ([]byte, error) {
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(box), nil, blob(guardSalt), 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return nil, err
	}
	return take(&out), nil
}
