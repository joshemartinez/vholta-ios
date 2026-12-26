package winutil

import (
	"bytes"
	"testing"
)

func TestNormalizeIconID(t *testing.T) {
	cases := map[string]string{
		"":              "split-ring",
		"split-ring":    "split-ring",
		"05":            "split-ring",
		"unknown":       "split-ring",
		"twin-brackets": "twin-brackets",
		"07":            "twin-brackets",
		"TWIN-BRACKETS": "twin-brackets",
		"acoustic-core": "acoustic-core",
		"10":            "acoustic-core",
		"vholta-buddy":  "vholta-buddy",
		"buddy":         "vholta-buddy",
		"irc-terminal":  "irc-copper",
		"irc-green":     "irc-green",
		"IRC-AMBER":     "irc-amber",
		"irc-crimson":   "irc-crimson",
	}
	for in, want := range cases {
		if got := NormalizeIconID(in); got != want {
			t.Fatalf("NormalizeIconID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResolveAppIcon(t *testing.T) {
	cases := []struct{ icon, theme, want string }{
		{"irc-terminal", "kordus", "irc-copper"},
		{"irc-terminal", "", "irc-copper"},
		{"irc-terminal", "amber", "irc-amber"},
		{"irc-terminal", "green", "irc-green"},
		{"irc-terminal", "crimson", "irc-crimson"},
		{"vholta-buddy", "green", "vholta-buddy"},
		{"", "green", "split-ring"},
	}
	for _, c := range cases {
		if got := ResolveAppIcon(c.icon, c.theme); got != c.want {
			t.Fatalf("ResolveAppIcon(%q, %q) = %q, want %q", c.icon, c.theme, got, c.want)
		}
	}
}

func TestExtractICOFrameAllLogos(t *testing.T) {
	pngMagic := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	logos := []string{"split-ring", "vholta-buddy", "twin-brackets", "acoustic-core", "irc-copper", "irc-amber", "irc-green", "irc-crimson", "fallback-unknown"}
	sizes := []int{16, 32, 48, 128}

	for _, id := range logos {
		for _, sz := range sizes {
			frame := ExtractICOFrame(id, sz)
			if len(frame) < len(pngMagic) {
				t.Fatalf("ExtractICOFrame(%q, %d) returned %d bytes", id, sz, len(frame))
			}
			if !bytes.HasPrefix(frame, pngMagic) {
				t.Fatalf("ExtractICOFrame(%q, %d) did not return a PNG frame", id, sz)
			}
		}
	}
}
