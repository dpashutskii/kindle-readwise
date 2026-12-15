//go:build unix

package syncer

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// Lock takes the lock file at path, waiting up to wait for another run to finish. Two runs at
// once (the background watcher and "sync now") could send a sitting twice.
func Lock(path string, wait time.Duration) (unlock func(), err error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(wait)
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() {
				syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
				f.Close()
			}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) || time.Now().After(deadline) {
			f.Close()
			return nil, errors.New("another kindle-readwise run is busy")
		}
		time.Sleep(200 * time.Millisecond)
	}
}
