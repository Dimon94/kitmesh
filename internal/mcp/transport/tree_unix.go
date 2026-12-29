//go:build !windows

package transport

import (
	"errors"
	"os/exec"
	"syscall"
)

// tree 以独立进程组跟踪 stdio 会话的全部后代。
type tree struct{ group int }

func prepareTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func attachTree(cmd *exec.Cmd) (*tree, error) {
	return &tree{group: cmd.Process.Pid}, nil
}

func (t *tree) kill() {
	_ = syscall.Kill(-t.group, syscall.SIGKILL)
}

// gone 只在进程组已无任何成员时返回 true。退出码不参与判定。
func (t *tree) gone() bool {
	return errors.Is(syscall.Kill(-t.group, 0), syscall.ESRCH)
}

func (t *tree) free() {}
