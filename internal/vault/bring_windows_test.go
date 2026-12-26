package vault

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Two copies of the same device must never be possible, so an account in use is not moved.
func TestBringLeavesAnAccountInUse(t *testing.T) {
	program, _ := lived(t, fake)
	f, err := os.Open(filepath.Join(program, "vholta-data", "files", "a", "b.bin"))
	must(t, err)
	defer f.Close()
	to := filepath.Join(t.TempDir(), "x")
	if _, err := Bring(program, to, fake); !errors.Is(err, ErrInUse) {
		t.Fatalf("in use: %v", err)
	}
	if HasIdentity(to) || !HasIdentity(filepath.Join(program, "vholta-data")) {
		t.Error("something moved")
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(to), "*"))
	if len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}
