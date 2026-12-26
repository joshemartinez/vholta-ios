//go:build !windows

package winutil

import (
	"os/exec"
	"time"
)

type Tray struct{}

func NewTray(_ func(), _ func()) *Tray { return &Tray{} }
func (t *Tray) Start(_ string)         {}
func (t *Tray) SetTooltip(_ string)    {}
func (t *Tray) SetIcon(_ string)       {}
func (t *Tray) Stop()                  {}

func (t *Tray) SetLabels(_, _ string)   {}
func (t *Tray) OnNotice(_ func(string)) {}
func (t *Tray) Notify(_, _, _ string)   {}
func IdleFor() time.Duration            { return 0 }

func SetAppIcon(_ string)           {}
func SetWindowOpacity(_ float64)    {}
func FlashTaskbar()                 {}
func BringAppWindowToFront()        {}
func HideProcessWindow(_ *exec.Cmd) {}
