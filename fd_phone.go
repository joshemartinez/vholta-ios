//go:build android || ios

package main

import (
	"os"
	"syscall"
)

// give hands a file over to the program around, which will close it.
func give(f *os.File) (int, error) {
	defer f.Close()
	fd, err := syscall.Dup(int(f.Fd()))
	if err != nil {
		return 0, err
	}
	syscall.CloseOnExec(fd)
	return fd, nil
}
