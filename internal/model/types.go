package model

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// User represents a connected participant in ACR.
type User struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	Tripcode    string `json:"tripcode,omitempty"`
	Color       string `json:"color"`
	Avatar      string `json:"avatar"`
	Status      string `json:"status"`             // "online" | "away" | "busy"
	Role        string `json:"role,omitempty"`     // "" | "host" | "op"
	RolePipe    string `json:"rolePipe,omitempty"` // optional hex color for leading '|' badge
	CardTint    string `json:"cardTint,omitempty"` // "" | "crimson" | "amber" | "emerald" | "cobalt"
	Bio         string `json:"bio,omitempty"`
	RoomID      string `json:"roomId"`
	ConnectedAt int64  `json:"connectedAt"`
	IsOp        bool   `json:"isOp,omitempty"`
	MutedUntil  int64  `json:"mutedUntil,omitempty"`
	PubKey      string `json:"pubKey,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	E2EEPubKey  string `json:"e2eePubKey,omitempty"`
	ViaMesh     bool   `json:"viaMesh,omitempty"`
}

// PinnedMessage represents a pinned notice inside a room.
type PinnedMessage struct {
	ID        string `json:"id"`
	Text      string `json:"text"`
	By        string `json:"by"`
	Timestamp int64  `json:"timestamp"`
}

// SavedServer is a user-bookmarked Vholta node for 1-click switching.
type SavedServer struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Passcode string `json:"passcode,omitempty"`
	Color    string `json:"color,omitempty"`
}

// TrustedContact records a user's manually verified cryptographic fingerprint.
type TrustedContact struct {
	Fingerprint string `json:"fingerprint"`
	PubKey      string `json:"pubKey,omitempty"`
	Alias       string `json:"alias"`
	VerifiedAt  int64  `json:"verifiedAt"`
}

// GlobalSearchHit represents a single match returned by cross-room / DM search.
type GlobalSearchHit struct {
	Scope    string  `json:"scope"` // "room" | "dm"
	RoomID   string  `json:"roomId,omitempty"`
	RoomName string  `json:"roomName,omitempty"`
	PeerName string  `json:"peerName,omitempty"`
	Message  Message `json:"message"`
}

// Room represents a chat channel.
type Room struct {
	ID             string          `json:"id"`
	Name           string          `json:"name"`
	Topic          string          `json:"topic"`
	Category       string          `json:"category"` // "pinned" | "core" | "sub" | "lang" | "custom"
	ReadOnly       bool            `json:"readOnly,omitempty"`
	Order          int             `json:"order"`
	UserCount      int             `json:"userCount"`
	Ephemeral      bool            `json:"ephemeral,omitempty"`
	TTLMins        int             `json:"ttlMins,omitempty"`
	Encrypted      bool            `json:"encrypted,omitempty"`
	E2EESalt       string          `json:"e2eeSalt,omitempty"`
	Locked         bool            `json:"locked,omitempty"`
	PasscodeHash   string          `json:"passcodeHash,omitempty"`
	CreatorID      string          `json:"creatorId,omitempty"`
	CreatorTrip    string          `json:"creatorTrip,omitempty"`
	PinnedID       string          `json:"pinnedId,omitempty"`
	PinnedText     string          `json:"pinnedText,omitempty"`
	PinnedBy       string          `json:"pinnedBy,omitempty"`
	PinnedMessages []PinnedMessage `json:"pinnedMessages,omitempty"`
	VoiceCount     int             `json:"voiceCount,omitempty"`
	Mesh           bool            `json:"mesh,omitempty"`
}

// FileAttachment describes an uploaded file shared in a room.
type FileAttachment struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Size int64  `json:"size"`
	Mime string `json:"mime"`
	URL  string `json:"url"`
}

// Message represents a single line/event in a room feed.
type Message struct {
	ID              string              `json:"id"`
	RoomID          string              `json:"roomId"`
	Kind            string              `json:"kind"` // "chat" | "system" | "action" | "whisper" | "roll" | "image" | "file"
	UserID          string              `json:"userId,omitempty"`
	Username        string              `json:"username,omitempty"`
	Tripcode        string              `json:"tripcode,omitempty"`
	Color           string              `json:"color,omitempty"`
	RolePipe        string              `json:"rolePipe,omitempty"`
	Content         string              `json:"content"`
	ImageData       string              `json:"imageData,omitempty"`
	AudioData       string              `json:"audioData,omitempty"`
	AudioDurationMs int                 `json:"audioDurationMs,omitempty"`
	File            *FileAttachment     `json:"file,omitempty"`
	TargetID        string              `json:"targetId,omitempty"`
	TargetName      string              `json:"targetName,omitempty"`
	ReplyToID       string              `json:"replyToId,omitempty"`
	ReplyToUser     string              `json:"replyToUser,omitempty"`
	ReplyToText     string              `json:"replyToText,omitempty"`
	Encrypted       bool                `json:"encrypted,omitempty"`
	EditedAt        int64               `json:"editedAt,omitempty"`
	Deleted         bool                `json:"deleted,omitempty"`
	Reactions       map[string][]string `json:"reactions,omitempty"`
	ExpiresAt       int64               `json:"expiresAt,omitempty"`
	AuthorPubKey    string              `json:"authorPubKey,omitempty"`
	AuthorFP        string              `json:"authorFp,omitempty"`
	Signature       string              `json:"signature,omitempty"`
	Verified        bool                `json:"verified,omitempty"`
	Timestamp       int64               `json:"timestamp"`
}

// Profile is the local user's anonymous identity stored in acr-data/profile.json.
type Profile struct {
	UserID     string `json:"userId"`
	Username   string `json:"username"`
	TripSecret string `json:"tripSecret,omitempty"`
	Color      string `json:"color"`
	Avatar     string `json:"avatar"`
	Status     string `json:"status"`
	RolePipe   string `json:"rolePipe,omitempty"`
	CardTint   string `json:"cardTint,omitempty"`
	Bio        string `json:"bio"`
}

// DisplayTripcode derives a deterministic anonymous tripcode (!xxxxxx) from TripSecret.
func (p Profile) DisplayTripcode() string {
	return ComputeTripcode(p.TripSecret)
}

// SplitNameAndTrip splits "Name#secret" into ("Name", "!tripcode", "secret").
func SplitNameAndTrip(input string) (name string, tripcode string, secret string) {
	input = strings.TrimSpace(input)
	if idx := strings.Index(input, "#"); idx >= 0 {
		name = strings.TrimSpace(input[:idx])
		secret = input[idx+1:]
		if name == "" {
			name = "Anon"
		}
		if secret != "" {
			tripcode = ComputeTripcode(secret)
		}
		return name, tripcode, secret
	}
	return input, "", ""
}

// ComputeTripcode computes a compact 7-char deterministic tripcode (!Ab12Cd).
func ComputeTripcode(secret string) string {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("acr-anon-trip-v1:" + secret))
	enc := base64.RawURLEncoding.EncodeToString(sum[:])
	if len(enc) > 6 {
		enc = enc[:6]
	}
	return "!" + enc
}

// HashRoomPasscode returns a SHA-256 hex digest for a room passcode.
func HashRoomPasscode(passcode string) string {
	p := strings.TrimSpace(passcode)
	if p == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("acr-room-pass-v1:" + p))
	return hex.EncodeToString(sum[:])
}

// Settings holds local portable app preferences stored in acr-data/settings.json.
type Settings struct {
	Language             string        `json:"language"`        // "" (auto) | "en" | "es" | "zh" | "ru"
	UIStyle              string        `json:"uiStyle"`         // "retro" | "modern" | "irc"
	AppIcon              string        `json:"appIcon"`         // "split-ring" | "vholta-buddy" | "twin-brackets" | "acoustic-core" | "irc-terminal"
	Theme                string        `json:"theme"`           // Built-in color theme ID
	ThemeAppearance      string        `json:"themeAppearance"` // "dark" | "light" | "soft" | "system"
	FontSize             int           `json:"fontSize"`        // 11..16
	ShowTimestamps       bool          `json:"showTimestamps"`  // inline [HH:MM] toggle
	Scanlines            string        `json:"scanlines"`       // "off" | "subtle" | "crt"
	SoundEnabled         bool          `json:"soundEnabled"`
	SoundVolume          float64       `json:"soundVolume"`
	KeySoundsEnabled     bool          `json:"keySoundsEnabled"`
	KeySoundPack         string        `json:"keySoundPack"`
	MouseSoundsEnabled   bool          `json:"mouseSoundsEnabled"`
	MouseSoundPack       string        `json:"mouseSoundPack"`
	LofiSounds           bool          `json:"lofiSounds"`
	AutoAwayMins         int           `json:"autoAwayMins"`
	ServerMode           string        `json:"serverMode"` // "auto" | "host" | "remote"
	HostPort             int           `json:"hostPort"`
	HostPasscode         string        `json:"hostPasscode"`
	ServerName           string        `json:"serverName"`
	RemoteURL            string        `json:"remoteUrl"`
	RemotePasscode       string        `json:"remotePasscode"`
	LastRoomID           string        `json:"lastRoomId"`
	LeftPanelCollapsed   bool          `json:"leftPanelCollapsed"`
	RightPanelCollapsed  bool          `json:"rightPanelCollapsed"`
	AlwaysOnTop          bool          `json:"alwaysOnTop"`
	WindowOpacity        float64       `json:"windowOpacity"`
	MinimizeToTray       bool          `json:"minimizeToTray"`
	DesktopNotifications bool          `json:"desktopNotifications"`
	MutedRooms           []string      `json:"mutedRooms,omitempty"`
	TorEnabled           bool          `json:"torEnabled"`
	TorAutoStart         bool          `json:"torAutoStart"`
	TorPersistOnion      bool          `json:"torPersistOnion"`
	TorRouteAll          bool          `json:"torRouteAll"`
	TorBinaryPath        string        `json:"torBinaryPath,omitempty"`
	TorBridgeMode        string        `json:"torBridgeMode,omitempty"` // "auto" | "direct" | "snowflake" | "obfs4" | "meek" | "conjure" | "custom"
	TorCustomBridges     string        `json:"torCustomBridges,omitempty"`
	DirectInternet       bool          `json:"directInternet"`          // UPnP + public IP advertising for non-Tor P2P links
	PublicAddress        string        `json:"publicAddress,omitempty"` // manual host[:port] (port-forward / DDNS / VPS)
	LANDiscovery         bool          `json:"lanDiscovery"`
	LANAutoMesh          bool          `json:"lanAutoMesh"`
	BluetoothEnabled     bool          `json:"bluetoothEnabled"`
	BluetoothAutoMesh    bool          `json:"bluetoothAutoMesh"`
	AutoPlayVoiceNotes   bool          `json:"autoPlayVoiceNotes"`
	RequireLogin         bool          `json:"requireLogin"`
	AutoLockMins         int           `json:"autoLockMins,omitempty"`
	PersistDMs           bool          `json:"persistDMs,omitempty"`
	CompactMode          bool          `json:"compactMode,omitempty"`
	AudioInputID         string        `json:"audioInputId,omitempty"`
	AudioOutputID        string        `json:"audioOutputId,omitempty"`
	SavedServers         []SavedServer `json:"savedServers,omitempty"`
}

// DiscoveredServer describes an ACR hub discovered over LAN UDP broadcast.
type DiscoveredServer struct {
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	WSURL    string `json:"wsUrl"`
	WebURL   string `json:"webUrl"`
	Users    int    `json:"users"`
	Rooms    int    `json:"rooms"`
	Locked   bool   `json:"locked"`
	LastSeen int64  `json:"lastSeen"`
}

// AuthStatus describes whether local desktop credential lock is configured and unlocked.
type AuthStatus struct {
	Required          bool   `json:"required"`
	Configured        bool   `json:"configured"`
	Unlocked          bool   `json:"unlocked"`
	SuggestedUsername string `json:"suggestedUsername,omitempty"`
	PinEnabled        bool   `json:"pinEnabled,omitempty"`
	PinLength         int    `json:"pinLength,omitempty"`
	PanicPinEnabled   bool   `json:"panicPinEnabled,omitempty"`
}

// ConnectionState describes the active client connection & host info.
type ConnectionState struct {
	Connected    bool     `json:"connected"`
	Reconnecting bool     `json:"reconnecting,omitempty"`
	LatencyMs    int      `json:"latencyMs,omitempty"`
	PeersCount   int      `json:"peersCount,omitempty"`
	Mode         string   `json:"mode"` // "host" | "client" | "disconnected"
	ServerName   string   `json:"serverName"`
	ServerURL    string   `json:"serverUrl"`
	WebShareURLs []string `json:"webShareUrls"`
	WSShareURLs  []string `json:"wsShareUrls"`
	HostPort     int      `json:"hostPort"`
	HostLocked   bool     `json:"hostLocked"`
	ConnectedAt  int64    `json:"connectedAt"`
	DataDir      string   `json:"dataDir"`
	Error        string   `json:"error,omitempty"`
}

// WireEnvelope is the JSON frame sent over WebSocket between Hub and Clients.
type WireEnvelope struct {
	Type    string          `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

// ClientHello is sent immediately after WebSocket connect.
type ClientHello struct {
	UserID      string `json:"userId"`
	Username    string `json:"username"`
	Tripcode    string `json:"tripcode,omitempty"`
	Color       string `json:"color"`
	Avatar      string `json:"avatar"`
	Status      string `json:"status"`
	RolePipe    string `json:"rolePipe,omitempty"`
	CardTint    string `json:"cardTint,omitempty"`
	Bio         string `json:"bio,omitempty"`
	RoomID      string `json:"roomId"`
	Passcode    string `json:"passcode,omitempty"`
	HostToken   string `json:"hostToken,omitempty"`
	PubKey      string `json:"pubKey,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	E2EEPubKey  string `json:"e2eePubKey,omitempty"`
}

// WelcomePayload is returned by Hub upon successful hello.
type WelcomePayload struct {
	Self         User        `json:"self"`
	ServerName   string      `json:"serverName"`
	Rooms        []Room      `json:"rooms"`
	ActiveRoomID string      `json:"activeRoomId"`
	RoomUsers    []User      `json:"roomUsers"`
	TotalOnline  int         `json:"totalOnline"`
	Messages     []Message   `json:"messages"`
	VoicePeers   []VoicePeer `json:"voicePeers,omitempty"`
}

// RoomHistoryPayload is sent when switching rooms.
type RoomHistoryPayload struct {
	RoomID      string      `json:"roomId"`
	Messages    []Message   `json:"messages"`
	RoomUsers   []User      `json:"roomUsers"`
	TotalOnline int         `json:"totalOnline"`
	VoicePeers  []VoicePeer `json:"voicePeers,omitempty"`
}

// UsersUpdatePayload updates the user list for a room and total online count.
type UsersUpdatePayload struct {
	RoomID      string `json:"roomId"`
	RoomUsers   []User `json:"roomUsers"`
	TotalOnline int    `json:"totalOnline"`
}

// TypingPayload indicates a user is currently typing in a room.
type TypingPayload struct {
	RoomID   string `json:"roomId"`
	UserID   string `json:"userId"`
	Username string `json:"username"`
	Color    string `json:"color"`
	Active   bool   `json:"active"`
}

// SendMessagePayload is sent by a client to post a message, attachment, voice clip, or command.
type SendMessagePayload struct {
	RoomID          string          `json:"roomId"`
	TargetName      string          `json:"targetName,omitempty"`
	Content         string          `json:"content"`
	ImageData       string          `json:"imageData,omitempty"`
	AudioData       string          `json:"audioData,omitempty"`
	AudioDurationMs int             `json:"audioDurationMs,omitempty"`
	File            *FileAttachment `json:"file,omitempty"`
	ReplyToID       string          `json:"replyToId,omitempty"`
	Encrypted       bool            `json:"encrypted,omitempty"`
}

// CreateRoomPayload creates a new chat room with optional privacy/security/mesh modes.
type CreateRoomPayload struct {
	Name      string `json:"name"`
	Topic     string `json:"topic"`
	Ephemeral bool   `json:"ephemeral,omitempty"`
	TTLMins   int    `json:"ttlMins,omitempty"`
	Encrypted bool   `json:"encrypted,omitempty"`
	E2EESalt  string `json:"e2eeSalt,omitempty"`
	Passcode  string `json:"passcode,omitempty"`
	Mesh      bool   `json:"mesh,omitempty"`
}

// JoinRoomPayload joins an existing room (with optional passcode if locked).
type JoinRoomPayload struct {
	RoomID   string `json:"roomId"`
	Passcode string `json:"passcode,omitempty"`
}

// EditMessagePayload updates a message authored by the sender.
type EditMessagePayload struct {
	RoomID    string `json:"roomId"`
	MessageID string `json:"messageId"`
	Content   string `json:"content"`
	Encrypted bool   `json:"encrypted,omitempty"`
}

// DeleteMessagePayload deletes a message (owner or operator).
type DeleteMessagePayload struct {
	RoomID    string `json:"roomId"`
	MessageID string `json:"messageId"`
}

// ToggleReactionPayload toggles a short reaction token on a message.
type ToggleReactionPayload struct {
	RoomID    string `json:"roomId"`
	MessageID string `json:"messageId"`
	Reaction  string `json:"reaction"`
}

// PinMessagePayload sets or clears a room's pinned message.
type PinMessagePayload struct {
	RoomID    string `json:"roomId"`
	MessageID string `json:"messageId,omitempty"`
	Text      string `json:"text,omitempty"`
}

// ModerationPayload represents host/operator moderation actions.
type ModerationPayload struct {
	TargetName   string `json:"targetName"`
	Action       string `json:"action"` // "kick" | "ban" | "unban" | "mute" | "unmute" | "op"
	DurationMins int    `json:"durationMins,omitempty"`
	Reason       string `json:"reason,omitempty"`
}

// VoicePeer describes a participant currently tuned into a room's PTT radio channel.
type VoicePeer struct {
	UserID        string `json:"userId"`
	Username      string `json:"username"`
	Color         string `json:"color"`
	Speaking      bool   `json:"speaking"`
	ScreenSharing bool   `json:"screenSharing,omitempty"`
}

// VoiceStatePayload broadcasts the active radio peers for a room.
type VoiceStatePayload struct {
	RoomID string      `json:"roomId"`
	Peers  []VoicePeer `json:"peers"`
}

// VoiceSignalPayload forwards WebRTC SDP/ICE/PTT/ScreenShare frames between peers.
type VoiceSignalPayload struct {
	RoomID        string          `json:"roomId,omitempty"`
	TargetID      string          `json:"targetId,omitempty"`
	FromID        string          `json:"fromId,omitempty"`
	FromName      string          `json:"fromName,omitempty"`
	SDP           string          `json:"sdp,omitempty"`
	Candidate     json.RawMessage `json:"candidate,omitempty"`
	Speaking      bool            `json:"speaking,omitempty"`
	ScreenSharing bool            `json:"screenSharing,omitempty"`
}

// RoomLockedPayload instructs the client to prompt for a room passcode.
type RoomLockedPayload struct {
	RoomID   string `json:"roomId"`
	RoomName string `json:"roomName"`
	Message  string `json:"message,omitempty"`
}

// ErrorPayload reports a non-fatal protocol or auth error.
type ErrorPayload struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// TorStatus reports live Tor daemon bootstrap progress, SOCKS5 address, and published Onion v3 endpoint.
type TorStatus struct {
	Disabled     bool   `json:"disabled,omitempty"`
	Running      bool   `json:"running"`
	Bootstrapped bool   `json:"bootstrapped"`
	Progress     int    `json:"progress"`
	Summary      string `json:"summary"`
	OnionAddr    string `json:"onionAddr,omitempty"`
	Published    bool   `json:"published"` // others can already find the onion address
	OnionWebURL  string `json:"onionWebUrl,omitempty"`
	OnionWSURL   string `json:"onionWsUrl,omitempty"`
	OnionMeshURL string `json:"onionMeshUrl,omitempty"`
	SocksAddr    string `json:"socksAddr,omitempty"`
	BinaryPath   string `json:"binaryPath,omitempty"`
	BinaryFound  bool   `json:"binaryFound"`
	Error        string `json:"error,omitempty"`
	// Censorship circumvention: configured bridge mode, transport currently in use
	// ("direct", "snowflake", "obfs4", "meek", "conjure", "custom") and auto-mode attempt counter.
	BridgesAvailable bool   `json:"bridgesAvailable"`
	BridgeMode       string `json:"bridgeMode,omitempty"`
	Transport        string `json:"transport,omitempty"`
	Attempt          int    `json:"attempt,omitempty"`
	Attempts         int    `json:"attempts,omitempty"`
}

// NetStatus reports direct-internet reachability for P2P mesh links without Tor:
// automatic UPnP port mapping, discovered public IP, and the advertised wss:// mesh URL.
type NetStatus struct {
	Enabled        bool   `json:"enabled"`
	Probing        bool   `json:"probing"`
	LocalPort      int    `json:"localPort"`
	PublicIP       string `json:"publicIp,omitempty"`
	PublicPort     int    `json:"publicPort,omitempty"`
	UPnP           bool   `json:"upnp"`
	UPnPExternal   string `json:"upnpExternalIp,omitempty"`
	CGNAT          bool   `json:"cgnat"`
	Manual         bool   `json:"manual"`
	PublicMeshURL  string `json:"publicMeshUrl,omitempty"`
	TLS            bool   `json:"tls"`
	TLSFingerprint string `json:"tlsFingerprint,omitempty"`
	Error          string `json:"error,omitempty"`
}

// MeshPeerInfo describes a peer in the decentralized P2P gossip mesh.
type MeshPeerInfo struct {
	Address      string `json:"address"`
	PeerID       string `json:"peerId,omitempty"`
	PubKey       string `json:"pubKey,omitempty"`
	Fingerprint  string `json:"fingerprint,omitempty"`
	Username     string `json:"username,omitempty"`
	Connected    bool   `json:"connected"`
	ViaTor       bool   `json:"viaTor"`
	ViaBluetooth bool   `json:"viaBluetooth,omitempty"`
	LatencyMs    int    `json:"latencyMs,omitempty"`
	LastSeen     int64  `json:"lastSeen,omitempty"`
}

// MeshStatus summarizes the local node's Ed25519 identity and live decentralized mesh peers.
type MeshStatus struct {
	Enabled        bool           `json:"enabled"`
	SelfPubKey     string         `json:"selfPubKey"`
	SelfFP         string         `json:"selfFp"`
	SelfMeshURL    string         `json:"selfMeshUrl,omitempty"`
	SelfOnionMesh  string         `json:"selfOnionMesh,omitempty"`
	ConnectedCount int            `json:"connectedCount"`
	KnownCount     int            `json:"knownCount"`
	RelayedMsgs    int            `json:"relayedMsgs"`
	Peers          []MeshPeerInfo `json:"peers"`
}

// NearbyPeer represents a live peer or device detected on the local network (LAN/Wi-Fi) and/or Bluetooth (BLE/RFCOMM).
type NearbyPeer struct {
	ID            string   `json:"id"`
	Kind          string   `json:"kind"` // "acr_lan" | "acr_bt" | "acr_both" | "bt_device"
	Name          string   `json:"name"`
	NodeName      string   `json:"nodeName,omitempty"`
	Fingerprint   string   `json:"fingerprint,omitempty"`
	PubKey        string   `json:"pubKey,omitempty"`
	Host          string   `json:"host,omitempty"`
	Port          int      `json:"port,omitempty"`
	WSURL         string   `json:"wsUrl,omitempty"`
	WebURL        string   `json:"webUrl,omitempty"`
	MeshURL       string   `json:"meshUrl,omitempty"`
	BTAddr        string   `json:"btAddr,omitempty"`
	BTChannel     int      `json:"btChannel,omitempty"`
	RSSI          int      `json:"rssi,omitempty"`
	Proximity     string   `json:"proximity,omitempty"` // "near" | "mid" | "far"
	Transports    []string `json:"transports"`          // ["lan"], ["bt"], ["lan","bt"]
	Users         int      `json:"users,omitempty"`
	Rooms         int      `json:"rooms,omitempty"`
	Locked        bool     `json:"locked,omitempty"`
	ActiveRoom    string   `json:"activeRoom,omitempty"`
	ConnectedMesh bool     `json:"connectedMesh,omitempty"`
	LastSeen      int64    `json:"lastSeen"`
}

// NearbyStatus summarizes live LAN/Wi-Fi and Bluetooth LE/RFCOMM proximity discovery.
type NearbyStatus struct {
	LANEnabled      bool         `json:"lanEnabled"`
	LANAutoMesh     bool         `json:"lanAutoMesh"`
	BTEnabled       bool         `json:"btEnabled"`
	BTAutoMesh      bool         `json:"btAutoMesh"`
	BTHardwareFound bool         `json:"btHardwareFound"`
	BTRadioOn       bool         `json:"btRadioOn"`
	BTRadioName     string       `json:"btRadioName,omitempty"`
	BTRadioAddr     string       `json:"btRadioAddr,omitempty"`
	BTScanning      bool         `json:"btScanning"`
	BTAdvertising   bool         `json:"btAdvertising"`
	BTRFCOMMReady   bool         `json:"btRfcommReady"`
	BTRFCOMMChannel int          `json:"btRfcommChannel,omitempty"`
	BTError         string       `json:"btError,omitempty"`
	ACRPeers        []NearbyPeer `json:"acrPeers"`
	BTDevices       []NearbyPeer `json:"btDevices"`
}
