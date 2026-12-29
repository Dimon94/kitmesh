//go:build !windows

package transport_test

import (
	"context"
	"os/exec"
	"syscall"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func TestDetachedDescendant(t *testing.T) {
	d, out := childDefinition(t, "detach", "search", nil)
	s, err := transport.Open(context.Background(), d, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := readReport(t, out)
	defer func() {
		if alive(r.Grandchild) {
			syscall.Kill(r.Grandchild, syscall.SIGKILL)
		}
	}()
	_, listErr := s.ListTools(context.Background())
	if err := s.Close(); err != nil || listErr != nil {
		t.Fatal(err, listErr)
	}
	assertReleased(t, r, out)
}

// alive 只看进程号是否仍被占用。合成子进程已脱离测试进程，退出后由系统回收。
func alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
