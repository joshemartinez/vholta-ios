//go:build !android && !ios && !headless

package bots

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"acr/internal/core"
)

type fake struct {
	mu   sync.Mutex
	said []string
	cmds []core.BotCommand
	data map[string]json.RawMessage
}

func (f *fake) Say(_, _, room, text, reply string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.said = append(f.said, room+"|"+text+"|"+reply)
	return nil
}
func (f *fake) React(_, _, msg, emoji string) error { return f.Say("", "", msg, emoji, "react") }
func (f *fake) Rooms(_, _ string) map[string]string {
	return map[string]string{"c1": "general", "c2": "avisos"}
}
func (f *fake) Name(_, _ string) string { return "Bot" }
func (f *fake) Commands(_, _ string, l []core.BotCommand) {
	f.mu.Lock()
	f.cmds = l
	f.mu.Unlock()
}
func (f *fake) Keep(_, _ string, d map[string]json.RawMessage) {
	f.mu.Lock()
	f.data = d
	f.mu.Unlock()
}
func (f *fake) Changed(_, _ string) {}

func (f *fake) all() string { f.mu.Lock(); defer f.mu.Unlock(); return strings.Join(f.said, "\n") }

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(8 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out: " + what)
		}
	}
}

func hear(r *Runner, text string) {
	r.Hear(core.Heard{Space: "s", Bot: "b", Kind: "msg", ID: "m1", Ch: "c1", ChN: "general", Text: text, From: "u1", Name: "Ana"})
}

func TestBotAnswers(t *testing.T) {
	t.Parallel()
	f := &fake{}
	r := New(f)
	defer r.StopAll()
	err := r.Start(Script{Space: "s", ID: "b", Config: json.RawMessage(`{"hola":["buenas"]}`), Data: map[string]json.RawMessage{"n": json.RawMessage("4")}, Code: `
		bot.command('/Suma', 'suma números', (m, args) => m.reply(String(args.map(Number).reduce((a, b) => a + b, 0))));
		bot.on('message', (m) => { if (m.text === 'hola') { m.send(config.hola[0] + ' ' + m.author.mention + ' en ' + m.channel); m.react('👋'); } });
		bot.on('join', (u) => bot.send('#Avisos', 'llegó ' + u.name));
		bot.command('cuenta', '', (m) => { const n = bot.get('n', 0) + 1; bot.set('n', n); bot.log('van', n); m.reply('van ' + n + ' ' + bot.channels().join()); });
		bot.after(0.05, () => bot.send('general', 'tarde'));
	`})
	if err != nil {
		t.Fatal(err, r.State("s", "b"))
	}
	if len(f.cmds) != 2 || f.cmds[0].Name != "suma" {
		t.Fatal(f.cmds)
	}
	hear(r, "/suma 2 3 10")
	hear(r, "hola")
	hear(r, "/cuenta")
	hear(r, "/nadie")
	r.Hear(core.Heard{Space: "s", Bot: "b", Kind: "join", From: "u2", Name: "Beto"})
	for _, want := range []string{"c1|15|m1", "c1|buenas <@u1> en general|", "m1|👋|react", "c2|llegó Beto|", "c1|van 5 avisos,general|m1", "c1|tarde|"} {
		wait(t, want, func() bool { return strings.Contains(f.all(), want) })
	}
	wait(t, "it remembers", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return string(f.data["n"]) == "5" })
	if s := r.State("s", "b"); !s.Running || len(s.Log) != 1 || s.Log[0].Text != "van 5" {
		t.Fatalf("%+v", s)
	}
	r.Stop("s", "b")
	hear(r, "/suma 1 1")
	time.Sleep(30 * time.Millisecond)
	if strings.Contains(f.all(), "c1|2|m1") {
		t.Fatal("it answers after being stopped")
	}
}

func TestBotCannotHurt(t *testing.T) {
	t.Parallel()
	f := &fake{}
	for name, code := range map[string]string{
		"loop":    `while (true) {}`,
		"memory":  `const a = []; while (true) a.push('x'.repeat(100000) + a.length);`,
		"huge":    `'x'.repeat(1e9)`,
		"pad":     `'x'.padEnd(1e9)`,
		"buffer":  `new ArrayBuffer(8e9)`,
		"regexp":  `/(?=(a+))\1*b(a+)+$/.test('a'.repeat(60) + '!') || /^(?:(a+)+)\1$(?!x)/.test('a'.repeat(45) + '!'); throw new Error('out')`,
		"deep":    `(function f() { f(); })()`,
		"syntax":  `bot.on('message', (m => {`,
		"early":   `bot.send('general', 'x')`,
		"network": `fetch('http://127.0.0.1')`,
		"require": `require('fs')`,
		"process": `process.exit()`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r := New(f)
			defer r.StopAll()
			at := time.Now()
			err := r.Start(Script{Space: "s", ID: "b", Code: code})
			s := r.State("s", "b")
			if err == nil || s.Running || s.Error == "" {
				t.Fatal("it runs", s)
			}
			if took := time.Since(at); took > 6*time.Second {
				t.Fatal("it took", took)
			}
			t.Log(s.Error)
		})
	}
}

func TestBotFloodAndErrors(t *testing.T) { // not next to the ones that eat memory
	f := &fake{}
	r := New(f)
	defer r.StopAll()
	if err := r.Start(Script{Space: "s", ID: "b", Code: `
		bot.command('muchos', '', (m) => { for (let i = 0; i < 100; i++) m.send('spam ' + i); });
		bot.command('rompe', '', () => { nada.de.esto(); });
		bot.command('lento', '', () => { for (;;) {} });
		bot.command('vive', '', (m) => m.reply('sí'));`}); err != nil {
		t.Fatal(err)
	}
	hear(r, "/muchos")
	hear(r, "/rompe")
	hear(r, "/lento")
	defer func() { t.Log(r.State("s", "b").Log) }()
	wait(t, "the log says so", func() bool {
		all := ""
		for _, l := range r.State("s", "b").Log {
			all += l.Text + "\n"
		}
		return strings.Contains(all, "too_many_messages") && strings.Contains(all, "nada") && strings.Contains(all, "too_slow")
	})
	if n := strings.Count(f.all(), "spam"); n != burst {
		t.Fatal("sent", n)
	}
	time.Sleep(4 * time.Second)
	hear(r, "/vive")
	wait(t, "it is still alive", func() bool { return strings.Contains(f.all(), "|sí|") })
}
