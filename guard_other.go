//go:build !windows && !android && !ios

package main

import "acr/internal/vault"

func systemGuard() vault.Guard { return nil }
