package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"acr/internal/core"
	"acr/internal/model"
	"acr/internal/netx"
)

// These are the calls of the interface. Each one fails with vault_locked while the vault is closed.

func get[T any](a *App, fn func(e *core.Engine) (T, error)) (T, error) {
	e, err := a.engine()
	if err != nil {
		var none T
		return none, err
	}
	return fn(e)
}

func do(a *App, fn func(e *core.Engine) error) error {
	e, err := a.engine()
	if err != nil {
		return err
	}
	return fn(e)
}

func run(a *App, fn func(e *core.Engine)) {
	if e, err := a.engine(); err == nil {
		fn(e)
	}
}

// Messages

func (a *App) Send(space, ch string, d core.Draft) (*core.Message, error) {
	return get(a, func(e *core.Engine) (*core.Message, error) { return e.Send(space, ch, d) })
}

func (a *App) Edit(space, id, text string) error {
	return do(a, func(e *core.Engine) error { return e.Edit(space, id, text) })
}

func (a *App) Delete(space string, ids []string) error {
	return do(a, func(e *core.Engine) error { return e.Delete(space, ids) })
}

func (a *App) React(space, id, emoji string, on bool) error {
	return do(a, func(e *core.Engine) error { return e.React(space, id, emoji, on) })
}

func (a *App) Pin(space, id string, on bool) error {
	return do(a, func(e *core.Engine) error { return e.Pin(space, id, on) })
}

func (a *App) Typing(space, ch string) { run(a, func(e *core.Engine) { e.Typing(space, ch) }) }

func (a *App) Messages(space, ch, dir, id string, limit int) (*core.Page, error) {
	return get(a, func(e *core.Engine) (*core.Page, error) { return e.Messages(space, ch, dir, id, limit) })
}

func (a *App) Message(space, id string) (*core.MessageView, error) {
	return get(a, func(e *core.Engine) (*core.MessageView, error) { return e.MessageByID(space, id) })
}

func (a *App) Pins(space, ch string) ([]*core.MessageView, error) {
	return get(a, func(e *core.Engine) ([]*core.MessageView, error) { return e.Pins(space, ch), nil })
}

func (a *App) MarkRead(space, ch string) { run(a, func(e *core.Engine) { e.MarkRead(space, ch) }) }

func (a *App) MarkUnread(space, id string) error {
	return do(a, func(e *core.Engine) error { return e.MarkUnread(space, id) })
}

func (a *App) SetNotify(space, ch, level string, mute int) error {
	return do(a, func(e *core.Engine) error { return e.SetNotify(space, ch, level, mute) })
}

func (a *App) Search(q core.Query) (core.Results, error) {
	return get(a, func(e *core.Engine) (core.Results, error) { return e.Search(q), nil })
}

// Communities

func (a *App) CreateCommunity(name, icon string, tpl core.Template) (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.CreateCommunity(name, icon, tpl) })
}

func (a *App) CreateInvite(space string, hours, uses int) (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.CreateInvite(space, hours, uses) })
}

func (a *App) RevokeInvite(space, key string) error {
	return do(a, func(e *core.Engine) error { return e.RevokeInvite(space, key) })
}

func (a *App) Join(code string) (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.Join(code) })
}

func (a *App) Leave(space string) error {
	return do(a, func(e *core.Engine) error { return e.Leave(space) })
}

func (a *App) CloseCommunity(space string) error {
	return do(a, func(e *core.Engine) error { return e.CloseCommunity(space) })
}

func (a *App) UpdateMeta(space string, patch json.RawMessage) error {
	return do(a, func(e *core.Engine) error { return e.UpdateMeta(space, patch) })
}

func (a *App) SetPublic(space string, on bool) error {
	return do(a, func(e *core.Engine) error { return e.SetPublic(space, on) })
}

func (a *App) PutChannel(space string, c core.Channel) (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.PutChannel(space, c) })
}

func (a *App) DeleteChannel(space, ch string) error {
	return do(a, func(e *core.Engine) error { return e.DeleteChannel(space, ch) })
}

func (a *App) OrderChannels(space string, order json.RawMessage) error {
	return do(a, func(e *core.Engine) error { return e.OrderChannels(space, order) })
}

func (a *App) PutRole(space string, r core.Role) (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.PutRole(space, r) })
}

func (a *App) DeleteRole(space, role string) error {
	return do(a, func(e *core.Engine) error { return e.DeleteRole(space, role) })
}

func (a *App) OrderRoles(space string, order json.RawMessage) error {
	return do(a, func(e *core.Engine) error { return e.OrderRoles(space, order) })
}

func (a *App) SetRoles(space, user string, roles []string) error {
	return do(a, func(e *core.Engine) error { return e.SetRoles(space, user, roles) })
}

func (a *App) SetNick(space, user, nick string) error {
	return do(a, func(e *core.Engine) error { return e.SetNick(space, user, nick) })
}

func (a *App) Timeout(space, user string, minutes int) error {
	return do(a, func(e *core.Engine) error { return e.Timeout(space, user, minutes) })
}

// Hush stops everyone from hearing someone in calls, or lets them be heard again.
func (a *App) Hush(space, user string, on bool) error {
	return do(a, func(e *core.Engine) error { return e.Hush(space, user, on) })
}

func (a *App) Kick(space, user, reason string) error {
	return do(a, func(e *core.Engine) error { return e.Remove(space, user, reason, false) })
}

func (a *App) Ban(space, user, reason string) error {
	return do(a, func(e *core.Engine) error { return e.Remove(space, user, reason, true) })
}

func (a *App) Unban(space, user string) error {
	return do(a, func(e *core.Engine) error { return e.Unban(space, user) })
}

func (a *App) TransferOwner(space, user string) error {
	return do(a, func(e *core.Engine) error { return e.TransferOwner(space, user) })
}

func (a *App) PutEmoji(space, name, data string) error {
	return do(a, func(e *core.Engine) error { return e.PutEmoji(space, name, data) })
}

func (a *App) DeleteEmoji(space, id string) error {
	return do(a, func(e *core.Engine) error { return e.DeleteEmoji(space, id) })
}

func (a *App) Admin(space string) (*core.Admin, error) {
	return get(a, func(e *core.Engine) (*core.Admin, error) { return e.Admin(space) })
}

func (a *App) SetRail(rail []string, folders []json.RawMessage) {
	run(a, func(e *core.Engine) { e.SetRail(rail, folders) })
}

// People

func (a *App) MyCode() (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.MyCode(), nil })
}

func (a *App) AddFriend(code, msg string) (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.AddFriend(code, msg) })
}

func (a *App) AcceptFriend(user string) error {
	return do(a, func(e *core.Engine) error { return e.AcceptFriend(user) })
}

func (a *App) RemoveFriend(user string) { run(a, func(e *core.Engine) { e.RemoveFriend(user) }) }

func (a *App) Block(user string, on bool) { run(a, func(e *core.Engine) { e.Block(user, on) }) }

func (a *App) SetNote(user, note string) { run(a, func(e *core.Engine) { e.SetNote(user, note) }) }

func (a *App) SetProfile(p core.Profile) error {
	return do(a, func(e *core.Engine) error { return e.SetProfile(p) })
}

func (a *App) SetStatus(status, text string) {
	run(a, func(e *core.Engine) { e.SetStatus(status, text) })
}

func (a *App) SetPolicy(policy string) { run(a, func(e *core.Engine) { e.SetPolicy(policy) }) }

func (a *App) OpenDM(user string) (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.OpenDM(user) })
}

func (a *App) HideDM(space string) { run(a, func(e *core.Engine) { e.HideDM(space) }) }

func (a *App) CreateGroup(name string, users []string) (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.CreateGroup(name, users) })
}

func (a *App) AddToGroup(space string, users []string) error {
	return do(a, func(e *core.Engine) error { return e.AddToGroup(space, users) })
}

func (a *App) AcceptRequest(space string, ok bool) {
	run(a, func(e *core.Engine) { e.AcceptRequest(space, ok) })
}

// Voice

func (a *App) JoinVoice(space, ch string, flags core.VoiceFlags) error {
	return do(a, func(e *core.Engine) error { return e.JoinVoice(space, ch, flags) })
}

func (a *App) SetVoice(flags core.VoiceFlags) { run(a, func(e *core.Engine) { e.SetVoice(flags) }) }
func (a *App) LeaveVoice()                    { run(a, func(e *core.Engine) { e.LeaveVoice() }) }

func (a *App) Signal(user string, data json.RawMessage) (bool, error) {
	return get(a, func(e *core.Engine) (bool, error) { return e.Signal(user, data), nil })
}

func (a *App) Ring(space string, on, declined bool) {
	run(a, func(e *core.Engine) { e.Ring(space, on, declined) })
}

// Calls through someone in the middle.

func (a *App) SendMedia(stream int, key bool, data []byte) {
	if e, err := a.engine(); err == nil && stream > 0 && stream < 5 {
		e.SendMedia(byte(stream), key, data)
	}
}

func (a *App) AskPicture(user string, stream int) {
	if stream > 0 && stream < 5 {
		run(a, func(e *core.Engine) { e.AskPicture(user, byte(stream)) })
	}
}

func (a *App) Watch(users map[string]byte) { run(a, func(e *core.Engine) { e.Watch(users) }) }

func (a *App) SendAudio(users []string, data []byte) {
	run(a, func(e *core.Engine) { e.SendAudio(users, data) })
}

// Files

func (a *App) attachment(e *core.Engine, space, id string, n int) (core.File, error) {
	m, err := e.MessageByID(space, id)
	if err != nil {
		return core.File{}, err
	}
	if n < 0 || n >= len(m.Files) {
		return core.File{}, errors.New("no_file")
	}
	return m.Files[n], nil
}

// Fetch brings a file from whoever has it. Progress arrives as events.
func (a *App) Fetch(space, id string, n int) error {
	return do(a, func(e *core.Engine) error {
		f, err := a.attachment(e, space, id, n)
		if err != nil {
			return err
		}
		return e.Fetch(space, f, nil)
	})
}

func (a *App) CancelFetch(file string) { run(a, func(e *core.Engine) { e.CancelFetch(file) }) }

// SaveFile asks where and writes the readable file there, downloading it first if needed.
func (a *App) SaveFile(space, id string, n int) (string, error) {
	return get(a, func(e *core.Engine) (string, error) {
		f, err := a.attachment(e, space, id, n)
		if err != nil {
			return "", err
		}
		path, err := a.sh.saveAs(safeName(f.Name))
		if err != nil || path == "" {
			return "", err
		}
		done := make(chan error, 1)
		if err := e.Fetch(space, f, done); err != nil {
			return "", err
		}
		if err := <-done; err != nil {
			return "", err
		}
		r, _, err := e.OpenFile(f.ID, f.Key)
		if err != nil {
			return "", err
		}
		defer r.Close()
		out, err := os.OpenFile(path+".part", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			return "", err
		}
		_, err = io.Copy(out, r)
		if e := out.Close(); err == nil {
			err = e
		}
		if err == nil {
			err = os.Rename(path+".part", path)
		}
		if err != nil {
			_ = os.Remove(path + ".part")
			return "", err
		}
		return path, a.sh.saved(path)
	})
}

type Storage struct {
	Mine   int64 `json:"mine"`
	Cached int64 `json:"cached"`
	Count  int   `json:"count"`
}

func (a *App) StorageUsed() (Storage, error) {
	return get(a, func(e *core.Engine) (Storage, error) {
		m, c, n := e.Usage()
		return Storage{m, c, n}, nil
	})
}

func (a *App) ClearCache() (int64, error) {
	return get(a, func(e *core.Engine) (int64, error) { return e.ClearCache(0), nil })
}

// Network

func (a *App) Net() (core.NetView, error) {
	return get(a, func(e *core.Engine) (core.NetView, error) { return e.Net(), nil })
}

// RetryNet looks for everyone again and checks every way of being reached.
func (a *App) RetryNet() {
	run(a, func(e *core.Engine) {
		a.reach.Refresh(a.ctx)
		a.mu.Lock()
		near := a.near
		a.mu.Unlock()
		if near != nil {
			near.Refresh()
		}
		e.RetryAll()
	})
}

func (a *App) RestartTor() {
	run(a, func(*core.Engine) {
		if a.settings().Tor {
			a.tor.Stop()
			go a.startTor()
		}
	})
}

// NewOnion changes our Tor address. Friends learn the new one by themselves.
func (a *App) NewOnion() (model.TorStatus, error) {
	if _, err := a.engine(); err != nil {
		return a.tor.Status(), err
	}
	st, err := a.tor.RotateOnion()
	a.addressChanged()
	return st, err
}

// ConnectNearby links with someone of the nearby list on purpose.
func (a *App) ConnectNearby(user string) error {
	return do(a, func(e *core.Engine) error {
		a.mu.Lock()
		near := a.near
		a.mu.Unlock()
		if near == nil {
			return errLocked
		}
		p, ok := near.Find(user)
		if !ok {
			return errors.New("gone")
		}
		if e.Linked(user) {
			return nil
		}
		err := errors.New("unreachable")
		for _, kind := range []string{core.KindLAN, core.KindBT} {
			ep, ok := endpointOf(kind, p.Radios[kind])
			if !ok {
				continue
			}
			at, wait := p.At, 8*time.Second
			if at == "" {
				at = user
			}
			if kind == core.KindBT {
				wait = 25 * time.Second
			}
			if err = e.ConnectTo(at, ep, wait); err == nil {
				return nil
			}
		}
		return err
	})
}

func (a *App) Reach() netx.Status { return a.reach.Status() }

// Safety

// SafetyView is what two people compare to be sure of who is who.
type SafetyView struct {
	Digits string `json:"digits"`
	Code   string `json:"code"` // the same, for a camera
}

func (a *App) Safety(user string) (SafetyView, error) {
	return get(a, func(e *core.Engine) (SafetyView, error) {
		digits, code, err := e.SafetyNumber(user)
		return SafetyView{digits, code}, err
	})
}

// CheckSafety reads the code on the screen of a friend and tells who they are.
func (a *App) CheckSafety(text string) (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.CheckSafety(text) })
}

func (a *App) SetSure(user string, on bool) error {
	return do(a, func(e *core.Engine) error { return e.SetSure(user, on) })
}

// Devices of this account

func (a *App) Devices() ([]core.Device, error) {
	return get(a, func(e *core.Engine) ([]core.Device, error) { return e.Devices(), nil })
}

func (a *App) RenameDevice(id, name string) error {
	return do(a, func(e *core.Engine) error { return e.RenameDevice(id, name) })
}

func (a *App) RemoveDevice(id string) error {
	return do(a, func(e *core.Engine) error { return e.RemoveDevice(id) })
}

func (a *App) PairStart() (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.PairStart(), nil })
}

func (a *App) PairStop() { run(a, func(e *core.Engine) { e.PairStop() }) }

func (a *App) PairAnswer(yes bool) error {
	return do(a, func(e *core.Engine) error { return e.PairAnswer(yes) })
}

// Nodes of our own

func (a *App) Nodes() ([]core.NodeView, error) {
	return get(a, func(e *core.Engine) ([]core.NodeView, error) { return e.Nodes(), nil })
}

func (a *App) AddNode(code string) error {
	return do(a, func(e *core.Engine) error { return e.AddNode(code) })
}

func (a *App) RemoveNode(user string) error {
	return do(a, func(e *core.Engine) error { return e.RemoveNode(user) })
}

func (a *App) UseNode(space, node string, on bool) error {
	return do(a, func(e *core.Engine) error { return e.UseNode(space, node, on) })
}
