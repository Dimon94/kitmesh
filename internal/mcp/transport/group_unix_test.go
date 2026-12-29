//go:build !windows

package transport

import (
	"os/exec"
	"syscall"
	"testing"
)

// 组长已回收，但同组成员仍在。用独立子进程控制成员的退出，不依赖派生竞态。
func TestReapRequiresEmptyGroup(t *testing.T) {
	leader := exec.Command("cat")
	leader.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	input, err := leader.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := leader.Start(); err != nil {
		t.Fatal(err)
	}
	group := leader.Process.Pid
	member := exec.Command("sleep", "10")
	member.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pgid: group}
	err = member.Start()
	input.Close()
	waitErr := leader.Wait()
	if err != nil {
		t.Fatal(err)
	}
	w := stdioWire{tree: &tree{group: group}, exited: make(chan struct{}), waited: waitErr == nil}
	close(w.exited)
	if w.reap() || w.ended {
		t.Error("同组成员仍在运行，却已确认释放")
	}
	_ = member.Process.Kill()
	_ = member.Wait()
	if !w.reap() {
		t.Fatal("进程组已空仍未释放", waitErr)
	}
}
