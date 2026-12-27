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
	"strings"
	"sync"

	"acr/internal/pt"
	"acr/internal/tor"
)

const keysName = "ios"

func (keystore) Biometry() string {
	kind, _ := upText("biometry", "")
	return kind
}

func (keystore) SaveBiometric(key []byte) error {
	_, err := up("biometric.save", key)
	return err
}

func (keystore) LoadBiometric() ([]byte, error) {
	return up("biometric.load", nil)
}

func (keystore) DeleteBiometric() error {
	_, err := up("biometric.delete", nil)
	return err
}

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

func runTor(args []string) (<-chan struct{}, error) {
	torRun.Lock()
	defer torRun.Unlock()
	ended := make(chan struct{})
	torRun.ended = ended
	if _, err := up("tor", []byte(strings.Join(args, "\n"))); err != nil {
		torRun.ended = nil
		return nil, err
	}
	return ended, nil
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
