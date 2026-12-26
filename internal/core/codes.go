package core

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"net"
	"strings"

	"golang.org/x/crypto/sha3"
)

// Codes are what people paste to each other: "vholta:" + type letter + base64.
const (
	friendPrefix = "vholta:f."
	invitePrefix = "vholta:j."
)

var errBadCode = errors.New("bad_code")

// PeerHint is someone who can open the door, with their addresses.
type PeerHint struct {
	User  string `json:"user"`
	Onion string `json:"onion,omitempty"` // without ".onion"
	Net   string `json:"net,omitempty"`   // public ip:port
	LAN   string `json:"lan,omitempty"`   // private ip:port, only useful on the same network
}

func (p PeerHint) points() []Endpoint {
	var out []Endpoint
	if p.LAN != "" {
		out = append(out, Endpoint{KindLAN, p.LAN})
	}
	if p.Net != "" {
		out = append(out, Endpoint{KindNet, p.Net})
	}
	if p.Onion != "" {
		out = append(out, Endpoint{KindTor, p.Onion + ".onion:80"})
	}
	return out
}

// An onion address is 32 bytes of key plus a checksum we can rebuild, so codes stay short.
func onionKey(host string) ([]byte, bool) {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".onion")
	if len(host) != 56 {
		return nil, false
	}
	raw, err := b32.DecodeString(strings.ToUpper(host))
	if err != nil || len(raw) != 35 || raw[34] != 3 {
		return nil, false
	}
	if onionHost(raw[:32]) != host {
		return nil, false
	}
	return raw[:32], true
}

func onionHost(key []byte) string {
	sum := sha3.Sum256(append(append([]byte(".onion checksum"), key...), 3))
	raw := append(append([]byte{}, key...), sum[0], sum[1], 3)
	return strings.ToLower(b32.EncodeToString(raw))
}

func putAddr(dst []byte, hostport string) ([]byte, bool) {
	host, port, err := net.SplitHostPort(hostport)
	if err != nil {
		return dst, false
	}
	ip := net.ParseIP(host).To4()
	p, err := net.LookupPort("tcp", port)
	if ip == nil || err != nil {
		return dst, false
	}
	dst = append(dst, ip...)
	return binary.BigEndian.AppendUint16(dst, uint16(p)), true
}

type reader struct {
	b   []byte
	bad bool
}

func (r *reader) take(n int) []byte {
	if n < 0 || len(r.b) < n {
		r.bad = true
		return make([]byte, max(0, min(n, 64)))
	}
	out := r.b[:n]
	r.b = r.b[n:]
	return out
}
func (r *reader) byte() byte { return r.take(1)[0] }
func (r *reader) str() string {
	return string(r.take(int(r.byte())))
}
func (r *reader) addr() string {
	b := r.take(6)
	return net.JoinHostPort(net.IP(b[:4]).String(), itoa(int(binary.BigEndian.Uint16(b[4:]))))
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for ; n > 0; n /= 10 {
		i--
		b[i] = byte('0' + n%10)
	}
	return string(b[i:])
}

func putStr(dst []byte, s string) []byte {
	if len(s) > 200 {
		s = s[:200]
	}
	return append(append(dst, byte(len(s))), s...)
}

func putHint(dst []byte, p PeerHint) []byte {
	user, _ := hex.DecodeString(p.User)
	flags := byte(0)
	var rest []byte
	if k, ok := onionKey(p.Onion); ok {
		flags |= 1
		rest = append(rest, k...)
	}
	if out, ok := putAddr(rest, p.Net); ok {
		flags |= 2
		rest = out
	}
	if out, ok := putAddr(rest, p.LAN); ok {
		flags |= 4
		rest = out
	}
	dst = append(append(dst, user...), flags)
	return append(dst, rest...)
}

func (r *reader) hint() PeerHint {
	p := PeerHint{User: hex.EncodeToString(r.take(32))}
	flags := r.byte()
	if flags&1 != 0 {
		p.Onion = onionHost(r.take(32))
	}
	if flags&2 != 0 {
		p.Net = r.addr()
	}
	if flags&4 != 0 {
		p.LAN = r.addr()
	}
	return p
}

func seal4(prefix string, b []byte) string {
	sum := sha256.Sum256(append([]byte(prefix), b...))
	return prefix + b64.EncodeToString(append(b, sum[:4]...))
}

func open4(prefix, code string) ([]byte, error) {
	code = strings.Map(func(r rune) rune {
		if r == ' ' || r == '\n' || r == '\r' || r == '\t' {
			return -1
		}
		return r
	}, code)
	if !strings.HasPrefix(code, prefix) {
		return nil, errBadCode
	}
	raw, err := b64.DecodeString(strings.TrimPrefix(code, prefix))
	if err != nil || len(raw) < 5 || len(raw) > 2000 {
		return nil, errBadCode
	}
	body, sum := raw[:len(raw)-4], raw[len(raw)-4:]
	want := sha256.Sum256(append([]byte(prefix), body...))
	if string(want[:4]) != string(sum) {
		return nil, errBadCode
	}
	return body, nil
}

// FriendCode is a person's card: who they are and how to reach them.
type FriendCode struct {
	PeerHint
	Name string `json:"name"`
}

func (f FriendCode) Encode() string {
	return seal4(friendPrefix, putStr(putHint([]byte{1}, f.PeerHint), f.Name))
}

func ParseFriendCode(code string) (FriendCode, error) {
	raw, err := open4(friendPrefix, code)
	if err != nil {
		return FriendCode{}, err
	}
	r := &reader{b: raw}
	if r.byte() != 1 {
		return FriendCode{}, errBadCode
	}
	f := FriendCode{PeerHint: r.hint()}
	f.Name = clip(r.str(), 40)
	if r.bad || !ValidUserID(f.User) {
		return FriendCode{}, errBadCode
	}
	return f, nil
}

// InviteCode lets someone into a community. Seed is the private half of the invite key.
type InviteCode struct {
	Space string     `json:"space"`
	Name  string     `json:"name"`
	Seed  []byte     `json:"-"`
	Peers []PeerHint `json:"peers"`
}

func (c InviteCode) Encode() string {
	id, _ := b64.DecodeString(strings.TrimPrefix(c.Space, "c"))
	out := append([]byte{1}, id...)
	out = append(out, c.Seed...)
	out = putStr(out, c.Name)
	n := min(len(c.Peers), 4)
	out = append(out, byte(n))
	for _, p := range c.Peers[:n] {
		out = putHint(out, p)
	}
	return seal4(invitePrefix, out)
}

func ParseInviteCode(code string) (InviteCode, error) {
	raw, err := open4(invitePrefix, code)
	if err != nil {
		return InviteCode{}, err
	}
	r := &reader{b: raw}
	if r.byte() != 1 {
		return InviteCode{}, errBadCode
	}
	c := InviteCode{Space: "c" + b64.EncodeToString(r.take(18))}
	c.Seed = append([]byte{}, r.take(32)...)
	c.Name = clip(r.str(), 60)
	for n := int(r.byte()); n > 0 && !r.bad; n-- {
		c.Peers = append(c.Peers, r.hint())
	}
	if r.bad || len(c.Peers) == 0 {
		return InviteCode{}, errBadCode
	}
	return c, nil
}

// FindCode picks a Vholta code out of any pasted text.
func FindCode(text string) (kind, code string) {
	for _, p := range []struct{ kind, prefix string }{{"invite", invitePrefix}, {"friend", friendPrefix},
		{"device", devicePrefix}, {"node", nodePrefix}, {"safety", surePrefix}} {
		if i := strings.Index(text, p.prefix); i >= 0 {
			end := i + len(p.prefix)
			for end < len(text) && (text[end] == '-' || text[end] == '_' || text[end] >= '0' && text[end] <= '9' ||
				text[end] >= 'a' && text[end] <= 'z' || text[end] >= 'A' && text[end] <= 'Z') {
				end++
			}
			return p.kind, text[i:end]
		}
	}
	return "", ""
}
