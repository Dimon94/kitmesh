//go:build !windows

package transport_test

import (
	"syscall"
	"testing"
)

func TestSignalPermissionError(t *testing.T) {
	if _, err := signalState(syscall.EPERM); err != syscall.EPERM {
		t.Fatalf("空信号查询应返回 EPERM，得到 %v", err)
	}
}

func processAlive(pid int) (bool, error) {
	return signalState(syscall.Kill(pid, 0))
}

func signalState(err error) (bool, error) {
	if err == syscall.ESRCH {
		return false, nil
	}
	return err == nil, err
}
