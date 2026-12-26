//go:build !windows

package winutil

import "time"

type SingleInstance struct{}

func AcquireSingleInstance(_ string) (*SingleInstance, bool, error) {
	return &SingleInstance{}, true, nil
}

func (s *SingleInstance) SetOnActivate(_ func()) {}

func (s *SingleInstance) SetOnQuit(_ func()) {}

func InstanceRunning(_ string) bool { return false }

func QuitInstance(_ string, _ time.Duration) bool { return true }

func NoteInstalled(_, _ string) {}

func (s *SingleInstance) Release() {}
