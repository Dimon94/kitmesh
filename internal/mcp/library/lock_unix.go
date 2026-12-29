//go:build darwin || linux

package library

import (
	"errors"
	"os"
	"syscall"
)

// lockBusy 区分另一进程正持有登记锁与其他打开失败。
func lockBusy(err error) bool { return errors.Is(err, syscall.EWOULDBLOCK) }

func lockFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func registryTemp(dir string) (*os.File, error) {
	return os.CreateTemp(dir, ".registry-")
}
