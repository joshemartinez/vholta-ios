//go:build windows

package winutil

import (
	"fmt"
	"testing"
	"time"
)

func TestSingleInstanceBlocksDuplicatesAndWakesPrimary(t *testing.T) {
	lockID := fmt.Sprintf("CR-Test-SingleInstance-%d", time.Now().UnixNano())

	primary, acquired, err := AcquireSingleInstance(lockID)
	if err != nil {
		t.Fatalf("primary AcquireSingleInstance error: %v", err)
	}
	if !acquired || primary == nil {
		t.Fatalf("expected primary to acquire lock, got acquired=%v si=%v", acquired, primary)
	}
	defer primary.Release()

	woke := make(chan struct{}, 4)
	primary.SetOnActivate(func() {
		woke <- struct{}{}
	})

	// Launch #2 and #3 must be rejected and wake primary each time.
	for attempt := 1; attempt <= 2; attempt++ {
		dup, dupAcquired, dupErr := AcquireSingleInstance(lockID)
		if dupErr != nil {
			t.Fatalf("attempt %d: unexpected error: %v", attempt, dupErr)
		}
		if dupAcquired || dup != nil {
			t.Fatalf("attempt %d: expected duplicate to be blocked, got acquired=%v si=%v", attempt, dupAcquired, dup)
		}
		select {
		case <-woke:
		case <-time.After(2 * time.Second):
			t.Fatalf("attempt %d: timed out waiting for primary wake callback", attempt)
		}
	}

	// Releasing the primary lock must allow a new instance to acquire it cleanly.
	primary.Release()

	next, nextAcquired, nextErr := AcquireSingleInstance(lockID)
	if nextErr != nil {
		t.Fatalf("post-release AcquireSingleInstance error: %v", nextErr)
	}
	if !nextAcquired || next == nil {
		t.Fatalf("expected post-release instance to acquire lock")
	}
	next.Release()
}

func TestSingleInstanceDeliversPendingWakeOnRegister(t *testing.T) {
	lockID := fmt.Sprintf("CR-Test-PendingWake-%d", time.Now().UnixNano())

	primary, acquired, err := AcquireSingleInstance(lockID)
	if err != nil || !acquired {
		t.Fatalf("primary AcquireSingleInstance failed: acquired=%v err=%v", acquired, err)
	}
	defer primary.Release()

	// Trigger duplicate BEFORE SetOnActivate is called (simulating rapid double-click at startup).
	_, dupAcquired, dupErr := AcquireSingleInstance(lockID)
	if dupErr != nil || dupAcquired {
		t.Fatalf("expected duplicate blocked: acquired=%v err=%v", dupAcquired, dupErr)
	}

	// Give waitLoop a brief moment to consume the wake event before callback registration.
	time.Sleep(50 * time.Millisecond)

	woke := make(chan struct{}, 1)
	primary.SetOnActivate(func() {
		woke <- struct{}{}
	})

	select {
	case <-woke:
	case <-time.After(2 * time.Second):
		t.Fatalf("expected pending wake to be delivered upon SetOnActivate")
	}
}

func TestQuitInstance(t *testing.T) {
	id := fmt.Sprintf("CR-Test-Quit-%d", time.Now().UnixNano())
	if InstanceRunning(id) || !QuitInstance(id, time.Second) {
		t.Fatal("nobody is open: there is nothing to wait for")
	}
	si, first, err := AcquireSingleInstance(id)
	if err != nil || !first {
		t.Fatalf("acquire: %v %v", first, err)
	}
	if !InstanceRunning(id) {
		t.Fatal("it is open")
	}
	if QuitInstance(id, 300*time.Millisecond) {
		t.Fatal("it has not closed yet")
	}
	si.SetOnQuit(func() { time.Sleep(200 * time.Millisecond); si.Release() })
	if !QuitInstance(id, 5*time.Second) || InstanceRunning(id) {
		t.Fatal("it did not close")
	}
}
