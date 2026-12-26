//go:build windows

package winutil

import "testing"

func TestKeyOf(t *testing.T) {
	for name, want := range map[string]int{"KeyV": 'V', "Digit5": '5', "F1": 0x70, "F13": 0x7C, "F24": 0x87, "Numpad7": 0x67, "ControlLeft": 0xA2, "Mouse4": 6,
		"": 0, "F": 0, "F25": 0, "Key": 0, "Keyé": 0, "Numpad77": 0, "Fx": 0} {
		if got := KeyOf(name); got != want {
			t.Errorf("%q: %#x, want %#x", name, got, want)
		}
	}
	_ = KeyDown(KeyOf("F24"))
}
