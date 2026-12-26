//go:build windows

package winutil

import (
	"errors"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

// SingleInstance ensures only one desktop CR instance runs per user session
// and wakes the existing window when a second launch is attempted.
type SingleInstance struct {
	mu          sync.Mutex
	mutexHandle windows.Handle
	wakeEvent   windows.Handle
	quitEvent   windows.Handle
	stopEvent   windows.Handle
	done        chan struct{}
	onActivate  func()
	onQuit      func()
	pendingWake bool
	released    bool
}

func sanitizeLockID(id string) string {
	s := strings.TrimSpace(id)
	if s == "" {
		s = "Vholta-ChatRoom-Desktop-v1"
	}
	repl := strings.NewReplacer("\\", "_", "/", "_", " ", "_")
	return repl.Replace(s)
}

// AcquireSingleInstance tries to claim the per-session single-instance lock.
// If another instance is already running, it signals that instance to restore
// its window and returns (nil, false, nil).
func AcquireSingleInstance(id string) (*SingleInstance, bool, error) {
	cleanID := sanitizeLockID(id)
	mutexName, err := windows.UTF16PtrFromString("Local\\" + cleanID + "-Mutex")
	if err != nil {
		return nil, false, err
	}
	eventName, err := windows.UTF16PtrFromString("Local\\" + cleanID + "-Wake")
	if err != nil {
		return nil, false, err
	}

	mutexHandle, err := windows.CreateMutex(nil, false, mutexName)
	if errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		if mutexHandle != 0 {
			_ = windows.CloseHandle(mutexHandle)
		}
		// Grant the running instance permission to bring its window to the foreground.
		_, _, _ = procAllowSetForegroundWindow.Call(asfwAny)
		for i := 0; i < 20; i++ {
			ev, oerr := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, eventName)
			if oerr == nil && ev != 0 {
				_ = windows.SetEvent(ev)
				_ = windows.CloseHandle(ev)
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		return nil, false, nil
	}
	if err != nil {
		if mutexHandle != 0 {
			_ = windows.CloseHandle(mutexHandle)
		}
		return nil, false, err
	}

	wakeEvent, err := windows.CreateEvent(nil, 0, 0, eventName)
	if wakeEvent == 0 || (err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS)) {
		if wakeEvent != 0 {
			_ = windows.CloseHandle(wakeEvent)
		}
		_ = windows.CloseHandle(mutexHandle)
		return nil, false, err
	}

	quitEvent, err := windows.CreateEvent(nil, 0, 0, eventOf(cleanID, "Quit"))
	if quitEvent == 0 || (err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS)) {
		_ = windows.CloseHandle(wakeEvent)
		_ = windows.CloseHandle(mutexHandle)
		return nil, false, err
	}
	stopEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil || stopEvent == 0 {
		_ = windows.CloseHandle(quitEvent)
		_ = windows.CloseHandle(wakeEvent)
		_ = windows.CloseHandle(mutexHandle)
		return nil, false, err
	}

	si := &SingleInstance{
		mutexHandle: mutexHandle,
		wakeEvent:   wakeEvent,
		quitEvent:   quitEvent,
		stopEvent:   stopEvent,
		done:        make(chan struct{}),
	}
	go si.waitLoop()
	return si, true, nil
}

func (s *SingleInstance) waitLoop() {
	defer close(s.done)
	handles := []windows.Handle{s.wakeEvent, s.stopEvent, s.quitEvent}
	for {
		ev, err := windows.WaitForMultipleObjects(handles, false, windows.INFINITE)
		if err != nil {
			return
		}
		if ev == windows.WAIT_OBJECT_0 {
			s.mu.Lock()
			cb := s.onActivate
			if cb == nil {
				s.pendingWake = true
			}
			s.mu.Unlock()
			if cb != nil {
				go cb()
			}
			continue
		}
		if ev == windows.WAIT_OBJECT_0+2 {
			s.mu.Lock()
			cb := s.onQuit
			s.mu.Unlock()
			if cb != nil {
				go cb()
			}
			continue
		}
		return
	}
}

func eventOf(id, what string) *uint16 {
	name, _ := windows.UTF16PtrFromString("Local\\" + id + "-" + what)
	return name
}

// SetOnQuit registers what to do when the installer asks this program to close.
func (s *SingleInstance) SetOnQuit(fn func()) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onQuit = fn
	s.mu.Unlock()
}

// InstanceRunning tells whether some copy of the program is open.
func InstanceRunning(id string) bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, eventOf(sanitizeLockID(id), "Mutex"))
	if err != nil {
		return false
	}
	_ = windows.CloseHandle(h)
	return true
}

// QuitInstance asks the open copy to close and waits. Versions before 3.0.3 do not listen.
func QuitInstance(id string, wait time.Duration) bool {
	for end := time.Now().Add(wait); InstanceRunning(id); time.Sleep(150 * time.Millisecond) {
		ev, err := windows.OpenEvent(windows.EVENT_MODIFY_STATE, false, eventOf(sanitizeLockID(id), "Quit"))
		if err != nil {
			if !InstanceRunning(id) {
				return true
			}
			return false
		}
		_ = windows.SetEvent(ev)
		_ = windows.CloseHandle(ev)
		if time.Now().After(end) {
			return false
		}
	}
	return true
}

// SetOnActivate registers the callback invoked whenever a second launch requests focus.
func (s *SingleInstance) SetOnActivate(fn func()) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onActivate = fn
	shouldFire := s.pendingWake && fn != nil
	if shouldFire {
		s.pendingWake = false
	}
	s.mu.Unlock()
	if shouldFire {
		go fn()
	}
}

// Release stops listening for wake events and releases the OS single-instance lock.
func (s *SingleInstance) Release() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.released {
		s.mu.Unlock()
		return
	}
	s.released = true
	stopEv := s.stopEvent
	wakeEv := s.wakeEvent
	quitEv := s.quitEvent
	mtx := s.mutexHandle
	done := s.done
	s.mu.Unlock()

	if stopEv != 0 {
		_ = windows.SetEvent(stopEv)
	}
	if done != nil {
		<-done
	}
	if stopEv != 0 {
		_ = windows.CloseHandle(stopEv)
	}
	if wakeEv != 0 {
		_ = windows.CloseHandle(wakeEv)
	}
	if quitEv != 0 {
		_ = windows.CloseHandle(quitEv)
	}
	if mtx != 0 {
		_ = windows.CloseHandle(mtx)
	}
}
