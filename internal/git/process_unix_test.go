//go:build !windows

package git_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestCancelDuringSpawn(t *testing.T) {
	// 用重新入组固定 fork 窗口：首轮信号看不到孙进程，组长退出后它才带着管道入组。
	if os.Getenv("KITMESH_LATE_CHILD") == "1" {
		parent := os.Getppid()
		if err := syscall.Setpgid(0, 0); err != nil {
			t.Fatal(err)
		}
		ready := os.NewFile(3, "ready")
		fmt.Fprintln(ready, os.Getpid())
		for os.Getppid() == parent {
			time.Sleep(time.Millisecond)
		}
		if err := syscall.Setpgid(0, parent); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(ready, syscall.Getpgrp())
		time.Sleep(3 * time.Second)
		return
	}

	dir := t.TempDir()
	script(t, dir, "git", `KITMESH_LATE_CHILD=1 "$1" -test.run=^TestCancelDuringSpawn$ &
wait`)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cmd := git.CommandContext(ctx, os.Args[0])
	cmd.ExtraFiles = []*os.File{w}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	w.Close()
	var pid, group int
	if _, err := fmt.Fscanln(r, &pid); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	cancel()
	// 保留组长直到入组完成，避免测试本身先回收组长。
	_, joined := fmt.Fscanln(r, &group)
	err = cmd.Wait()
	elapsed := time.Since(start)
	if joined != nil || group != cmd.Process.Pid {
		t.Fatalf("孙进程 %d 未加入组 %d：%d，%v", pid, cmd.Process.Pid, group, joined)
	}
	if err == nil || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("取消返回 %v，ctx=%v", err, ctx.Err())
	}
	for syscall.Kill(pid, 0) == nil && time.Since(start) < 2*time.Second {
		time.Sleep(time.Millisecond)
	}
	gone := syscall.Kill(pid, 0)
	t.Logf("组长 %d，孙进程 %d，取消耗时 %s，返回 %v，PID 探测 %v", group, pid, elapsed, err, gone)
	if elapsed > 2*time.Second || !errors.Is(gone, syscall.ESRCH) {
		t.Fatal("取消后未及时回收孙进程")
	}
}

func TestCancelAndNoninteractiveFetch(t *testing.T) {
	f := testkit.NewCheckouts(t)
	g := git.New(f.Locations)
	testkit.Git(t, string(f.First.Root), "remote", "set-url", "origin", "git@example.invalid:Demo/Repo.git")
	item := target(t, g, f.First)
	t.Setenv("PATH", f.Home+":"+os.Getenv("PATH"))
	script(t, f.Home, "ssh", `test "$GIT_TERMINAL_PROMPT" = 0 && test -n "$SSH_ASKPASS" && test -n "$GIT_ASKPASS" || exit 2
case "$*" in *BatchMode=yes*StrictHostKeyChecking=yes*) echo "Permission denied (publickey)." >&2;; esac
exit 1`)
	if err := g.Fetch(t.Context(), item); !errors.Is(err, git.ErrAuthentication) {
		t.Fatal(err)
	}
	pidPath := filepath.Join(f.Home, "pid")
	script(t, f.Home, "ssh", `echo $$ > "`+pidPath+`"
exec sleep 60`)
	cancelTransfer(t, pidPath, func(ctx context.Context) error { return g.Fetch(ctx, item) })
	timeout, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if err := g.Fetch(timeout, item); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestPublicCancelS3(t *testing.T) {
	loc := testkit.New(t)
	g := git.New(loc)
	src := publicSource(t, "Demo/Repo")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	pidPath := filepath.Join(loc.Home, "pid")
	script(t, loc.Home, "kitmesh-pause", `echo $$ > "`+pidPath+`"
exec sleep 60`)
	script(t, loc.Home, "git", `set -e
test "$GIT_ALLOW_PROTOCOL" = https
test "$GIT_TERMINAL_PROMPT" = 0
test "$GIT_CONFIG_NOSYSTEM" = 1
test "$GIT_CONFIG_GLOBAL" = /dev/null
test "$HOME" != "`+loc.Home+`"
test "$GIT_ASKPASS" = false
case "$*" in *core.hooksPath=/dev/null*credential.helper=*clone*--template=*) ;; *) exit 2;; esac
export GIT_ALLOW_PROTOCOL=ext
exec "`+realGit+`" -c "url.ext::kitmesh-pause.insteadOf=https://github.com/Demo/Repo.git" "$@"`)
	t.Setenv("HOME", loc.Home)
	t.Setenv("PATH", loc.Home+":"+os.Getenv("PATH"))
	cancelTransfer(t, pidPath, func(ctx context.Context) error {
		_, err := g.StagePublic(ctx, src, loc.ConfigDir)
		return err
	})
	checkPublicCleanup(t, loc)
}

func cancelTransfer(t *testing.T, pidPath string, transfer func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- transfer(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	var pid int
	for pid == 0 && time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatal("传输提前结束", err)
		case <-time.After(10 * time.Millisecond):
			data, _ := os.ReadFile(pidPath)
			pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
	}
	if pid == 0 {
		t.Fatal("传输未开始")
	}
	started := time.Now()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for syscall.Kill(pid, 0) == nil && time.Since(started) < time.Second {
		time.Sleep(10 * time.Millisecond)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) || time.Since(started) > 2*time.Second {
		t.Fatal("取消后传输未及时退出", err)
	}
	t.Logf("传输 PID %d 在取消后 %s 退出", pid, time.Since(started))
}
