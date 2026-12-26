package vault

import (
	"encoding/hex"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Old is what can be brought from the first version of Vholta. Its folder is only read.
type Old struct {
	Dir     string      `json:"dir"`
	Name    string      `json:"name"`
	Color   string      `json:"color"`
	Avatar  string      `json:"avatar"`
	Bio     string      `json:"bio"`
	Friends []OldFriend `json:"friends"`
	Look    OldLook     `json:"look"`

	Seed  []byte `json:"-"`
	Onion string `json:"-"`
}

type OldFriend struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Onion string `json:"onion,omitempty"`
}

type OldLook struct {
	Language   string `json:"language"`
	Style      string `json:"uiStyle"`
	Theme      string `json:"theme"`
	Appearance string `json:"themeAppearance"`
	Icon       string `json:"appIcon"`
	BridgeMode string `json:"torBridgeMode"`
	Bridges    string `json:"torCustomBridges"`
}

// ReadOld looks for a version 1 profile in dir.
func ReadOld(dir string) *Old {
	var id struct {
		Private string `json:"privateKeyHex"`
		Public  string `json:"publicKeyHex"`
	}
	raw, err := os.ReadFile(filepath.Join(dir, "identity.json"))
	if err != nil || json.Unmarshal(raw, &id) != nil {
		return nil
	}
	key, err := hex.DecodeString(id.Private)
	if err != nil || len(key) != 64 || hex.EncodeToString(key[32:]) != id.Public {
		return nil
	}
	o := &Old{Dir: dir, Seed: key[:32], Friends: []OldFriend{}}
	var p struct {
		Username, Color, Avatar, Bio string
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "profile.json")); err == nil && json.Unmarshal(raw, &p) == nil {
		o.Name, o.Color, o.Avatar, o.Bio = p.Username, p.Color, p.Avatar, p.Bio
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil {
		_ = json.Unmarshal(raw, &o.Look)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "tor-onion.key")); err == nil {
		if s := strings.TrimSpace(string(raw)); strings.HasPrefix(s, "ED25519-V3:") {
			o.Onion = s
		}
	}
	var f struct {
		Owner    string `json:"owner"`
		Contacts map[string]struct {
			Identity struct {
				Key    string   `json:"key"`
				Routes []string `json:"routes"`
			} `json:"identity"`
			Friends bool `json:"friends"`
		} `json:"contacts"`
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "friends.json")); err == nil && json.Unmarshal(raw, &f) == nil && f.Owner == id.Public {
		for _, c := range f.Contacts {
			if !c.Friends {
				continue
			}
			x := OldFriend{ID: c.Identity.Key}
			for _, r := range c.Identity.Routes {
				if u, err := url.Parse(r); err == nil && strings.HasSuffix(u.Hostname(), ".onion") {
					x.Onion = u.Hostname()
				}
			}
			o.Friends = append(o.Friends, x)
		}
		sort.Slice(o.Friends, func(i, j int) bool { return o.Friends[i].ID < o.Friends[j].ID })
	}
	return o
}

// OldFolders are the places where the first version may have left its data.
func OldFolders(exeDir string) []string {
	var out []string
	for _, base := range []string{exeDir, filepath.Dir(exeDir), filepath.Join(filepath.Dir(exeDir), "portable")} {
		for _, name := range []string{"cr-data", "vholta-data", "acr-data"} {
			out = append(out, filepath.Join(base, name))
		}
	}
	return out
}
