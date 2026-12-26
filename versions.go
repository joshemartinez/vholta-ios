package main

import (
	"context"
	"errors"
	"io"
	"os"
	"sort"
	"time"

	"acr/internal/core"
	"acr/internal/nearby"
	"acr/internal/release"
)

// New versions arrive signed, from a file or from a friend who already has them. Nothing is ever
// installed without someone pressing the button.

// VersionView is a version kept on this device.
type VersionView struct {
	Version  string            `json:"version"`
	Platform string            `json:"platform"`
	Date     string            `json:"date"`
	Notes    map[string]string `json:"notes,omitempty"`
	Size     int64             `json:"size"`
	Fits     bool              `json:"fits"` // newer, and for this device
}

func viewOf(s *release.Sheet) VersionView {
	return VersionView{s.Version, s.Platform, s.Date, s.Notes, s.Size, s.Fits(release.Platform(), Version) == nil}
}

// learnKinds notes which kinds of device this account has, to keep versions for all of them.
func (a *App) learnKinds(e *core.Engine) {
	kinds := map[string]bool{release.Platform(): true}
	for _, d := range e.Devices() {
		kinds[d.Platform] = true
	}
	a.mu.Lock()
	a.kinds = kinds
	a.mu.Unlock()
}

// judge says whether a version that a friend offers is worth bringing. The engine calls it while busy.
func (a *App) judge(sheet []byte, size int64) (key []byte, ok bool) {
	if a.node || !a.settings().Updates {
		return nil, false
	}
	s, err := release.Parse(sheet)
	if err != nil || size < s.Size || size > s.Size+64<<10 {
		return nil, false
	}
	a.mu.Lock()
	ours := a.kinds[s.Platform]
	a.mu.Unlock()
	if !ours || release.Order(s.Version) < release.Order(Version) || s.Platform == release.Platform() && s.Fits(s.Platform, Version) != nil {
		return nil, false
	}
	return s.Key(), true
}

// prove reads a whole version and checks it is the one its sheet describes.
func prove(sheet []byte, program io.ReadSeeker) error {
	s, err := release.Check(program)
	if err != nil {
		return err
	}
	if string(s.Raw()) != string(sheet) {
		return release.ErrForged
	}
	return nil
}

func (a *App) versions(e *core.Engine) []VersionView {
	out := []VersionView{}
	for _, raw := range e.Programs() {
		if s, err := release.Parse(raw); err == nil {
			out = append(out, viewOf(s))
		}
	}
	sort.Slice(out, func(i, j int) bool { return release.Order(out[i].Version) > release.Order(out[j].Version) })
	return out
}

func (a *App) Versions() ([]VersionView, error) {
	return get(a, func(e *core.Engine) ([]VersionView, error) { return a.versions(e), nil })
}

// shareSelf lets friends with an older version get this one from us.
func (a *App) shareSelf(ctx context.Context, e *core.Engine) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(20 * time.Second): // after everything urgent
	}
	path := a.sh.program()
	if path == "" {
		return
	}
	mine, err := release.CheckFile(path)
	if err != nil {
		mine = nil
	} else if exe := path; exe != "" {
		release.Settle(exe) // this version works: the previous one can go
	}
	have := false
	for _, raw := range e.Programs() {
		s, err := release.Parse(raw)
		switch {
		case err != nil || s.Platform == release.Platform() && release.Order(s.Version) < release.Order(Version):
			e.DropProgram(raw)
		case mine != nil && string(raw) == string(mine.Raw()):
			have = true
		}
	}
	if mine == nil || have || !a.settings().Updates {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = e.AddProgram(f, mine.Key(), mine.Raw())
}

// ImportVersion takes a signed file: to install it here if it fits, and to pass it on. It gives nil
// when nothing was chosen.
func (a *App) ImportVersion() (*VersionView, error) {
	return get(a, func(e *core.Engine) (*VersionView, error) {
		path, err := a.sh.pick("*.exe;*.vholta;*.apk")
		if err != nil || path == "" {
			return nil, err
		}
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		s, err := release.Check(f)
		if err != nil {
			return nil, err
		}
		if s.Platform == release.Platform() && release.Order(s.Version) < release.Order(Version) {
			return nil, release.ErrOld
		}
		for _, raw := range e.Programs() {
			if string(raw) == string(s.Raw()) {
				v := viewOf(s)
				return &v, nil
			}
		}
		if _, err := e.AddProgram(f, s.Key(), s.Raw()); err != nil {
			return nil, err
		}
		v := viewOf(s)
		return &v, nil
	})
}

// InstallVersion replaces this program and starts the new one.
func (a *App) InstallVersion(version string) error {
	return do(a, func(e *core.Engine) error {
		for _, raw := range e.Programs() {
			s, err := release.Parse(raw)
			if err != nil || s.Version != version || s.Platform != release.Platform() {
				continue
			}
			r, err := e.Program(raw, s.Key())
			if err != nil {
				return err
			}
			defer r.Close()
			return a.sh.install(r)
		}
		return errors.New("no_file")
	})
}

// ProgramView tells whether this copy of the program is authentic.
type ProgramView struct {
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Signed  bool   `json:"signed"`
	Version string `json:"version,omitempty"`
	Date    string `json:"date,omitempty"`
	Error   string `json:"error,omitempty"`
}

func (a *App) CheckProgram() (ProgramView, error) {
	v := ProgramView{Path: a.sh.program()}
	if v.Path == "" {
		return v, errors.New("no_file")
	}
	var err error
	if v.SHA256, err = release.Hash(v.Path); err != nil {
		return v, err
	}
	s, err := release.CheckFile(v.Path)
	if err != nil && nearby.OnPhone { // an installed package cannot carry its sheet: look for it among those we have
		err = errors.New("system")
		if e, no := a.engine(); no == nil {
			for _, raw := range e.Programs() {
				if x, bad := release.Parse(raw); bad == nil && x.SHA256 == v.SHA256 {
					s, err = x, nil
				}
			}
		}
	}
	if err != nil {
		v.Error = err.Error()
		return v, nil
	}
	v.Signed, v.Version, v.Date = true, s.Version, s.Date
	return v, nil
}
