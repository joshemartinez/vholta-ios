package main

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"acr/internal/bots"
	"acr/internal/core"
	"acr/internal/preview"
	"acr/internal/winutil"
)

// Threads and forums

func (a *App) Threads(space, ch string, q core.ThreadQuery) (*core.ThreadPage, error) {
	return get(a, func(e *core.Engine) (*core.ThreadPage, error) { return e.Threads(space, ch, q) })
}

func (a *App) Thread(space, room string) (*core.ThreadView, error) {
	return get(a, func(e *core.Engine) (*core.ThreadView, error) { return e.Thread(space, room) })
}

// ThreadPatch changes only what it brings.
type ThreadPatch struct {
	Name   *string `json:"name,omitempty"`
	Closed *bool   `json:"closed,omitempty"`
}

func (a *App) SetThread(space, room string, p ThreadPatch) error {
	return do(a, func(e *core.Engine) error { return e.SetThread(space, room, p.Name, p.Closed) })
}

func (a *App) DeleteThread(space, room string) error {
	return do(a, func(e *core.Engine) error { return e.DeleteThread(space, room) })
}

// Links

// LinkCard is a preview and the way it was made.
type LinkCard struct {
	*core.Preview
	Tor bool `json:"tor"`
}

// LinkPreview visits a link for whoever is about to send it. It goes through Tor while Tor is
// ready, unless the person prefers to show their address to that site.
func (a *App) LinkPreview(link string, direct bool) (*LinkCard, error) {
	if _, err := a.engine(); err != nil {
		return nil, err
	}
	set := a.settings()
	a.mu.Lock()
	ready := a.torUp > 0
	a.mu.Unlock()
	if set.TorOnly {
		direct = false
		if !ready {
			return nil, errors.New("preview_tor")
		}
	}
	m, viaTor := preview.Maker{}, ready && !direct
	if viaTor {
		m.Tor = a.tor.DialContext
	}
	p, err := m.Make(a.context(), link)
	if err != nil {
		return nil, err
	}
	return &LinkCard{p, viaTor}, nil
}

func (a *App) context() context.Context {
	if a.ctx != nil {
		return a.ctx
	}
	return context.Background()
}

func (a *App) DropPreviews(space, id string) error {
	return do(a, func(e *core.Engine) error { return e.DropPreviews(space, id) })
}

// Stickers, GIFs and sounds

func (a *App) PutAsset(space string, as core.Asset) (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.PutAsset(space, as) })
}

func (a *App) DeleteAsset(space, id string) error {
	return do(a, func(e *core.Engine) error { return e.DeleteAsset(space, id) })
}

func (a *App) FetchAsset(space, id string) error {
	return do(a, func(e *core.Engine) error {
		f, err := e.Asset(space, id)
		if err != nil {
			return err
		}
		return e.Fetch(space, f, nil)
	})
}

// KeepGIF saves a picture of a message for later, or lets it go.
func (a *App) KeepGIF(space, id string, n int) (core.File, error) {
	return get(a, func(e *core.Engine) (core.File, error) {
		f, err := a.attachment(e, space, id, n)
		if err != nil {
			return f, err
		}
		if !strings.HasPrefix(f.Mime, "image/") || f.Size > 8<<20 {
			return f, errors.New("bad_file")
		}
		done := make(chan error, 1)
		if err := e.Fetch(space, f, done); err != nil {
			return f, err
		}
		select {
		case err = <-done:
		case <-time.After(time.Minute):
			err = errors.New("unreachable")
		}
		if err == nil {
			e.KeepFile(f.ID, true)
		}
		return f, err
	})
}

func (a *App) ForgetGIF(file string) { run(a, func(e *core.Engine) { e.KeepFile(file, false) }) }

// Filters, events and templates

func (a *App) SetAutomod(space string, m core.Automod) error {
	return do(a, func(e *core.Engine) error { return e.SetAutomod(space, m) })
}

func (a *App) PutPlan(space string, p core.Plan) (string, error) {
	return get(a, func(e *core.Engine) (string, error) { return e.PutPlan(space, p) })
}

func (a *App) DeletePlan(space, id string) error {
	return do(a, func(e *core.Engine) error { return e.DeletePlan(space, id) })
}

func (a *App) GoToPlan(space, id string, on bool) error {
	return do(a, func(e *core.Engine) error { return e.GoToPlan(space, id, on) })
}

func (a *App) TemplateOf(space string) (*core.Template, error) {
	return get(a, func(e *core.Engine) (*core.Template, error) { return e.TemplateOf(space) })
}

func (a *App) TemplateCode(space string) (string, error) {
	return get(a, func(e *core.Engine) (string, error) {
		t, err := e.TemplateOf(space)
		if err != nil {
			return "", err
		}
		return t.Encode()
	})
}

func (a *App) ReadTemplate(code string) (*core.Template, error) { return core.ParseTemplate(code) }

// ---------------------------------------------------------------------------
// Bots
// ---------------------------------------------------------------------------

const botsDoc = "bots"

type botsFile struct {
	List []*bots.Script `json:"list"`
}

// botHost is all that a bot can reach.
type botHost struct{ a *App }

func (h botHost) Say(space, bot, room, text, reply string) error {
	return do(h.a, func(e *core.Engine) error { return e.BotSay(space, bot, room, text, reply) })
}

func (h botHost) React(space, bot, msg, emoji string) error {
	return do(h.a, func(e *core.Engine) error { return e.BotReact(space, bot, msg, emoji) })
}

func (h botHost) Rooms(space, bot string) (out map[string]string) {
	run(h.a, func(e *core.Engine) { out = e.BotRooms(space, bot) })
	return
}

func (h botHost) Name(space, bot string) (name string) {
	run(h.a, func(e *core.Engine) {
		if b := e.BotOf(space, bot); b != nil {
			name = b.Name
		}
	})
	return
}

// Commands tells the community what the bot answers to, when that changed.
func (h botHost) Commands(space, bot string, list []core.BotCommand) {
	run(h.a, func(e *core.Engine) {
		if b := e.BotOf(space, bot); b != nil && !slices.Equal(b.Commands, list) {
			b.Commands = list
			_, _ = e.PutBot(space, *b)
		}
	})
}

func (h botHost) Keep(space, bot string, data map[string]json.RawMessage) {
	_ = h.a.editBots(func(f *botsFile) {
		if s := f.find(space, bot); s != nil {
			s.Data = data
		}
	})
}

func (h botHost) Changed(space, bot string) {
	h.a.emit("bots", map[string]string{"space": space, "bot": bot})
}

func (f *botsFile) find(space, id string) *bots.Script {
	for _, s := range f.List {
		if s.Space == space && s.ID == id {
			return s
		}
	}
	return nil
}

func (a *App) editBots(fn func(f *botsFile)) error {
	a.botMu.Lock()
	defer a.botMu.Unlock()
	var f botsFile
	if _, err := a.vault.LoadDoc(botsDoc, &f); err != nil {
		return err
	}
	fn(&f)
	return a.vault.SaveDoc(botsDoc, &f)
}

func (a *App) readBots() (f botsFile) {
	a.botMu.Lock()
	defer a.botMu.Unlock()
	_, _ = a.vault.LoadDoc(botsDoc, &f)
	return f
}

// startBots wakes up the ones that were running here.
func (a *App) startBots(e *core.Engine) {
	if !bots.Available || a.node {
		return
	}
	for _, s := range a.readBots().List {
		if s.On && s.Home == a.vault.Device() && e.BotOf(s.Space, s.ID) != nil {
			_ = a.bots.Start(*s)
		}
	}
}

// BotMine is a bot of ours with what only its owner sees.
type BotMine struct {
	ID     string          `json:"id"`
	Kind   string          `json:"kind"`
	Code   string          `json:"code"`
	Config json.RawMessage `json:"config,omitempty"`
	On     bool            `json:"on"`
	Here   bool            `json:"here"` // it runs in this device
	bots.State
}

func (a *App) Bots(space string) ([]BotMine, error) {
	out := []BotMine{}
	if _, err := a.engine(); err != nil {
		return out, err
	}
	for _, s := range a.readBots().List {
		if s.Space == space {
			out = append(out, BotMine{s.ID, s.Kind, s.Code, s.Config, s.On, s.Home == a.vault.Device(), a.bots.State(space, s.ID)})
		}
	}
	return out, nil
}

// BotDraft is a bot as its owner writes it. A nil icon leaves the one it has.
type BotDraft struct {
	ID       string          `json:"id"`
	Name     string          `json:"name"`
	Icon     *string         `json:"icon"`
	Desc     string          `json:"desc"`
	Channels []string        `json:"chs"`
	Kind     string          `json:"kind"`
	Code     string          `json:"code"`
	Config   json.RawMessage `json:"config"`
	On       bool            `json:"on"`
}

func (a *App) SaveBot(space string, d BotDraft) (string, error) {
	if !bots.Available {
		return "", errors.New("only_computer")
	}
	if len(d.Code) > bots.MaxCode || len(d.Config) > bots.MaxCode {
		return "", errors.New("too_large")
	}
	return get(a, func(e *core.Engine) (string, error) {
		b := core.Bot{ID: d.ID, Name: d.Name, Desc: d.Desc, Channels: d.Channels}
		if old := e.BotOf(space, d.ID); old != nil {
			b.Icon, b.Commands = old.Icon, old.Commands
		}
		if d.Icon != nil {
			b.Icon = *d.Icon
		}
		id, err := e.PutBot(space, b)
		if err != nil {
			return "", err
		}
		var s bots.Script
		err = a.editBots(func(f *botsFile) {
			x := f.find(space, id)
			if x == nil {
				x = &bots.Script{Space: space, ID: id}
				f.List = append(f.List, x)
			}
			x.Kind, x.Code, x.Config, x.On, x.Home = d.Kind, d.Code, d.Config, d.On, a.vault.Device()
			s = *x
		})
		if err != nil {
			return "", err
		}
		if !d.On {
			a.bots.Stop(space, id)
			return id, nil
		}
		_ = a.bots.Start(s) // what fails is in its state, next to its log
		return id, nil
	})
}

func (a *App) RunBot(space, id string, on bool) error {
	return do(a, func(e *core.Engine) error {
		var s *bots.Script
		if err := a.editBots(func(f *botsFile) {
			if x := f.find(space, id); x != nil {
				x.On, x.Home = on, a.vault.Device()
				n := *x
				s = &n
			}
		}); err != nil {
			return err
		}
		if s == nil || e.BotOf(space, id) == nil {
			return errors.New("gone")
		}
		if !on {
			a.bots.Stop(space, id)
			return nil
		}
		return a.bots.Start(*s)
	})
}

// DropBot takes a bot away from its community and forgets its program.
func (a *App) DropBot(space, id string) error {
	return do(a, func(e *core.Engine) error {
		if err := e.DeleteBot(space, id); err != nil {
			return err
		}
		a.bots.Stop(space, id)
		return a.editBots(func(f *botsFile) {
			f.List = slices.DeleteFunc(f.List, func(s *bots.Script) bool { return s.Space == space && s.ID == id })
		})
	})
}

// ---------------------------------------------------------------------------
// Keys during a call
// ---------------------------------------------------------------------------

// HoldKeys watches the keys chosen for calls also while another program is in front, such as a
// game. It only looks at those keys, only during a call, and never sees what anyone types.
func (a *App) HoldKeys(on bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.keyStop != nil {
		a.keyStop()
		a.keyStop = nil
	}
	set := a.set
	talk, mute := winutil.KeyOf(set.PushToTalk), winutil.KeyOf(set.MuteKey)
	if !on || !set.GlobalKeys || !winutil.CanWatchKeys || talk == 0 && mute == 0 {
		return false
	}
	ctx, stop := context.WithCancel(a.context())
	a.keyStop = stop
	go func() {
		tick := time.NewTicker(12 * time.Millisecond)
		defer tick.Stop()
		was := map[string]bool{}
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			for name, key := range map[string]int{"talk": talk, "mute": mute} {
				if key == 0 {
					continue
				}
				if down := winutil.KeyDown(key); down != was[name] {
					was[name] = down
					a.emit("keys", map[string]any{"key": name, "down": down})
				}
			}
		}
	}()
	return true
}
