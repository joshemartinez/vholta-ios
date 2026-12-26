package nearby

import (
	"fmt"
	"net"
)

// CompanyID marks our Bluetooth announcements among the others: 0xFFFF is the one reserved for
// uses without a registered company.
const CompanyID uint16 = 0xFFFF

// Proximity turns a signal strength into near, mid or far.
func Proximity(rssi int) string {
	switch {
	case rssi == 0:
		return ""
	case rssi >= -62:
		return "near"
	case rssi >= -78:
		return "mid"
	}
	return "far"
}

// FormatBTAddr writes a 48-bit address as AA:BB:CC:DD:EE:FF.
func FormatBTAddr(a uint64) string {
	if a == 0 {
		return ""
	}
	return fmt.Sprintf("%02X:%02X:%02X:%02X:%02X:%02X", byte(a>>40), byte(a>>32), byte(a>>24), byte(a>>16), byte(a>>8), byte(a))
}

func ParseBTAddr(s string) (uint64, error) {
	hw, err := net.ParseMAC(s)
	if err != nil || len(hw) != 6 {
		return 0, fmt.Errorf("invalid bluetooth address: %q", s)
	}
	var out uint64
	for _, b := range hw {
		out = out<<8 | uint64(b)
	}
	return out, nil
}

// lowestPSM is where the channels of Bluetooth Low Energy begin; the classic ones end at 30.
const lowestPSM = 128
