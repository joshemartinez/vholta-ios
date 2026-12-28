package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"acr/internal/tor"
	"acr/internal/vault"
)

// Settings are the preferences of this computer. They are readable without the password because
// the lock screen needs them, so nothing about people or conversations goes here.
type Settings struct {
	Language   string `json:"language"`   // "", en, es, zh, ru
	Style      string `json:"style"`      // vholta, modern, retro, irc
	Theme      string `json:"theme"`      // color theme
	Appearance string `json:"appearance"` // dark, light, soft, system
	AppIcon    string `json:"appIcon"`
	FontSize   int    `json:"fontSize"`
	Compact    bool   `json:"compact"`
	Timestamps bool   `json:"timestamps"`
	Scanlines  string `json:"scanlines"` // off, subtle, crt
	Motion     bool   `json:"motion"`

	Sound     bool    `json:"sound"`
	Volume    float64 `json:"volume"`
	KeySound  bool    `json:"keySound"`
	KeyPack   string  `json:"keyPack"`
	ClickPack string  `json:"clickPack"`
	Clicks    bool    `json:"clicks"`
	Lofi      bool    `json:"lofi"`

	Notify        bool `json:"notify"`
	NotifyText    bool `json:"notifyText"` // show what the message says
	AutoAway      int  `json:"autoAway"`   // minutes, 0 never
	AutoLock      int  `json:"autoLock"`
	AutoDownload  int  `json:"autoDownload"` // MB of pictures downloaded without asking
	AutoPlayVoice bool `json:"autoPlayVoice"`

	OnTop   bool    `json:"onTop"`
	Opacity float64 `json:"opacity"`
	Tray    bool    `json:"tray"`

	Tor         bool   `json:"tor"`
	TorKeep     bool   `json:"torKeep"` // same .onion every time
	TorOnly     bool   `json:"torOnly"` // never show our address to anyone
	TorBridges  string `json:"torBridges"`
	TorCustom   string `json:"torCustom"`
	TorBinary   string `json:"torBinary"`
	Direct      bool   `json:"direct"`      // friends may see our internet address
	DirectAsked bool   `json:"directAsked"` // it only counts after answering the question
	PublicAddr  string `json:"publicAddr"`
	Port        int    `json:"port"`
	LAN         bool   `json:"lan"`
	LANAuto     bool   `json:"lanAuto"`
	Bluetooth   bool   `json:"bluetooth"`
	BTAuto      bool   `json:"btAuto"`
	Relay       bool   `json:"relay"`     // carry sealed packets for others
	Visible     bool   `json:"visible"`   // strangers nearby can see our name
	KeepFiles   bool   `json:"keepFiles"` // keep sealed files for friends who are away
	Updates     bool   `json:"updates"`   // receive signed versions from friends and pass them on
	DeviceName  string `json:"deviceName"`
	Mic         string `json:"mic"`
	Speaker     string `json:"speaker"`
	Camera      string `json:"camera"`
	NoiseFilter bool   `json:"noiseFilter"`
	EchoFilter  bool   `json:"echoFilter"`
	AutoGain    bool   `json:"autoGain"`
	PushToTalk  string `json:"pushToTalk"` // key, empty for open mic
	PrivateCall bool   `json:"privateCall"`

	LinkPreview string  `json:"linkPreview"` // ask, auto, off
	GlobalKeys  bool    `json:"globalKeys"`  // the keys of a call also work inside other programs
	MuteKey     string  `json:"muteKey"`
	DeepFilter  bool    `json:"deepFilter"` // our own noise filter, besides the one of the system
	BoardVolume float64 `json:"boardVolume"`
	CallRelay   string  `json:"callRelay"` // auto, always, off: calls through a node or a member
	LendRelay   bool    `json:"lendRelay"` // pass on the sealed calls of our communities
}

func defaultSettings() Settings {
	return Settings{Style: "vholta", Theme: "kordus", Appearance: "dark", AppIcon: "split-ring", FontSize: 15, Scanlines: "off", Motion: true,
		Sound: true, Volume: 0.55, KeySound: false, KeyPack: "hi75", Clicks: false, ClickPack: "mx-master-3",
		Notify: true, NotifyText: true, AutoAway: 10, AutoDownload: 8, Opacity: 1, Tray: true,
		Tor: true, TorKeep: true, TorBridges: "auto", Port: 7745, LAN: true, LANAuto: true, Bluetooth: true, BTAuto: true, Relay: true, KeepFiles: true, Updates: true,
		NoiseFilter: true, EchoFilter: true, AutoGain: true,
		LinkPreview: "ask", GlobalKeys: true, DeepFilter: true, BoardVolume: 0.6, CallRelay: "auto", LendRelay: true}
}

func oneOf(v, def string, all ...string) string {
	for _, x := range all {
		if v == x {
			return v
		}
	}
	return def
}

func between(v, lo, hi, def int) int {
	if v < lo || v > hi {
		return def
	}
	return v
}

func (s Settings) clean() Settings {
	d := defaultSettings()
	s.Language = oneOf(s.Language, "", "en", "es", "zh", "ru")
	if runtime.GOOS == "ios" || runtime.GOOS == "android" {
		s.Style = d.Style
	} else {
		s.Style = oneOf(s.Style, d.Style, "vholta", "modern", "retro", "irc")
	}
	s.Appearance = oneOf(s.Appearance, d.Appearance, "dark", "light", "soft", "system")
	s.Scanlines = oneOf(s.Scanlines, d.Scanlines, "off", "subtle", "crt")
	s.LinkPreview = oneOf(s.LinkPreview, d.LinkPreview, "ask", "auto", "off")
	s.CallRelay = oneOf(s.CallRelay, d.CallRelay, "auto", "always", "off")
	if s.BoardVolume < 0 || s.BoardVolume > 1 {
		s.BoardVolume = d.BoardVolume
	}
	s.FontSize = between(s.FontSize, 11, 22, d.FontSize)
	s.AutoAway = between(s.AutoAway, 0, 600, d.AutoAway)
	s.AutoLock = between(s.AutoLock, 0, 600, 0)
	s.AutoDownload = between(s.AutoDownload, 0, 512, d.AutoDownload)
	s.Port = between(s.Port, 1024, 65535, d.Port)
	if s.Theme == "" {
		s.Theme = d.Theme
	}
	if s.AppIcon == "" {
		s.AppIcon = d.AppIcon
	}
	if s.Opacity < 0.45 || s.Opacity > 1 {
		s.Opacity = 1
	}
	if s.Volume < 0 || s.Volume > 1 {
		s.Volume = d.Volume
	}
	s.TorBridges = tor.NormalizeBridgeMode(s.TorBridges)
	s.PublicAddr = strings.TrimSpace(s.PublicAddr)
	s.DeviceName = strings.TrimSpace(s.DeviceName)
	if r := []rune(s.DeviceName); len(r) > 40 {
		s.DeviceName = string(r[:40])
	}
	if !s.DirectAsked { // version 2 had it on without asking
		s.Direct = false
	}
	return s
}

func (a *App) settingsPath() string { return filepath.Join(a.dir, "settings.json") }

func (a *App) loadSettings() Settings {
	s := defaultSettings()
	if raw, err := os.ReadFile(a.settingsPath()); err == nil {
		_ = json.Unmarshal(raw, &s)
	}
	return s.clean()
}

func saveSettings(path string, s Settings) error {
	raw, err := json.MarshalIndent(s, "", " ")
	if err != nil {
		return err
	}
	return vault.WriteFile(path, raw)
}
