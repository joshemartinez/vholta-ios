//go:build !android && !ios && !headless

// Package bots runs the little programs that people write for their communities. A bot lives inside
// the app of its owner: it opens no port, reaches no network and no file, and all it knows is what
// its community lets it hear.
package bots

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dlclark/regexp2/v2"
	"github.com/dop251/goja"

	"acr/internal/core"
)

const (
	MaxCode    = 64 << 10
	maxData    = 64 << 10
	turn       = 2 * time.Second // the longest a bot may think about something
	maxGrowth  = 192 << 20       // and how much memory it may take meanwhile
	maxLog     = 120
	burst      = 5  // messages in five seconds
	perMinute  = 30 // and in a minute
	maxPending = 200
)

// Available tells whether this build can run bots.
const Available = true

func init() { regexp2.DefaultMatchTimeout = time.Second }

// Script is a bot as its owner keeps it, inside the vault.
type Script struct {
	Space  string                     `json:"space"`
	ID     string                     `json:"id"`
	Kind   string                     `json:"kind,omitempty"` // which ready-made one it came from
	Code   string                     `json:"code"`
	Config json.RawMessage            `json:"config,omitempty"`
	On     bool                       `json:"on"`
	Home   string                     `json:"home,omitempty"` // the device where it runs
	Data   map[string]json.RawMessage `json:"data,omitempty"`
}

// Host is what a bot can reach.
type Host interface {
	Say(space, bot, room, text, reply string) error
	React(space, bot, msg, emoji string) error
	Rooms(space, bot string) map[string]string // where it may write: ID -> name
	Name(space, bot string) string
	Commands(space, bot string, list []core.BotCommand)
	Keep(space, bot string, data map[string]json.RawMessage)
	Changed(space, bot string)
}

type Line struct {
	At   int64  `json:"at"`
	Text string `json:"text"`
	Bad  bool   `json:"bad,omitempty"`
}

type State struct {
	Running bool   `json:"running"`
	Error   string `json:"error,omitempty"`
	Log     []Line `json:"log"`
}

type Runner struct {
	host Host
	mu   sync.Mutex
	list map[string]*bot
	logs map[string][]Line
	errs map[string]string
}

func New(h Host) *Runner {
	return &Runner{host: h, list: map[string]*bot{}, logs: map[string][]Line{}, errs: map[string]string{}}
}

type bot struct {
	r    *Runner
	s    Script
	in   chan func()
	done chan struct{}
	once sync.Once

	vm     *goja.Runtime
	on     map[string][]goja.Callable
	cmds   []core.BotCommand
	run    map[string]goja.Callable
	ready  bool
	ticks  []*time.Ticker
	sent   []time.Time
	muted  bool
	saveAt *time.Timer
}

func key(space, id string) string { return space + "/" + id }

// Start runs a bot, replacing the copy that was running.
func (r *Runner) Start(s Script) error {
	if len(s.Code) > MaxCode {
		return errors.New("too_large")
	}
	r.Stop(s.Space, s.ID)
	b := &bot{r: r, s: s, in: make(chan func(), maxPending), done: make(chan struct{}), on: map[string][]goja.Callable{}, run: map[string]goja.Callable{}}
	k := key(s.Space, s.ID)
	r.mu.Lock()
	r.list[k] = b
	delete(r.errs, k)
	r.mu.Unlock()
	if b.s.Data == nil {
		b.s.Data = map[string]json.RawMessage{}
	}
	if err := b.begin(); err != nil {
		b.fail(err)
		b.stop()
		r.mu.Lock()
		if r.list[k] == b {
			delete(r.list, k)
		}
		r.errs[k] = message(err)
		r.mu.Unlock()
		r.host.Changed(s.Space, s.ID)
		return errors.New("bot_error")
	}
	go b.live()
	r.host.Commands(s.Space, s.ID, b.cmds)
	r.host.Changed(s.Space, s.ID)
	return nil
}

func (r *Runner) Stop(space, id string) {
	r.mu.Lock()
	b := r.list[key(space, id)]
	delete(r.list, key(space, id))
	delete(r.errs, key(space, id))
	r.mu.Unlock()
	if b != nil {
		b.stop()
		r.host.Changed(space, id)
	}
}

func (r *Runner) StopAll() {
	r.mu.Lock()
	list := r.list
	r.list = map[string]*bot{}
	r.logs, r.errs = map[string][]Line{}, map[string]string{}
	r.mu.Unlock()
	for _, b := range list {
		b.stop()
	}
}

func (r *Runner) State(space, id string) State {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := key(space, id)
	return State{Running: r.list[k] != nil, Error: r.errs[k], Log: append([]Line{}, r.logs[k]...)}
}

// Hear passes on what the community said. It never waits.
func (r *Runner) Hear(h core.Heard) {
	r.mu.Lock()
	b := r.list[key(h.Space, h.Bot)]
	r.mu.Unlock()
	if b == nil {
		return
	}
	select {
	case b.in <- func() { b.hear(h) }:
	default: // too much at once: it misses some
	}
}

func (b *bot) stop() {
	b.once.Do(func() {
		close(b.done)
		b.vm.Interrupt("stopped")
	})
}

func (b *bot) live() {
	defer func() {
		for _, t := range b.ticks {
			t.Stop()
		}
	}()
	for {
		select {
		case <-b.done:
			return
		case fn := <-b.in:
			fn()
		}
	}
}

func (b *bot) log(bad bool, text string) {
	r, k := b.r, key(b.s.Space, b.s.ID)
	if len(text) > 500 {
		text = strings.ToValidUTF8(text[:500], "") + "…"
	}
	r.mu.Lock()
	l := append(r.logs[k], Line{time.Now().UnixMilli(), text, bad})
	r.logs[k] = l[max(0, len(l)-maxLog):]
	r.mu.Unlock()
	r.host.Changed(b.s.Space, b.s.ID)
}

func message(err error) string {
	var stop *goja.InterruptedError
	if errors.As(err, &stop) {
		return fmt.Sprint(stop.Value())
	}
	var deep *goja.StackOverflowError
	if errors.As(err, &deep) {
		return "too_deep"
	}
	text := err.Error()
	var ex *goja.Exception
	if errors.As(err, &ex) {
		text = ex.String()
	}
	// What went wrong and in which line, without our own insides.
	head, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	head = strings.TrimPrefix(head, "SyntaxError: SyntaxError")
	if at := line.FindString(text); at != "" && !strings.Contains(head, at) {
		head += " (" + at + ")"
	}
	return strings.TrimPrefix(head, ": ")
}

var line = regexp.MustCompile(`bot\.js:\d+`)

func (b *bot) fail(err error) { b.log(true, message(err)) }

// think runs something of the bot with a limit of time and memory.
func (b *bot) think(fn func() error) (err error) {
	select {
	case <-b.done:
		return nil
	default:
	}
	b.vm.ClearInterrupt()
	end := make(chan struct{})
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		base, limit := m.HeapAlloc, time.After(turn)
		look := time.NewTicker(25 * time.Millisecond)
		defer look.Stop()
		for {
			select {
			case <-end:
				return
			case <-b.done:
				b.vm.Interrupt("stopped")
				return
			case <-limit:
				b.vm.Interrupt("too_slow")
				return
			case <-look.C:
				runtime.ReadMemStats(&m)
				if m.HeapAlloc > base+maxGrowth {
					b.vm.Interrupt("too_much_memory")
					return
				}
			}
		}
	}()
	defer func() {
		close(end)
		<-watched
		if x := recover(); x != nil {
			err = fmt.Errorf("%v", x)
		}
	}()
	return fn()
}

func (b *bot) call(fn goja.Callable, args ...any) {
	vals := make([]goja.Value, len(args))
	for i, a := range args {
		vals[i] = b.vm.ToValue(a)
	}
	err := b.think(func() error {
		v, err := fn(goja.Undefined(), vals...)
		if err == nil {
			if p, ok := v.Export().(*goja.Promise); ok && p.State() == goja.PromiseStateRejected {
				return fmt.Errorf("%v", p.Result())
			}
		}
		return err
	})
	if err != nil {
		b.fail(err)
	}
}

// room finds a channel by its name or its ID.
func (b *bot) room(name string) string {
	name = strings.TrimPrefix(strings.TrimSpace(name), "#")
	rooms := b.r.host.Rooms(b.s.Space, b.s.ID)
	if _, ok := rooms[name]; ok {
		return name
	}
	var ids []string
	for id := range rooms {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		if strings.EqualFold(rooms[id], name) {
			return id
		}
	}
	if name == "" && len(ids) > 0 {
		return ids[0]
	}
	return ""
}

func (b *bot) say(room, text, reply string) {
	now := time.Now()
	keep := b.sent[:0]
	near := 0
	for _, t := range b.sent {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
			if now.Sub(t) < 5*time.Second {
				near++
			}
		}
	}
	b.sent = keep
	if near >= burst || len(b.sent) >= perMinute {
		if !b.muted {
			b.muted = true
			b.log(true, "too_many_messages")
		}
		return
	}
	b.muted = false
	b.sent = append(b.sent, now)
	if err := b.r.host.Say(b.s.Space, b.s.ID, room, text, reply); err != nil {
		b.log(true, err.Error())
	}
}

func text(v goja.Value) string {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return ""
	}
	return v.String()
}

func (b *bot) hear(h core.Heard) {
	vm := b.vm
	who := vm.NewObject()
	_ = who.Set("id", h.From)
	_ = who.Set("name", h.Name)
	_ = who.Set("mention", "<@"+h.From+">")
	if h.Kind == "join" {
		for _, fn := range b.on["join"] {
			b.call(fn, who)
		}
		return
	}
	m := vm.NewObject()
	_ = m.Set("id", h.ID)
	_ = m.Set("text", h.Text)
	_ = m.Set("author", who)
	_ = m.Set("channel", h.ChN)
	_ = m.Set("at", h.At)
	_ = m.Set("reply", func(c goja.FunctionCall) goja.Value {
		b.say(h.Ch, text(c.Argument(0)), h.ID)
		return goja.Undefined()
	})
	_ = m.Set("send", func(c goja.FunctionCall) goja.Value {
		b.say(h.Ch, text(c.Argument(0)), "")
		return goja.Undefined()
	})
	_ = m.Set("react", func(c goja.FunctionCall) goja.Value {
		if err := b.r.host.React(b.s.Space, b.s.ID, h.ID, text(c.Argument(0))); err != nil {
			b.log(true, err.Error())
		}
		return goja.Undefined()
	})
	if name, rest, ok := command(h.Text); ok && b.run[name] != nil {
		args := []string{}
		if rest != "" {
			args = strings.Fields(rest)
		}
		_ = m.Set("rest", rest)
		b.call(b.run[name], m, args)
		return
	}
	for _, fn := range b.on["message"] {
		b.call(fn, m)
	}
}

func command(line string) (name, rest string, ok bool) {
	line, ok = strings.CutPrefix(strings.TrimSpace(line), "/")
	if !ok {
		return "", "", false
	}
	name, rest, _ = strings.Cut(line, " ")
	return strings.ToLower(name), strings.TrimSpace(rest), true
}

// Taken away from the language: ways of asking for huge amounts of memory at once.
const fence = `(() => {
  const most = 200000;
  for (const name of ['repeat', 'padStart', 'padEnd']) {
    const real = String.prototype[name];
    Object.defineProperty(String.prototype, name, { value(n, ...more) {
      if ((name === 'repeat' ? this.length * n : n) > most) throw new RangeError('too long');
      return real.call(this, n, ...more);
    } });
  }
  for (const name of ['ArrayBuffer', 'SharedArrayBuffer', 'DataView', 'Int8Array', 'Uint8Array', 'Uint8ClampedArray', 'Int16Array', 'Uint16Array', 'Int32Array',
    'Uint32Array', 'Float16Array', 'Float32Array', 'Float64Array', 'BigInt64Array', 'BigUint64Array', 'eval', 'Function']) delete globalThis[name];
  const f = Object.getPrototypeOf(function () {});
  Object.defineProperty(f, 'constructor', { value: undefined });
})();`

func (b *bot) begin() error {
	b.vm = goja.New()
	vm := b.vm
	vm.SetMaxCallStackSize(400)
	if _, err := vm.RunString(fence); err != nil {
		return err
	}
	bad := func(what string) { panic(vm.NewTypeError(what)) }
	api := vm.NewObject()
	set := func(name string, fn func(c goja.FunctionCall) goja.Value) { _ = api.Set(name, fn) }
	_ = api.Set("name", b.r.host.Name(b.s.Space, b.s.ID))
	set("on", func(c goja.FunctionCall) goja.Value {
		what := text(c.Argument(0))
		fn, ok := goja.AssertFunction(c.Argument(1))
		if !ok || what != "message" && what != "join" {
			bad("bot.on('message' | 'join', function)")
		}
		if len(b.on[what]) < 20 {
			b.on[what] = append(b.on[what], fn)
		}
		return goja.Undefined()
	})
	set("command", func(c goja.FunctionCall) goja.Value {
		name := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(text(c.Argument(0))), "/"))
		fn, ok := goja.AssertFunction(c.Argument(2))
		if !ok || name == "" || strings.ContainsAny(name, " \n") {
			bad("bot.command(name, description, function)")
		}
		if b.run[name] == nil && len(b.cmds) < 40 {
			b.cmds = append(b.cmds, core.BotCommand{Name: name, Desc: text(c.Argument(1))})
		}
		b.run[name] = fn
		return goja.Undefined()
	})
	set("every", func(c goja.FunctionCall) goja.Value {
		minutes := c.Argument(0).ToFloat()
		fn, ok := goja.AssertFunction(c.Argument(1))
		if !ok || !(minutes >= 1 && minutes <= 60*24*30) {
			bad("bot.every(minutes, function)")
		}
		b.later(time.Duration(minutes*float64(time.Minute)), true, fn)
		return goja.Undefined()
	})
	set("after", func(c goja.FunctionCall) goja.Value {
		seconds := c.Argument(0).ToFloat()
		fn, ok := goja.AssertFunction(c.Argument(1))
		if !ok || !(seconds >= 0 && seconds <= 86400*30) {
			bad("bot.after(seconds, function)")
		}
		b.later(time.Duration(seconds*float64(time.Second)), false, fn)
		return goja.Undefined()
	})
	set("send", func(c goja.FunctionCall) goja.Value {
		if !b.ready {
			bad("bot.send only works inside a function")
		}
		room := b.room(text(c.Argument(0)))
		if room == "" {
			b.log(true, "bot_channel")
			return goja.Undefined()
		}
		b.say(room, text(c.Argument(1)), "")
		return goja.Undefined()
	})
	set("channels", func(goja.FunctionCall) goja.Value {
		var names []string
		for _, n := range b.r.host.Rooms(b.s.Space, b.s.ID) {
			names = append(names, n)
		}
		sort.Strings(names)
		return vm.ToValue(names)
	})
	set("get", func(c goja.FunctionCall) goja.Value {
		raw, ok := b.s.Data[text(c.Argument(0))]
		var v any
		if !ok || json.Unmarshal(raw, &v) != nil {
			return c.Argument(1)
		}
		return b.parse(raw)
	})
	set("set", func(c goja.FunctionCall) goja.Value {
		k := text(c.Argument(0))
		if goja.IsUndefined(c.Argument(1)) || goja.IsNull(c.Argument(1)) {
			delete(b.s.Data, k)
			b.saveSoon()
			return goja.Undefined()
		}
		raw, err := json.Marshal(c.Argument(1))
		if err != nil {
			bad("bot.set(key, value)")
		}
		size := len(k) + len(raw)
		for n, v := range b.s.Data {
			if n != k {
				size += len(n) + len(v)
			}
		}
		if size > maxData {
			bad("no room left for that")
		}
		b.s.Data[k] = raw
		b.saveSoon()
		return goja.Undefined()
	})
	set("log", func(c goja.FunctionCall) goja.Value {
		var parts []string
		for _, a := range c.Arguments {
			parts = append(parts, text(a))
		}
		b.log(false, strings.Join(parts, " "))
		return goja.Undefined()
	})
	_ = vm.Set("bot", api)
	console := vm.NewObject()
	_ = console.Set("log", api.Get("log"))
	_ = vm.Set("console", console)
	config := goja.Value(vm.NewObject())
	if len(b.s.Config) > 0 {
		config = b.parse(b.s.Config)
	}
	_ = vm.Set("config", config)
	err := b.think(func() error {
		_, err := vm.RunScript("bot.js", b.s.Code)
		return err
	})
	b.ready = err == nil
	return err
}

// parse gives plain values of the language, not views of ours.
func (b *bot) parse(raw []byte) goja.Value {
	json, ok := b.vm.Get("JSON").(*goja.Object)
	if !ok {
		return goja.Undefined()
	}
	fn, ok := goja.AssertFunction(json.Get("parse"))
	if !ok {
		return goja.Undefined()
	}
	v, err := fn(json, b.vm.ToValue(string(raw)))
	if err != nil {
		return goja.Undefined()
	}
	return v
}

func (b *bot) later(d time.Duration, again bool, fn goja.Callable) {
	if len(b.ticks) >= 200 {
		panic(b.vm.NewTypeError("too many timers"))
	}
	t := time.NewTicker(max(d, 50*time.Millisecond))
	b.ticks = append(b.ticks, t)
	go func() {
		for {
			select {
			case <-b.done:
				return
			case <-t.C:
				select {
				case b.in <- func() {
					if !again {
						b.untick(t)
					}
					b.call(fn)
				}:
				case <-b.done:
					return
				}
				if !again {
					t.Stop()
					return
				}
			}
		}
	}()
}

func (b *bot) untick(t *time.Ticker) {
	for i, x := range b.ticks {
		if x == t {
			b.ticks = append(b.ticks[:i], b.ticks[i+1:]...)
			return
		}
	}
}

func (b *bot) saveSoon() {
	if b.saveAt != nil {
		return
	}
	b.saveAt = time.AfterFunc(time.Second, func() {
		select {
		case b.in <- func() {
			b.saveAt = nil
			data := make(map[string]json.RawMessage, len(b.s.Data))
			for k, v := range b.s.Data {
				data[k] = v
			}
			b.r.host.Keep(b.s.Space, b.s.ID, data)
		}:
		case <-b.done:
		}
	})
}
