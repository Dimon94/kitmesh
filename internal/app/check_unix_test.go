//go:build !windows

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestTerminateRealGitS3S11(t *testing.T) {
	f := testkit.NewCheckouts(t)
	testkit.Git(t, string(f.Second.Root), "remote", "set-url", "origin", "git@example.invalid:Demo/Repo.git")
	t.Setenv("HOME", f.Home)
	t.Setenv("PATH", f.Home+":"+os.Getenv("PATH"))
	ssh := filepath.Join(f.Home, "ssh")
	testkit.Write(t, ssh, "#!/bin/sh\necho $$ $PPID > \"$HOME/pids\"\nexec sleep 60\n")
	if err := os.Chmod(ssh, 0755); err != nil {
		t.Fatal(err)
	}
	a := Open(f.Locations)
	tr := testkit.NewTransport(f.Remote)
	a.fetch = func(ctx context.Context, target p.Target) error {
		if target.Checkout == f.First {
			return tr.Fetch(ctx, target)
		}
		return a.git.Fetch(ctx, target)
	}
	wait := desktop(t, a)
	a.WindowOpened()
	wait(func(m SkillReadModel) bool { return m.Progress != nil && m.Progress.Completed == 1 })
	var ids []string
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
		data, _ := os.ReadFile(filepath.Join(f.Home, "pids"))
		ids = strings.Fields(string(data))
		if len(ids) == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(ids) != 2 {
		t.Fatal("真实 Git 未进入传输")
	}
	a.WindowClosed()
	a.CheckNow()
	a.WindowOpened()
	a.CheckNow()
	if m := a.Model(); m.Progress == nil || m.Progress.Completed != 1 || m.Progress.Total != 2 || m.ByRoot[f.First.Root].Last == nil || !m.Progress.Pending[f.Second.Root] {
		t.Fatal(m.CheckView)
	}
	start := time.Now()
	a.TerminateInFlight()
	for _, id := range ids {
		pid, err := strconv.Atoi(id)
		if err != nil || pid <= 0 {
			t.Fatal(id)
		}
		for syscall.Kill(pid, 0) == nil && time.Since(start) < time.Second {
			time.Sleep(10 * time.Millisecond)
		}
		if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) || time.Since(start) > 2*time.Second {
			t.Fatal("进程未及时回收", pid)
		}
	}
	t.Logf("关窗、重开与重复检查共用 1/2 进度，传输与父进程 PID %v 已在 %s 内退出", ids, time.Since(start))
	b := Open(f.Locations)
	b.WindowOpened()
	m := b.Model()
	if m.Progress != nil || m.Summary != nil || len(m.Records.Observations) != 1 || !m.Records.Observations[f.First.Root].Succeeded || len(tr.Events()) != 2 {
		t.Fatal(m.CheckView, tr.Events())
	}
}

func TestTerminateInspectS3(t *testing.T) {
	f := testkit.NewCheckouts(t)
	a := Open(f.Locations)
	desktop(t, a)
	t.Setenv("HOME", f.Home)
	t.Setenv("PATH", f.Home+":"+os.Getenv("PATH"))
	git := filepath.Join(f.Home, "git")
	testkit.Write(t, git, "#!/bin/sh\ncase \"$*\" in *'status --porcelain=v2'*) echo $$ >> \"$HOME/inspect-pid\"; exec sleep 3;; esac\nPATH=${PATH#*:} exec git \"$@\"\n")
	if err := os.Chmod(git, 0755); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	a.WindowOpened()
	path := filepath.Join(f.Home, "inspect-pid")
	var pid int
	for deadline := time.Now().Add(5 * time.Second); pid == 0 && time.Now().Before(deadline); {
		data, _ := os.ReadFile(path)
		pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		time.Sleep(10 * time.Millisecond)
	}
	if pid <= 0 {
		t.Fatal("未启动 Git 状态检查")
	}
	start := time.Now()
	a.TerminateInFlight()
	data, err := os.ReadFile(path)
	if err != nil || !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) || len(strings.Fields(string(data))) != 1 || time.Since(start) > 2*time.Second {
		t.Fatalf("退出后 Git PID %d，调用 %q，耗时 %s，%v", pid, data, time.Since(start), err)
	}
	t.Logf("退出后 Git PID %d 已回收，耗时 %s，无需消费桌面回调", pid, time.Since(start))
}
