//go:build windows

package transport_test

import (
	"fmt"
	"testing"

	"golang.org/x/sys/windows"
)

func TestProcessQueryErrors(t *testing.T) {
	if _, err := openedProcessState(0, windows.ERROR_ACCESS_DENIED); err != windows.ERROR_ACCESS_DENIED {
		t.Errorf("打开进程应返回拒绝访问，得到 %v", err)
	}
	if _, err := waitState(windows.WAIT_FAILED, windows.ERROR_INVALID_PARAMETER); err != windows.ERROR_INVALID_PARAMETER {
		t.Errorf("等待进程应保留参数错误，得到 %v", err)
	}
	if _, err := waitState(windows.WAIT_ABANDONED, nil); err == nil {
		t.Error("未报告异常等待状态")
	}
}

func processAlive(pid int) (bool, error) {
	return openedProcessState(windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid)))
}

func openedProcessState(h windows.Handle, err error) (bool, error) {
	if err == windows.ERROR_INVALID_PARAMETER {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer windows.CloseHandle(h)
	return waitState(windows.WaitForSingleObject(h, 0))
}

func waitState(event uint32, err error) (bool, error) {
	if err != nil {
		return false, err
	}
	switch event {
	case windows.WAIT_OBJECT_0:
		return false, nil
	case uint32(windows.WAIT_TIMEOUT):
		return true, nil
	default:
		return false, fmt.Errorf("WaitForSingleObject 返回异常状态 %#x", event)
	}
}
