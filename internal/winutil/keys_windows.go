//go:build windows

package winutil

import "strings"

// CanWatchKeys tells whether this system lets us know if a key is down while another program is in front.
const CanWatchKeys = true

var procGetAsyncKeyState = user32.NewProc("GetAsyncKeyState")

var keyCodes = map[string]int{
	"Backquote": 0xC0, "Minus": 0xBD, "Equal": 0xBB, "BracketLeft": 0xDB, "BracketRight": 0xDD, "Backslash": 0xDC, "IntlBackslash": 0xE2,
	"Semicolon": 0xBA, "Quote": 0xDE, "Comma": 0xBC, "Period": 0xBE, "Slash": 0xBF, "Space": 0x20, "Tab": 0x09, "Enter": 0x0D, "Backspace": 0x08,
	"CapsLock": 0x14, "ShiftLeft": 0xA0, "ShiftRight": 0xA1, "ControlLeft": 0xA2, "ControlRight": 0xA3, "AltLeft": 0xA4, "AltRight": 0xA5,
	"MetaLeft": 0x5B, "MetaRight": 0x5C, "ContextMenu": 0x5D, "Insert": 0x2D, "Delete": 0x2E, "Home": 0x24, "End": 0x23, "PageUp": 0x21, "PageDown": 0x22,
	"ArrowLeft": 0x25, "ArrowUp": 0x26, "ArrowRight": 0x27, "ArrowDown": 0x28, "PrintScreen": 0x2C, "ScrollLock": 0x91, "Pause": 0x13, "NumLock": 0x90,
	"NumpadAdd": 0x6B, "NumpadSubtract": 0x6D, "NumpadMultiply": 0x6A, "NumpadDivide": 0x6F, "NumpadDecimal": 0x6E, "NumpadEnter": 0x0D,
	"Mouse1": 0x04, "Mouse3": 0x05, "Mouse4": 0x06,
}

// KeyOf turns the name a browser gives to a key into the one of Windows, or 0.
func KeyOf(name string) int {
	if k := keyCodes[name]; k != 0 {
		return k
	}
	if r, ok := strings.CutPrefix(name, "Key"); ok && len(r) == 1 && r[0] >= 'A' && r[0] <= 'Z' {
		return int(r[0])
	}
	if r, ok := strings.CutPrefix(name, "Digit"); ok && len(r) == 1 && r[0] >= '0' && r[0] <= '9' {
		return int(r[0])
	}
	if r, ok := strings.CutPrefix(name, "Numpad"); ok && len(r) == 1 && r[0] >= '0' && r[0] <= '9' {
		return 0x60 + int(r[0]-'0')
	}
	if r, ok := strings.CutPrefix(name, "F"); ok && len(r) >= 1 && len(r) <= 2 {
		n := 0
		for _, c := range r {
			if c < '0' || c > '9' {
				return 0
			}
			n = n*10 + int(c-'0')
		}
		if n >= 1 && n <= 24 {
			return 0x6F + n
		}
	}
	return 0
}

// KeyDown tells whether a key is pressed right now, in whatever program.
func KeyDown(key int) bool {
	r, _, _ := procGetAsyncKeyState.Call(uintptr(key))
	return r&0x8000 != 0
}
