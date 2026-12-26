//go:build !headless && !android && !ios

// Vholta is a chat app without servers: communities, conversations, calls and files travel from
// one computer to another over the local network, Bluetooth, the internet or Tor.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"acr/internal/vault"
	"acr/internal/winutil"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

//go:embed all:ui/dist
var assets embed.FS

func main() {
	several := flag.Bool("allow-multiple", false, "open another window even if Vholta is already running")
	data := flag.String("data", "", "folder where this copy keeps its data")
	after := flag.Bool("updated", false, "started by the previous version, which is closing")
	tray := flag.Bool("tray", false, "start without showing the window")
	quit := flag.Bool("quit", false, "close the Vholta that is open, and wait until it has closed")
	bring := flag.String("bring", "", "move the account of another copy, such as the portable one, to this one")
	flag.Parse()
	switch {
	case *quit:
		if !winutil.QuitInstance(lockName, 20*time.Second) {
			os.Exit(1)
		}
		return
	case *bring != "":
		os.Exit(moveIn(*bring, dataDir(*data)))
	}
	if err := start(*several, *after, *tray, dataDir(*data)); err != nil {
		fmt.Fprintln(os.Stderr, "vholta:", err)
		os.Exit(1)
	}
}

// lockName is shared by every copy, so that only one is open at a time.
var lockName = "Vholta-2-Desktop"

// moveIn is what the installer runs. The numbers tell it what happened.
func moveIn(from, to string) int {
	if winutil.InstanceRunning(lockName) {
		return 4
	}
	_, err := vault.Bring(from, to, systemGuard())
	switch {
	case err == nil:
		return 0
	case errors.Is(err, vault.ErrNothing):
		return 2
	case errors.Is(err, vault.ErrTaken):
		return 3
	case errors.Is(err, vault.ErrInUse):
		return 4
	}
	fmt.Fprintln(os.Stderr, "vholta:", err)
	return 1
}

func start(several, after, tray bool, dir string) error {
	win := &window{}
	if !several {
		for try := 0; ; try++ {
			si, first, err := winutil.AcquireSingleInstance(lockName)
			if err == nil && !first {
				if after && try < 60 { // the previous version is still closing
					time.Sleep(250 * time.Millisecond)
					continue
				}
				return nil // the window that is already open comes to the front
			}
			if err == nil {
				win.inst = si
				defer si.Release()
			}
			break
		}
	}
	app, err := NewApp(dir, win, systemGuard())
	if err != nil {
		return err
	}
	win.app = app
	return wails.Run(&options.App{
		Title:            "Vholta",
		Width:            1280,
		Height:           820,
		MinWidth:         420,
		MinHeight:        480,
		Frameless:        true,
		StartHidden:      tray,
		CSSDragProperty:  "--wails-draggable",
		CSSDragValue:     "drag",
		BackgroundColour: &options.RGBA{R: 10, G: 10, B: 12, A: 255},
		AssetServer:      &assetserver.Options{Assets: assets, Handler: content{app}},
		OnStartup:        win.startup,
		OnBeforeClose:    win.beforeClose,
		OnShutdown:       func(context.Context) { app.shutdown(); win.icon.Stop() },
		Bind:             []any{app},
		Windows: &windows.Options{
			Theme:               windows.Dark,
			WebviewUserDataPath: filepath.Join(dir, "webview"),
			CustomTheme: &windows.ThemeSettings{
				DarkModeTitleBar:  windows.RGB(10, 10, 10),
				DarkModeTitleText: windows.RGB(220, 220, 220),
				DarkModeBorder:    windows.RGB(44, 44, 48),
			},
		},
	})
}

// window is the shell of a computer.
type window struct {
	noShell
	ctx  context.Context
	app  *App
	icon *winutil.Tray
	inst *winutil.SingleInstance
}

func (w *window) startup(ctx context.Context) {
	w.ctx = ctx
	w.app.sink = func(batch []any) { runtime.EventsEmit(ctx, "vh", batch) }
	go w.app.pump(ctx)
	if w.inst != nil {
		w.inst.SetOnActivate(w.show)
		w.inst.SetOnQuit(w.app.WinQuit)
	}
	if installed() {
		go winutil.NoteInstalled(home, Version) // it may have brought itself up to date
	}
	set := w.app.settings()
	w.icon = winutil.NewTray(w.show, w.app.WinQuit)
	w.icon.SetIcon(winutil.ResolveAppIcon(set.AppIcon, set.Theme))
	w.icon.OnNotice(func(tag string) {
		w.show()
		w.app.emit("open", tag)
	})
	w.icon.Start("Vholta")
	runtime.WindowSetAlwaysOnTop(ctx, set.OnTop)
	go func() {
		time.Sleep(400 * time.Millisecond) // the window needs to exist
		winutil.SetWindowOpacity(set.Opacity)
		winutil.SetAppIcon(winutil.ResolveAppIcon(set.AppIcon, set.Theme))
	}()
	w.app.begin(ctx)
}

func (w *window) show() {
	if w.ctx != nil {
		runtime.WindowShow(w.ctx)
		runtime.WindowUnminimise(w.ctx)
	}
	winutil.BringAppWindowToFront()
}

func (w *window) beforeClose(ctx context.Context) bool {
	if w.app.settings().Tray && !w.app.quitting() {
		runtime.WindowHide(ctx)
		return true
	}
	return false
}

func (w *window) hide()     { runtime.WindowHide(w.ctx) }
func (w *window) minimise() { runtime.WindowMinimise(w.ctx) }
func (w *window) maximise() { runtime.WindowToggleMaximise(w.ctx) }
func (w *window) quit()     { runtime.Quit(w.ctx) }

func (w *window) apply(old, s Settings) {
	if w.icon == nil {
		return
	}
	if old.OnTop != s.OnTop {
		runtime.WindowSetAlwaysOnTop(w.ctx, s.OnTop)
	}
	if old.Opacity != s.Opacity {
		winutil.SetWindowOpacity(s.Opacity)
	}
	if icon := winutil.ResolveAppIcon(s.AppIcon, s.Theme); icon != winutil.ResolveAppIcon(old.AppIcon, old.Theme) {
		winutil.SetAppIcon(icon)
		w.icon.SetIcon(icon)
	}
}

func (w *window) openURL(u string) { runtime.BrowserOpenURL(w.ctx, u) }

func (w *window) saveAs(name string) (string, error) {
	return runtime.SaveFileDialog(w.ctx, runtime.SaveDialogOptions{Title: "Vholta", DefaultFilename: name})
}

func (w *window) pick(pattern string) (string, error) {
	return runtime.OpenFileDialog(w.ctx, runtime.OpenDialogOptions{Title: "Vholta", Filters: []runtime.FileFilter{{DisplayName: pattern, Pattern: pattern}}})
}

func (w *window) notify(title, text, tag string) {
	w.icon.Notify(title, text, tag)
	winutil.FlashTaskbar()
}

func (w *window) tray(tip, show, quit string) {
	w.icon.SetLabels(show, quit)
	w.icon.SetTooltip(tip)
}

func (w *window) idle() time.Duration { return winutil.IdleFor() }

// install puts the new version in place, opens it and closes this one.
func (w *window) install(r io.ReadSeeker) error {
	if err := w.noShell.install(r); err != nil {
		return err
	}
	args := []string{"-updated", "-data", w.app.dir}
	if w.inst == nil {
		args = append(args, "-allow-multiple")
	}
	if err := exec.Command(w.program(), args...).Start(); err != nil {
		return err
	}
	time.AfterFunc(300*time.Millisecond, w.app.WinQuit)
	return nil
}
