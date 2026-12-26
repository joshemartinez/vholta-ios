package core

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"strings"
)

// Event is one signed entry of a person's append-only log inside a space. The signature covers the
// header, which holds the hash of the body, so a deleted message can really be erased while the log
// stays verifiable.
type Event struct {
	Space  string `json:"sp"`
	Author string `json:"a"`
	Device string `json:"d"`
	Seq    uint64 `json:"s"`
	LC     uint64 `json:"lc"`
	TS     int64  `json:"ts"`
	Type   string `json:"t"`
	Hash   string `json:"h"`

	ID   string `json:"-"`
	raw  []byte // exact signed header
	sig  []byte
	body []byte // nil when erased
	rx   int64  // when this device received it
	val  any    // parsed body
	void bool   // breaks a structural rule: kept so the log stays contiguous, otherwise ignored
}

const (
	maxHeader = 600
	maxBody   = 220 << 10
	maxLC     = uint64(1) << 48
	erased    = uint32(0xffffffff)
)

var errBadEvent = errors.New("invalid event")

func (ev *Event) logKey() string { return ev.Author + "/" + ev.Device }

func splitLogKey(k string) (author, device string) {
	author, device, _ = strings.Cut(k, "/")
	return
}

// before is the total order every node uses to replay a space.
func (ev *Event) before(o *Event) bool {
	if ev.LC != o.LC {
		return ev.LC < o.LC
	}
	return ev.ID < o.ID
}

func bodyHash(body []byte) string {
	sum := sha256.Sum256(append([]byte("vh2/body|"), body...))
	return b64.EncodeToString(sum[:18])
}

func eventID(raw []byte) string {
	sum := sha256.Sum256(append([]byte("vh2/event|"), raw...))
	return b64.EncodeToString(sum[:18])
}

func signEvent(id *Identity, ev Event, body any) (*Event, error) {
	data, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	if len(data) > maxBody {
		return nil, errors.New("too_large")
	}
	ev.Author, ev.Hash = id.ID, bodyHash(data)
	raw, err := json.Marshal(&ev)
	if err != nil {
		return nil, err
	}
	out := ev
	out.raw, out.sig, out.body, out.ID = raw, id.Sign("event", raw), data, eventID(raw)
	out.parse()
	return &out, nil
}

// decodeEvent checks everything that does not depend on the space: shape, size, signature, hash.
func decodeEvent(raw, sig, body []byte) (*Event, error) {
	if len(raw) == 0 || len(raw) > maxHeader || len(body) > maxBody {
		return nil, errBadEvent
	}
	var ev Event
	if json.Unmarshal(raw, &ev) != nil {
		return nil, errBadEvent
	}
	if !ValidUserID(ev.Author) || ev.Device == "" || len(ev.Device) > 16 || strings.ContainsAny(ev.Device, "/|") ||
		ev.Seq == 0 || ev.LC == 0 || ev.LC > maxLC || ev.TS <= 0 || ev.Type == "" || len(ev.Type) > 16 {
		return nil, errBadEvent
	}
	if !Verify(ev.Author, "event", raw, sig) {
		return nil, errBadEvent
	}
	if body != nil && bodyHash(body) != ev.Hash {
		return nil, errBadEvent
	}
	ev.raw, ev.sig, ev.body, ev.ID = raw, sig, body, eventID(raw)
	ev.parse()
	return &ev, nil
}

// appendEvent writes the wire form: header, signature and body (or an "erased" mark).
func appendEvent(dst []byte, ev *Event) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(ev.raw)))
	dst = append(dst, ev.raw...)
	dst = append(dst, ev.sig...)
	if ev.body == nil {
		return binary.BigEndian.AppendUint32(dst, erased)
	}
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(ev.body)))
	return append(dst, ev.body...)
}

func readEvent(src []byte) (ev *Event, rest []byte, err error) {
	if len(src) < 4 {
		return nil, nil, errBadEvent
	}
	n := int(binary.BigEndian.Uint32(src))
	src = src[4:]
	if n > maxHeader || len(src) < n+64+4 {
		return nil, nil, errBadEvent
	}
	raw, sig := src[:n:n], src[n:n+64:n+64]
	src = src[n+64:]
	size := binary.BigEndian.Uint32(src)
	src = src[4:]
	var body []byte
	if size != erased {
		if size > maxBody || len(src) < int(size) {
			return nil, nil, errBadEvent
		}
		body = src[:size:size]
		src = src[size:]
	}
	ev, err = decodeEvent(raw, sig, body)
	return ev, src, err
}

func (ev *Event) wireSize() int { return 4 + len(ev.raw) + 64 + 4 + len(ev.body) }

// ---------------------------------------------------------------------------
// Bodies
// ---------------------------------------------------------------------------

type (
	bGenesis struct {
		Kind    string   `json:"k"`
		Name    string   `json:"n"`
		Icon    string   `json:"i,omitempty"`
		Members []string `json:"m,omitempty"`
		Nonce   string   `json:"x"`
	}
	bMeta struct {
		Name   *string     `json:"name,omitempty"`
		Icon   *string     `json:"icon,omitempty"`
		Desc   *string     `json:"desc,omitempty"`
		Banner *string     `json:"banner,omitempty"`
		Color  *string     `json:"color,omitempty"`
		Public *bool       `json:"public,omitempty"`
		Sys    *string     `json:"sys,omitempty"`
		Rules  *string     `json:"rules,omitempty"`
		Door   *string     `json:"door,omitempty"`
		TTL    *int64      `json:"ttl,omitempty"`   // private conversations: messages disappear after this many seconds
		Nodes  *[]PeerHint `json:"nodes,omitempty"` // always-on nodes that keep the sealed log
	}
	bID struct {
		ID string `json:"id"`
	}
	bOrder []struct {
		ID     string `json:"id"`
		Parent string `json:"p"`
		Pos    int    `json:"o"`
	}
	bKey struct {
		Ch    string            `json:"ch,omitempty"`
		Kid   string            `json:"kid"`
		Boxes map[string]string `json:"b"`
	}
	bJoin struct {
		Inv string `json:"inv"`
		Sig string `json:"sig"`
	}
	bUser struct {
		User   string            `json:"u"`
		Reason string            `json:"r,omitempty"`
		Last   map[string]uint64 `json:"cut,omitempty"` // device -> last accepted seq
		Until  int64             `json:"until,omitempty"`
		Roles  []string          `json:"roles,omitempty"`
		Nick   string            `json:"n,omitempty"`
	}
	bInvite struct {
		Key string `json:"key"`
		Exp int64  `json:"exp,omitempty"`
		Max int    `json:"max,omitempty"`
	}
	bMsg struct {
		Ch    string `json:"ch"`
		Kind  string `json:"k,omitempty"`
		Text  string `json:"c,omitempty"`
		Reply string `json:"r,omitempty"`
		Files []File `json:"f,omitempty"`
		Poll  *Poll  `json:"p,omitempty"`
		Kid   string `json:"kid,omitempty"`
		Enc   []byte `json:"x,omitempty"`
		Dur   int64  `json:"d,omitempty"`
		Ping  *bool  `json:"q,omitempty"` // false: reply without notifying

		Thread   string    `json:"th,omitempty"` // first message of the thread it belongs to
		Title    string    `json:"tt,omitempty"` // of a post in a forum
		Previews []Preview `json:"pv,omitempty"`
		Bare     bool      `json:"np,omitempty"` // in a sealed edit: without previews
		Bot      string    `json:"b,omitempty"`  // which bot of the author speaks
	}
	bEdit struct {
		ID   string `json:"id"`
		Text string `json:"c,omitempty"`
		Bare bool   `json:"np,omitempty"` // take the previews of its links away
		Kid  string `json:"kid,omitempty"`
		Enc  []byte `json:"x,omitempty"`
	}
	bDel struct {
		IDs []string `json:"ids"`
	}
	bReact struct {
		ID    string `json:"id"`
		Emoji string `json:"e"`
		On    bool   `json:"on"`
	}
	bPin struct {
		ID string `json:"id"`
		On bool   `json:"on"`
	}
)

// File describes an attachment. Key and ID travel only inside encrypted events.
type File struct {
	ID    string  `json:"id"`
	Key   string  `json:"key"`
	Name  string  `json:"name"`
	Mime  string  `json:"mime"`
	Size  int64   `json:"size"`
	W     int     `json:"w,omitempty"`
	H     int     `json:"h,omitempty"`
	Dur   float64 `json:"dur,omitempty"`
	Thumb string  `json:"thumb,omitempty"` // tiny preview as a data URL
	Wave  string  `json:"wave,omitempty"`  // voice note waveform
	Voice bool    `json:"voice,omitempty"`
	Spoil bool    `json:"spoil,omitempty"`
}

// Poll is a question whose votes are reactions on the message ("poll:0", "poll:1"...).
type Poll struct {
	Q     string   `json:"q"`
	Opts  []string `json:"o"`
	Multi bool     `json:"m,omitempty"`
	Until int64    `json:"u,omitempty"`
}

func isMessageType(t string) bool {
	switch t {
	case "msg", "edit", "del", "react", "pin", "plan.go":
		return true
	}
	return false
}

// parse decodes the body once. A body that does not parse makes the event void, not the log.
func (ev *Event) parse() {
	ev.val, ev.void = nil, false
	if ev.body == nil {
		return
	}
	into := func(v any) any {
		if json.Unmarshal(ev.body, v) != nil {
			ev.void = true
			return nil
		}
		return v
	}
	switch ev.Type {
	case "genesis":
		ev.val = into(&bGenesis{})
	case "meta":
		ev.val = into(&bMeta{})
	case "ch.put":
		ev.val = into(&Channel{})
	case "role.put":
		ev.val = into(&Role{})
	case "ch.del", "role.del", "emoji.del", "inv.del", "asset.del", "plan.del", "bot.del":
		ev.val = into(&bID{})
	case "ch.order", "role.order":
		ev.val = into(&bOrder{})
	case "ch.key", "key":
		ev.val = into(&bKey{})
	case "join":
		ev.val = into(&bJoin{})
	case "add", "kick", "ban", "unban", "timeout", "hush", "roles", "nick", "owner":
		ev.val = into(&bUser{})
	case "inv.put":
		ev.val = into(&bInvite{})
	case "emoji.put":
		ev.val = into(&Emoji{})
	case "thread":
		ev.val = into(&bThread{})
	case "asset.put":
		ev.val = into(&Asset{})
	case "automod":
		ev.val = into(&Automod{})
	case "plan.put":
		ev.val = into(&Plan{})
	case "plan.go":
		ev.val = into(&bGo{})
	case "bot.put":
		ev.val = into(&Bot{})
	case "leave", "close":
	case "msg":
		ev.val = into(&bMsg{})
	case "edit":
		ev.val = into(&bEdit{})
	case "del":
		ev.val = into(&bDel{})
	case "react":
		ev.val = into(&bReact{})
	case "pin":
		ev.val = into(&bPin{})
	}
}
