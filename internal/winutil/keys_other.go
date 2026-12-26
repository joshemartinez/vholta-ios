//go:build !windows

package winutil

const CanWatchKeys = false

func KeyOf(string) int   { return 0 }
func KeyDown(_ int) bool { return false }
