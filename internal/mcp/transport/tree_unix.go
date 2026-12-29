//go:build !windows

package transport

import (
	"errors"
	"os/exec"
	"runtime"
	"syscall"
	"time"
)

// 独立会话的首进程同时是组长。主动脱组或守护化的后代不在关闭范围内。
type tree struct{ group int }

func prepareTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func attachTree(cmd *exec.Cmd) (*tree, error) {
	return &tree{group: cmd.Process.Pid}, nil
}

// 只有关闭协程能 Wait，发完信号前保留组长的 PID，避免编号被复用。
// macOS 对已退出但尚未回收的组长返回 ESRCH，此时同组进程仍可能持有管道。
func (t *tree) signal(sig syscall.Signal) error {
	group, err := syscall.Getpgid(t.group)
	if err != nil && !errors.Is(err, syscall.ESRCH) {
		return err
	}
	if err == nil && group != t.group {
		return syscall.EPERM
	}
	return syscall.Kill(-t.group, sig)
}

func (t *tree) stop() {
	if errors.Is(t.signal(syscall.SIGTERM), syscall.ESRCH) {
		return
	}
	time.Sleep(stopGrace)
	// Linux 未回收的组长仍计入组，沿用一次强杀和 Wait 后的空组检查。
	if runtime.GOOS != "darwin" {
		_ = t.signal(syscall.SIGKILL)
		return
	}
	// macOS 可能漏掉正在 fork 的同组成员。每 2ms 补发，含首次最多 250 次，
	// 总计不超过 500ms。任一上限到达即停止发信号，未确认组空则报“清理未完成”。
	deadline := time.Now().Add(500 * time.Millisecond)
	for attempt := 0; attempt < 250; attempt++ {
		if attempt > 0 {
			time.Sleep(2 * time.Millisecond)
		}
		if !time.Now().Before(deadline) || t.signal(syscall.SIGKILL) != nil {
			return
		}
	}
}

// Wait 后只查询组是否存在，不再发送终止信号。
func (t *tree) gone() bool {
	return errors.Is(syscall.Kill(-t.group, 0), syscall.ESRCH)
}

func (t *tree) free() {}
