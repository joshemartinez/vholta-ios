package main

/*
#include "door_ios.h"
*/
import "C"

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"os"
	"strings"
	"sync"

	"acr/internal/pt"
	"acr/internal/tor"
)

const keysName = "ios"

// torRun is the Tor that lives in this program. iOS does not let us start others.
var torRun struct {
	sync.Mutex
	ended chan struct{}
}

func setTor(phoneStart) {
	log.SetOutput(io.Discard) // Snowflake tells it addresses
	go watchFreeze(context.Background(), func() {
		if a := phoneApp(); a != nil {
			a.awake()
		}
	})
	tor.Inside = &tor.Embedded{Run: runTor, Bridges: pt.Names, Listen: pt.Listen}
}

func runTor(args []string) (net.Conn, <-chan struct{}, error) {
	torRun.Lock()
	defer torRun.Unlock()
	ended := make(chan struct{})
	torRun.ended = ended
	fd, err := upInt("tor", strings.Join(args, "\n"))
	if err != nil {
		return nil, nil, err
	}
	f := os.NewFile(uintptr(fd), "tor")
	defer f.Close()
	c, err := net.FileConn(f)
	return c, ended, err
}

// torEnded is called when the thread of Tor finishes.
func torEnded() {
	torRun.Lock()
	defer torRun.Unlock()
	if torRun.ended != nil {
		close(torRun.ended)
		torRun.ended = nil
	}
}

// install does not exist here: iOS only takes apps from its own tools.
func (s *phoneShell) install(io.ReadSeeker) error { return errors.New("no_install") }
