package library

import (
	"errors"
	"os"
	"syscall"
)

// lockBusy 区分另一进程正持有登记锁与其他打开失败。32 是 ERROR_SHARING_VIOLATION。
func lockBusy(err error) bool { return errors.Is(err, syscall.Errno(32)) }

func lockFile(path string) (*os.File, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_WRITE, 0, nil, syscall.OPEN_ALWAYS, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}
