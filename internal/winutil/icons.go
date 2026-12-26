package winutil

import (
	"embed"
	"encoding/binary"
	"strings"
)

//go:embed icons/*.ico
var embeddedIcons embed.FS

// NormalizeIconID maps any unknown icon ID safely to the default "split-ring" logo.
func NormalizeIconID(iconID string) string {
	switch strings.ToLower(strings.TrimSpace(iconID)) {
	case "vholta-buddy", "buddy", "modern":
		return "vholta-buddy"
	case "twin-brackets", "07":
		return "twin-brackets"
	case "acoustic-core", "10":
		return "acoustic-core"
	case "irc-copper", "irc-terminal", "irc", "irc-kordus":
		return "irc-copper"
	case "irc-amber":
		return "irc-amber"
	case "irc-green":
		return "irc-green"
	case "irc-crimson":
		return "irc-crimson"
	default:
		return "split-ring"
	}
}

// ResolveAppIcon turns a saved logo choice into the embedded icon file to show.
// "irc-terminal" is drawn in the phosphor colour of the active terminal theme.
func ResolveAppIcon(appIcon, theme string) string {
	if strings.EqualFold(strings.TrimSpace(appIcon), "irc-terminal") {
		switch strings.ToLower(strings.TrimSpace(theme)) {
		case "amber":
			return "irc-amber"
		case "green":
			return "irc-green"
		case "crimson":
			return "irc-crimson"
		default:
			return "irc-copper"
		}
	}
	return NormalizeIconID(appIcon)
}

// ExtractICOFrame parses an embedded multi-resolution ICO file and returns the PNG payload
// whose dimension best matches desiredSize (e.g., 48 for Taskbar/Alt+Tab, 16 or 32 for Tray).
func ExtractICOFrame(iconID string, desiredSize int) []byte {
	id := NormalizeIconID(iconID)
	raw, err := embeddedIcons.ReadFile("icons/" + id + ".ico")
	if err != nil || len(raw) < 6 {
		return nil
	}
	count := int(binary.LittleEndian.Uint16(raw[4:6]))
	if count <= 0 || len(raw) < 6+count*16 {
		return nil
	}

	var best []byte
	bestDiff := 1 << 30
	for i := 0; i < count; i++ {
		ent := raw[6+i*16 : 6+(i+1)*16]
		w := int(ent[0])
		if w == 0 {
			w = 256
		}
		size := int(binary.LittleEndian.Uint32(ent[8:12]))
		offset := int(binary.LittleEndian.Uint32(ent[12:16]))
		if offset < 0 || size <= 0 || offset+size > len(raw) {
			continue
		}
		diff := w - desiredSize
		if diff < 0 {
			diff = -diff
		}
		if diff < bestDiff {
			bestDiff = diff
			best = raw[offset : offset+size]
		}
	}
	return best
}
