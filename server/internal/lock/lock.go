// Package lock keeps two commands from working in one folder of the data at the same time.
package lock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Folder locks dir, which it makes if needed, until the returned function is called or the program
// ends. While another command has it, this waits, and calls waiting once.
func Folder(ctx context.Context, dir string, waiting func()) (func(), error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	for told := false; ; told = true {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			f.Close()
			return nil, err
		}
		if !told {
			waiting()
		}
		select {
		case <-time.After(time.Second):
		case <-ctx.Done():
			f.Close()
			return nil, ctx.Err()
		}
	}
}

// Clean deletes what a command that was killed left behind. Only for who holds the lock.
func Clean(dir string, patterns ...string) {
	for _, p := range patterns {
		old, _ := filepath.Glob(filepath.Join(dir, p))
		for _, o := range old {
			os.RemoveAll(o)
		}
	}
}
