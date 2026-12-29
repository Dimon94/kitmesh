//go:build !windows

package transport

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sync"
	"syscall"
)

// 先按父子关系取得脱组后代，再终止进程组。直接子进程退出后再按独占工作目录查找已被系统托管的后代。
type tree struct {
	group       int
	work        os.FileInfo
	mu          sync.Mutex
	descendants []int
	observed    bool
}

func prepareTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

func attachTree(cmd *exec.Cmd, work os.FileInfo) (*tree, error) {
	return &tree{group: cmd.Process.Pid, work: work}, nil
}

func (t *tree) kill() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.observed {
		return
	}
	t.descendants, t.observed = descendants(t.group)
	_ = syscall.Kill(-t.group, syscall.SIGKILL)
	for _, pid := range t.descendants {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
}

func descendants(root int) ([]int, bool) {
	data, err := exec.Command("/bin/ps", "-axo", "pid=,ppid=").Output()
	if err != nil {
		return nil, false
	}
	children := map[int][]int{}
	for _, line := range bytes.Split(bytes.TrimSpace(data), []byte{'\n'}) {
		var pid, parent int
		if _, err := fmt.Sscan(string(line), &pid, &parent); err != nil {
			return nil, false
		}
		children[parent] = append(children[parent], pid)
	}
	ids := []int{root}
	for i := 0; i < len(ids); i++ {
		ids = append(ids, children[ids[i]]...)
	}
	return ids[1:], true
}

func (t *tree) gone() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.observed || !errors.Is(syscall.Kill(-t.group, 0), syscall.ESRCH) {
		return false
	}
	for _, pid := range t.descendants {
		if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			return false
		}
	}
	owners, err := workOwners(t.work)
	if err != nil {
		return false
	}
	for _, pid := range owners {
		_ = syscall.Kill(pid, syscall.SIGKILL)
	}
	t.descendants = owners
	return len(owners) == 0
}

func (t *tree) free() {}
