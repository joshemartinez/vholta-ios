//go:build android || ios || headless

// Package bots runs the little programs that people write for their communities. Phones and
// always-on nodes do not run them.
package bots

import (
	"encoding/json"
	"errors"

	"acr/internal/core"
)

const (
	MaxCode   = 64 << 10
	Available = false
)

type Script struct {
	Space  string                     `json:"space"`
	ID     string                     `json:"id"`
	Kind   string                     `json:"kind,omitempty"`
	Code   string                     `json:"code"`
	Config json.RawMessage            `json:"config,omitempty"`
	On     bool                       `json:"on"`
	Home   string                     `json:"home,omitempty"`
	Data   map[string]json.RawMessage `json:"data,omitempty"`
}

type Host interface {
	Say(space, bot, room, text, reply string) error
	React(space, bot, msg, emoji string) error
	Rooms(space, bot string) map[string]string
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

type Runner struct{}

func New(Host) *Runner                  { return &Runner{} }
func (*Runner) Start(Script) error      { return errors.New("only_computer") }
func (*Runner) Stop(_, _ string)        {}
func (*Runner) StopAll()                {}
func (*Runner) State(_, _ string) State { return State{Log: []Line{}} }
func (*Runner) Hear(core.Heard)         {}
