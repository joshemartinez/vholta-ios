package main

import (
	"errors"
	"io"
	"os"
	"time"

	"acr/internal/release"
)

// shell is what surrounds the app: a window on a computer, a screen on a phone, or nothing at all.
type shell interface {
	hide()
	minimise()
	maximise()
	quit()
	apply(old, now Settings) // what the settings change outside of the interface
	openURL(u string)
	saveAs(name string) (path string, err error) // "" when cancelled
	saved(path string) error                     // the file is complete
	pick(pattern string) (path string, err error)
	notify(title, text, tag string)
	tray(tip, show, quit string)
	idle() time.Duration // since someone last touched the computer
	device() (name, platform string)
	program() string // the file of this program, "" if it cannot be read
	install(r io.ReadSeeker) error
}

// noShell does nothing. The others only write what they have.
type noShell struct{}

func (noShell) hide()                         {}
func (noShell) minimise()                     {}
func (noShell) maximise()                     {}
func (noShell) quit()                         {}
func (noShell) apply(_, _ Settings)           {}
func (noShell) openURL(string)                {}
func (noShell) saveAs(string) (string, error) { return "", errors.New("no_window") }
func (noShell) saved(string) error            { return nil }
func (noShell) pick(string) (string, error)   { return "", errors.New("no_window") }
func (noShell) notify(_, _, _ string)         {}
func (noShell) tray(_, _, _ string)           {}
func (noShell) idle() time.Duration           { return 0 }

func (noShell) device() (string, string) {
	name, err := os.Hostname()
	if err != nil || name == "" {
		name = "Vholta"
	}
	return name, release.Platform()
}

func (noShell) program() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	return exe
}

func (s noShell) install(r io.ReadSeeker) error { return release.Install(r, s.program(), Version) }
