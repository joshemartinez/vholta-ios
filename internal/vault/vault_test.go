package vault

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"acr/internal/core"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func open(t *testing.T, dir string) *Vault {
	t.Helper()
	v, err := Open(dir, fake)
	must(t, err)
	return v
}

func made(t *testing.T) (*Vault, string) {
	t.Helper()
	dir := t.TempDir()
	v := open(t, dir)
	if !v.State().New {
		t.Fatal("not new")
	}
	must(t, v.Create(nil))
	t.Cleanup(func() { v.Lock(); v.mu.Lock(); v.forget(); v.mu.Unlock() })
	return v, dir
}

func who(t *testing.T, v *Vault) string {
	t.Helper()
	id, err := v.Identity()
	must(t, err)
	return id.ID
}

func grep(t *testing.T, dir, text string) bool {
	t.Helper()
	found := false
	must(t, filepath.Walk(dir, func(p string, i os.FileInfo, err error) error {
		if err != nil || i.IsDir() {
			return err
		}
		raw, err := os.ReadFile(p)
		found = found || bytes.Contains(raw, []byte(text)) || strings.Contains(p, text)
		return err
	}))
	return found
}

func TestPasswordPinAndPanic(t *testing.T) {
	v, dir := made(t)
	me, device := who(t, v), v.Device()
	must(t, v.SaveDoc("people", map[string]string{"nota": "secretísimo"}))
	if err := v.SetPassword("", "corta"); !errors.Is(err, ErrShort) {
		t.Fatal("short password", err)
	}
	must(t, v.SetPassword("", "contraseña buena"))
	if grep(t, dir, `"seed"`) {
		t.Fatal("the plain keyring is still there")
	}
	if err := v.SetPin("otra", "1234"); !errors.Is(err, ErrWrong) {
		t.Fatal("pin without password", err)
	}
	if err := v.SetPin("contraseña buena", "12a4"); !errors.Is(err, ErrPin) {
		t.Fatal("bad pin", err)
	}
	must(t, v.SetPin("contraseña buena", "1234"))
	if err := v.SetPanic("contraseña buena", "1234"); !errors.Is(err, ErrSamePin) {
		t.Fatal("same pin", err)
	}
	must(t, v.SetPanic("contraseña buena", "9999"))
	if s := v.State(); !s.Password || s.Pin != 4 || !s.Panic || s.Locked {
		t.Fatalf("%+v", s)
	}
	if !v.Lock() {
		t.Fatal("lock")
	}
	if _, err := v.Identity(); !errors.Is(err, ErrLocked) {
		t.Fatal("identity while locked")
	}
	if err := v.SaveDoc("x", 1); !errors.Is(err, ErrLocked) {
		t.Fatal("write while locked")
	}
	if err := v.Unlock("mala", false); !errors.Is(err, ErrWrong) {
		t.Fatal(err)
	}
	must(t, v.Unlock("1234", true))
	if who(t, v) != me || v.Device() != device {
		t.Fatal("someone else came out")
	}
	// Wrong PINs are counted on disk.
	v.Lock()
	for i := 0; i < maxPinTries-1; i++ {
		if err := v.Unlock("0000", true); !errors.Is(err, ErrWrong) {
			t.Fatal(i, err)
		}
	}
	v = open(t, dir)
	if err := v.Unlock("0000", true); !errors.Is(err, ErrPinTries) {
		t.Fatal(err)
	}
	if err := v.Unlock("1234", true); !errors.Is(err, ErrPinTries) || !v.State().PinDead {
		t.Fatal("blocked pin works", err)
	}
	must(t, v.Unlock("contraseña buena", false))
	v.Lock()
	must(t, v.Unlock("1234", true)) // the password gave the tries back
	// A new password keeps the data.
	must(t, v.SetPassword("contraseña buena", "otra contraseña"))
	v = open(t, dir)
	if err := v.Unlock("contraseña buena", false); !errors.Is(err, ErrWrong) {
		t.Fatal("old password works")
	}
	must(t, v.Unlock("otra contraseña", false))
	doc := map[string]string{}
	if ok, err := v.LoadDoc("people", &doc); !ok || err != nil || doc["nota"] != "secretísimo" {
		t.Fatal("data lost", ok, err)
	}
	// The panic PIN works in the password field too, and leaves nothing.
	must(t, v.SetPanic("otra contraseña", "5555"))
	must(t, os.WriteFile(filepath.Join(dir, "settings.json"), []byte("{}"), 0o600))
	v = open(t, dir)
	if v.State().Panic {
		t.Fatal("the panic PIN shows while locked")
	}
	if err := v.Unlock("5555", false); !errors.Is(err, ErrPanic) {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 || !v.State().New {
		t.Fatal("something survived", left)
	}
	must(t, v.Create(nil))
	if who(t, v) == me {
		t.Fatal("same identity after wiping")
	}
}

func TestRemovePassword(t *testing.T) {
	v, dir := made(t)
	me := who(t, v)
	must(t, v.SetPassword("", "contraseña"))
	if err := v.RemovePassword("no"); !errors.Is(err, ErrWrong) {
		t.Fatal(err)
	}
	must(t, v.RemovePassword("contraseña"))
	code := v.Rescue()
	v = open(t, dir)
	if s := v.State(); s.Locked || s.Password || s.Guard != "fake" || who(t, v) != me || code == "" || v.Rescue() != code {
		t.Fatalf("%+v", s)
	}
}

func records(t *testing.T, l core.Log) []string {
	t.Helper()
	var out []string
	must(t, l.Replay(func(b []byte) error { out = append(out, string(b)); return nil }))
	return out
}

func TestJournal(t *testing.T) {
	v, dir := made(t)
	open := func() core.Log {
		v.mu.Lock()
		if l := v.logs["sala"]; l != nil {
			_ = l.Close()
		}
		v.mu.Unlock()
		l, err := v.OpenLog("sala")
		must(t, err)
		return l
	}
	l := open()
	if len(records(t, l)) != 0 {
		t.Fatal("not empty")
	}
	for i := 0; i < 50; i++ {
		must(t, l.Append([][]byte{[]byte(fmt.Sprint("mensaje ", i)), {}}, i%10 == 0))
	}
	l = open()
	must(t, l.Append([][]byte{[]byte("último")}, true)) // without reading first
	if r := records(t, l); len(r) != 101 || r[0] != "mensaje 0" || r[100] != "último" {
		t.Fatal(len(r))
	}
	if grep(t, dir, "mensaje") || grep(t, dir, "sala") {
		t.Fatal("readable on disk")
	}
	path := l.(*journal).path

	// Power cut in the middle of a record.
	must(t, l.Close())
	raw, err := os.ReadFile(path)
	must(t, err)
	must(t, os.WriteFile(path, raw[:len(raw)-7], 0o600))
	l = open()
	if r := records(t, l); len(r) != 100 {
		t.Fatal("torn record", len(r))
	}
	must(t, l.Append([][]byte{[]byte("sigue")}, true))
	l = open()
	if r := records(t, l); len(r) != 101 || r[100] != "sigue" {
		t.Fatal("after a torn record", len(r))
	}

	// Forgetting for good.
	must(t, l.Rewrite([][]byte{[]byte("uno"), []byte("dos")}))
	must(t, l.Append([][]byte{[]byte("tres")}, true))
	l = open()
	if r := records(t, l); strings.Join(r, ",") != "uno,dos,tres" {
		t.Fatal(r)
	}

	// Tampering: what was before stays, the rest is set aside.
	must(t, l.Close())
	raw, err = os.ReadFile(path)
	must(t, err)
	raw[len(raw)-3] ^= 1
	must(t, os.WriteFile(path, raw, 0o600))
	l = open()
	if r := records(t, l); strings.Join(r, ",") != "uno,dos" {
		t.Fatal(r)
	}
	if bad, _ := filepath.Glob(path + ".bad-*"); len(bad) != 1 {
		t.Fatal("damaged copy not kept")
	}
	must(t, l.Remove())
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("not removed")
	}
	if l = open(); len(records(t, l)) != 0 {
		t.Fatal("came back")
	}
}

func bring(v *Vault, raw []byte, password string) error {
	b, err := v.ReadBackup(bytes.NewReader(raw), password)
	if err != nil {
		return err
	}
	defer b.Discard()
	return v.Restore(b)
}

func TestBackup(t *testing.T) {
	v, _ := made(t)
	me := who(t, v)
	must(t, v.SetOnionKey("ED25519-V3:abc"))
	must(t, v.SetPassword("", "contraseña"))
	must(t, v.SaveDoc("spaces", []int{1, 2, 3}))
	l, err := v.OpenLog("c1")
	must(t, err)
	big := strings.Repeat("hola ", 200000)
	must(t, l.Append([][]byte{[]byte(big), []byte("fin")}, true))
	must(t, os.MkdirAll(v.BlobDir(), 0o700))
	must(t, os.WriteFile(filepath.Join(v.BlobDir(), "mio.bin"), []byte("mio"), 0o600))
	must(t, os.WriteFile(filepath.Join(v.BlobDir(), "otro.bin"), []byte("otro"), 0o600))
	var out bytes.Buffer
	must(t, v.Export(&out, "clave de copia", func(n string) bool { return strings.HasPrefix(n, "mio") }))

	w := open(t, t.TempDir())
	if err := bring(w, out.Bytes(), "otra"); !errors.Is(err, ErrWrong) {
		t.Fatal(err)
	}
	if err := bring(w, out.Bytes()[:out.Len()-40], "clave de copia"); !errors.Is(err, ErrBackup) {
		t.Fatal("cut backup accepted", err)
	}
	if !w.State().New {
		t.Fatal("a failed import changed something")
	}
	must(t, bring(w, out.Bytes(), "clave de copia"))
	defer func() { w.mu.Lock(); w.forget(); w.mu.Unlock() }()
	if who(t, w) != me || w.Device() == v.Device() || w.OnionKey() != "ED25519-V3:abc" || w.State().Password {
		t.Fatal("identity not restored")
	}
	var doc []int
	if ok, err := w.LoadDoc("spaces", &doc); !ok || err != nil || len(doc) != 3 {
		t.Fatal(ok, err)
	}
	l2, err := w.OpenLog("c1")
	must(t, err)
	if r := records(t, l2); len(r) != 2 || r[0] != big {
		t.Fatal("journal", len(r))
	}
	if _, err := os.Stat(filepath.Join(w.BlobDir(), "mio.bin")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(w.BlobDir(), "otro.bin")); err == nil {
		t.Fatal("cache copied")
	}
}

func TestEngineOnDisk(t *testing.T) {
	v, dir := made(t)
	must(t, v.SetPassword("", "contraseña"))
	start := func() *core.Engine {
		id, err := v.Identity()
		must(t, err)
		e, err := core.New(core.Config{Store: v, ID: id, Device: v.Device(), Host: "127.0.0.1"})
		must(t, err)
		_, err = e.Start()
		must(t, err)
		return e
	}
	e := start()
	must(t, e.SetProfile(core.Profile{Name: "Ana"}))
	space, err := e.CreateCommunity("Mi rincón", "", core.Template{Categories: []core.TemplateCategory{{Name: "Texto", Text: []string{"general"}}}})
	must(t, err)
	ch := ""
	for _, c := range e.Snapshot().Spaces[0].Channels {
		if c.Name == "general" {
			ch = c.ID
		}
	}
	for i := 0; i < 20; i++ {
		_, err := e.Send(space, ch, core.Draft{Text: fmt.Sprint("nota privada ", i)})
		must(t, err)
	}
	f, err := e.AddFile(strings.NewReader("contenido del archivo"), "nota.txt", "text/plain")
	must(t, err)
	e.Close()
	v.Lock()
	for _, s := range []string{"nota privada", "Mi rincón", "Ana", "contenido", space} {
		if grep(t, dir, s) {
			t.Fatal("readable on disk: " + s)
		}
	}
	must(t, v.Unlock("contraseña", false))
	e = start()
	defer e.Close()
	page, err := e.Messages(space, ch, "", "", 100)
	must(t, err)
	if n := len(page.Msgs); n != 20 || e.MyProfile().Name != "Ana" {
		t.Fatal("history lost", n)
	}
	r, _, err := e.OpenFile(f.ID, f.Key)
	must(t, err)
	_ = r.Close()
}

func TestReadOld(t *testing.T) {
	dir := t.TempDir()
	if ReadOld(dir) != nil {
		t.Fatal("found nothing")
	}
	seed := bytes.Repeat([]byte{7}, 32)
	id, err := core.IdentityFromSeed(seed)
	must(t, err)
	write := func(name string, v any) {
		raw, err := json.Marshal(v)
		must(t, err)
		must(t, os.WriteFile(filepath.Join(dir, name), raw, 0o600))
	}
	write("identity.json", map[string]string{"publicKeyHex": id.ID, "privateKeyHex": hex.EncodeToString(seed) + id.ID})
	write("profile.json", map[string]string{"username": "Ana", "color": "#fff000", "avatar": "data:image/png;base64,AA==", "bio": "hola"})
	write("settings.json", map[string]any{"uiStyle": "irc", "theme": "amber", "language": "es"})
	o := ReadOld(dir)
	if o == nil || o.Name != "Ana" || !bytes.Equal(o.Seed, seed) || o.Look.Style != "irc" || o.Bio != "hola" {
		t.Fatalf("%+v", o)
	}
}
