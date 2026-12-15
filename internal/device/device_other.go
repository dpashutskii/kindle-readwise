//go:build !linux

package device

import (
	"context"
	"errors"
)

// WifiConnected: off a Kindle, assume a connection.
func WifiConnected() bool { return true }

// Events only exist on a Kindle.
func Events(context.Context) (<-chan string, error) {
	return nil, errors.New("watch runs only on a Kindle")
}

// Show does nothing off a Kindle.
func Show(string) {}
