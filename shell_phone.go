//go:build android || ios

// Vholta on a phone. The screen is the same as on a computer, inside a web view; the program around it,
// in Java or in Swift, lends what only the phone has: the key store, Bluetooth, notifications and the
// dialogs to open and save files.
package main

/*
#include <stdlib.h>
void *vhUp(const char *what, const void *data, int n, int *size);
*/
import "C"

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"acr/internal/core"
	"acr/internal/nearby"
	"acr/internal/release"
	"acr/internal/vault"
)

func main() {} // the program is the one around

// ---------------------------------------------------------------------------
// Calling the program around
// ---------------------------------------------------------------------------

// up asks the program around for something. Its answer starts with + when it went well and with - when it did not.
func up(what string, data []byte) ([]byte, error) {
	name := C.CString(what)
	defer C.free(unsafe.Pointer(name))
	var in unsafe.Pointer
	if len(data) > 0 {
		in = unsafe.Pointer(&data[0])
	}
	var size C.int
	out := C.vhUp(name, in, C.int(len(data)), &size)
	defer C.free(out)
	if size < 1 {
		return nil, errors.New("phone_failed")
	}
	raw := C.GoBytes(out, size)
	if raw[0] != '+' {
		return nil, errors.New(string(raw[1:]))
	}
	return raw[1:], nil
}

func upText(what, text string) (string, error) {
	raw, err := up(what, []byte(text))
	return string(raw), err
}

func upJSON(what string, v any) error {
	raw, err := json.Marshal(v)
	if err == nil {
		_, err = up(what, raw)
	}
	return err
}

func upInt(what, text string) (int, error) {
	s, err := upText(what, text)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(s)
}

// ---------------------------------------------------------------------------
// What it can ask us
// ---------------------------------------------------------------------------

var phone struct {
	sync.Mutex
	app  *App
	stop context.CancelFunc
}

func phoneApp() *App {
	phone.Lock()
	defer phone.Unlock()
	return phone.app
}

//export vhDown
func vhDown(what *C.char, data unsafe.Pointer, n C.int, size *C.int) unsafe.Pointer {
	out, err := down(C.GoString(what), C.GoBytes(data, n))
	if err != nil {
		out = append([]byte("-"), err.Error()...)
	} else {
		out = append([]byte("+"), out...)
	}
	*size = C.int(len(out))
	return C.CBytes(out)
}

func down(what string, data []byte) ([]byte, error) {
	if what == "start" {
		return nil, startPhone(data)
	}
	a := phoneApp()
	if a == nil {
		return nil, errors.New("not_started")
	}
	head, body, _ := bytes.Cut(data, []byte("\n"))
	switch what {
	case "call":
		return invoke(a, string(head), body)
	case "web":
		return serve(a, head, body)
	case "open": // a notification or a link was touched
		a.emit("open", string(data))
	case "readNotice":
		var args [3]string
		if err := json.Unmarshal(data, &args); err != nil {
			return nil, err
		}
		e, err := a.engine()
		if err != nil {
			return nil, err
		}
		return nil, e.ReadNotice(args[0], args[1], args[2])
	case "net":
		go a.addressChanged()
	case "awake":
		go a.awake()
	case "tor.ended":
		torEnded()
	case "bt":
		nearby.PhoneChanged()
	case "bt.heard":
		if f := strings.Fields(string(head)); len(f) > 1 {
			rssi, _ := strconv.Atoi(f[1])
			nearby.PhoneHeard(f[0], rssi, body, len(f) > 2)
		}
	case "bt.conn":
		addr, rest, _ := strings.Cut(string(head), " ")
		if fd, err := strconv.Atoi(rest); err == nil {
			go nearby.PhoneConn(addr, fd)
		}
	default:
		return nil, errors.New("unknown " + what)
	}
	return nil, nil
}

type phoneStart struct {
	Data   string `json:"data"`
	Lib    string `json:"lib"`   // where the system put our programs
	Cache  string `json:"cache"` // files on their way in or out
	Device string `json:"device"`
	Zone   string `json:"zone"`
	Apk    string `json:"apk"` // only on Android
}

func startPhone(raw []byte) error {
	phone.Lock()
	defer phone.Unlock()
	if phone.app != nil {
		return nil
	}
	var s phoneStart
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	_ = os.Setenv("TZ", s.Zone)
	_ = os.Setenv("HOME", s.Data)
	_ = os.Setenv("TMPDIR", s.Cache)
	_ = os.RemoveAll(s.Cache) // leftovers of another time
	if err := os.MkdirAll(s.Cache, 0o700); err != nil {
		return err
	}
	setTor(s)
	nearby.UsePhone(phoneRadio{})
	nearby.PhoneNets = func() []string {
		text, _ := upText("nets", "")
		return strings.Fields(text)
	}
	a, err := NewApp(filepath.Join(s.Data, "vholta"), &phoneShell{at: s}, keystore{})
	if err != nil {
		return err
	}
	a.exe = s.Data
	a.sink = func(batch []any) {
		if keysName == "ios" {
			for _, item := range batch {
				ev, ok := item.(event)
				if !ok {
					continue
				}
				switch ev.T {
				case "ring", "voice", "locked", "wiped", "voice.out", "voice.moved":
					_ = upJSON("systemCall", ev)
				}
				switch ev.T {
				case "notify":
					if n, ok := ev.D.(core.Notice); ok {
						s := a.settings()
						if s.Notify {
							_ = upJSON("messageNotice", n.Notification(s.NotifyText, s.Sound && s.Volume > 0))
						}
					}
				case "unread", "thread", "space.gone", "msg.del", "wiped":
					_ = upJSON("noticeUpdate", ev)
				}
			}
		}
		_ = upJSON("events", batch)
	}
	ctx, stop := context.WithCancel(context.Background())
	phone.app, phone.stop = a, stop
	go a.pump(ctx)
	go a.begin(ctx)
	return nil
}

// ---------------------------------------------------------------------------
// Pictures and files for the web view
// ---------------------------------------------------------------------------

type webAsk struct {
	Method string `json:"method"`
	URL    string `json:"url"`
	Range  string `json:"range"`
}

type webAnswer struct {
	Status int               `json:"status"`
	Head   map[string]string `json:"head"`
	FD     int               `json:"fd"` // the content comes through here
}

// pipeWriter gives an answer as soon as its head is known; the content flows afterwards.
type pipeWriter struct {
	head  http.Header
	out   *os.File
	ready chan int
	once  sync.Once
}

func (p *pipeWriter) Header() http.Header { return p.head }

func (p *pipeWriter) WriteHeader(status int) { p.once.Do(func() { p.ready <- status }) }

func (p *pipeWriter) Write(b []byte) (int, error) {
	p.WriteHeader(http.StatusOK)
	return p.out.Write(b)
}

func serve(a *App, ask, body []byte) ([]byte, error) {
	var q webAsk
	if err := json.Unmarshal(ask, &q); err != nil {
		return nil, err
	}
	r, err := http.NewRequest(q.Method, q.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if q.Range != "" {
		r.Header.Set("Range", q.Range)
	}
	in, out, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	p := &pipeWriter{head: http.Header{}, out: out, ready: make(chan int, 1)}
	go func() {
		defer out.Close()
		content{a}.ServeHTTP(p, r)
		p.WriteHeader(http.StatusOK)
	}()
	ans := webAnswer{Status: <-p.ready, Head: map[string]string{}}
	for k := range p.head {
		ans.Head[k] = p.head.Get(k)
	}
	if ans.FD, err = give(in); err != nil {
		return nil, err
	}
	return json.Marshal(ans)
}

// ---------------------------------------------------------------------------
// The shell
// ---------------------------------------------------------------------------

type phoneShell struct {
	noShell
	at phoneStart
}

func (*phoneShell) hide() { _, _ = up("hide", nil) }

func (*phoneShell) quit() {
	go func() {
		if a := phoneApp(); a != nil {
			a.shutdown()
		}
		_, _ = up("quit", nil)
	}()
}

func (*phoneShell) apply(old, next Settings) {
	if keysName == "ios" && (!next.Notify || old.NotifyText && !next.NotifyText) {
		_, _ = up("clearNotices", nil)
	}
}
func (*phoneShell) openURL(u string) { _, _ = up("url", []byte(u)) }

func (s *phoneShell) saveAs(name string) (string, error) {
	dir, err := os.MkdirTemp(s.at.Cache, "out")
	return filepath.Join(dir, name), err
}

// saved asks where to put the file, once it is complete, and takes the copy away.
func (s *phoneShell) saved(path string) error {
	defer os.RemoveAll(filepath.Dir(path))
	_, err := up("save", []byte(path))
	return err
}

func (s *phoneShell) pick(string) (string, error) {
	dir, err := os.MkdirTemp(s.at.Cache, "in")
	if err != nil {
		return "", err
	}
	time.AfterFunc(10*time.Minute, func() { _ = os.RemoveAll(dir) })
	return upText("pick", filepath.Join(dir, "file"))
}

func (*phoneShell) notify(title, text, tag string) { _ = upJSON("notify", []string{title, text, tag}) }
func (*phoneShell) tray(tip, show, quit string)    { _ = upJSON("tray", []string{tip, show, quit}) }

func (*phoneShell) idle() time.Duration {
	ms, _ := upInt("idle", "")
	return time.Duration(ms) * time.Millisecond
}

func (s *phoneShell) device() (string, string) { return s.at.Device, release.Platform() }
func (s *phoneShell) program() string          { return s.at.Apk }

// ---------------------------------------------------------------------------
// The key store and Bluetooth
// ---------------------------------------------------------------------------

type keystore struct{}

func systemGuard() vault.Guard { return keystore{} }

func (keystore) Name() string                          { return keysName }
func (keystore) Protect(secret []byte) ([]byte, error) { return up("protect", secret) }
func (keystore) Unprotect(box []byte) ([]byte, error)  { return up("unprotect", box) }

type phoneRadio struct{}

func (phoneRadio) BTState() (hardware, on, allowed bool) {
	s, _ := upText("bt.state", "")
	return strings.Contains(s, "h"), strings.Contains(s, "o"), strings.Contains(s, "a")
}

func (phoneRadio) BTListen() (int, error) { return upInt("bt.listen", "") }

func (phoneRadio) BTAnnounce(list [][]byte) error {
	var raw []byte
	for _, p := range list {
		raw = append(binary.BigEndian.AppendUint16(raw, uint16(len(p))), p...)
	}
	_, err := up("bt.announce", raw)
	return err
}

func (phoneRadio) BTScan() error { _, err := up("bt.scan", nil); return err }
func (phoneRadio) BTOff()        { _, _ = up("bt.off", nil) }

func (phoneRadio) BTDial(addr string, channel int) (int, error) {
	return upInt("bt.dial", addr+" "+strconv.Itoa(channel))
}
