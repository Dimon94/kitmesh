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
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestInheritedOutput(t *testing.T) {
	if leader := os.Getenv("KITMESH_PIPE_LEADER"); leader != "" {
		// 脱离原组，确保取消时只能靠管道兜底结束等待。
		if err := syscall.Setpgid(0, 0); err != nil {
			t.Fatal(err)
		}
		for strconv.Itoa(os.Getppid()) == leader {
			time.Sleep(time.Millisecond)
		}
		gate := os.NewFile(3, "gate")
		fmt.Fprintln(gate, "ready")
		if _, err := gate.Read(make([]byte, 1)); err == nil {
			fmt.Println("tail")
		}
		os.Exit(0)
	}

	dir := t.TempDir()
	script(t, dir, "git", `echo head
KITMESH_PIPE_LEADER=$$ "$1" -test.run=^TestInheritedOutput$ &
exit 0`)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	for _, name := range []string{"complete", "cancel"} {
		t.Run(name, func(t *testing.T) {
			pair, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
			if err != nil {
				t.Fatal(err)
			}
			syscall.CloseOnExec(pair[0])
			syscall.CloseOnExec(pair[1])
			gate := os.NewFile(uintptr(pair[0]), "gate")
			defer gate.Close()
			child := os.NewFile(uintptr(pair[1]), "child")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			cmd := git.CommandContext(ctx, os.Args[0])
			cmd.ExtraFiles = []*os.File{child}
			var out []byte
			done := make(chan struct{})
			go func() {
				out, err = cmd.Output()
				child.Close()
				close(done)
			}()
			var ready string
			if _, err := fmt.Fscanln(gate, &ready); err != nil || ready != "ready" {
				t.Fatal("未观察到组长退出", err)
			}
			// 两条路径都在组长退出超过一秒后才放行或取消。
			time.Sleep(1300 * time.Millisecond)
			if name == "complete" {
				if _, err := gate.Write([]byte{1}); err != nil {
					t.Fatal(err)
				}
				<-done
				if err != nil || string(out) != "head\ntail\n" {
					t.Fatalf("输出 %q，返回 %v", out, err)
				}
				return
			}
			cancel()
			select {
			case <-done:
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("等待管道时取消返回 %v", err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("取消后仍在等待管道")
			}
		})
	}
}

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
		if os.Getenv("KITMESH_WAIT_TO_JOIN") == "1" {
			fmt.Fprintln(ready, parent)
			if _, err := os.NewFile(4, "join").Read(make([]byte, 1)); err != nil {
				t.Fatal(err)
			}
		}
		if err := syscall.Setpgid(0, parent); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(ready, syscall.Getpgrp())
		time.Sleep(3 * time.Second)
		return
	}

	t.Run("afterFirstKill", func(t *testing.T) { cancelDuringSpawn(t, false) })
	if runtime.GOOS == "darwin" {
		t.Run("afterEPERM", func(t *testing.T) { cancelDuringSpawn(t, true) })
	}
}

func cancelDuringSpawn(t *testing.T, late bool) {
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
	var release *os.File
	if late {
		gate, writer, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		defer gate.Close()
		defer writer.Close()
		release = writer
		t.Setenv("KITMESH_WAIT_TO_JOIN", "1")
		cmd.ExtraFiles = append(cmd.ExtraFiles, gate)
	} else {
		cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	}

	var pid, group int
	start := time.Now()
	run := func(t *testing.T) {
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		w.Close()
		if _, err := fmt.Fscanln(r, &pid); err != nil {
			t.Fatal(err)
		}
		if !late {
			start = time.Now()
		}
		cancel()
		if late {
			var parent int
			if _, err := fmt.Fscanln(r, &parent); err != nil || parent != cmd.Process.Pid {
				t.Fatal("未观察到组长退出", parent, err)
			}
			// 用虚拟时钟让第 10 ms 的信号命中僵尸组长，再放行真实孙进程。
			probe := syscall.Kill(-parent, 0)
			t.Logf("仅剩组长时 kill(-%d, 0) = %v", parent, probe)
			if !errors.Is(probe, syscall.EPERM) {
				t.Error("未复现僵尸组长的 EPERM")
			}
			time.Sleep(11 * time.Millisecond)
			synctest.Wait()
			if _, err := release.Write([]byte{1}); err != nil {
				t.Fatal(err)
			}
		}
		// 保留组长直到入组完成，避免测试本身先回收组长。
		_, joined := fmt.Fscanln(r, &group)
		if late {
			time.Sleep(40 * time.Millisecond)
			synctest.Wait()
		}
		err = cmd.Wait()
		if joined != nil || group != cmd.Process.Pid {
			t.Fatalf("孙进程 %d 未加入组 %d：%d，%v", pid, cmd.Process.Pid, group, joined)
		}
		if err == nil || !errors.Is(ctx.Err(), context.Canceled) {
			t.Fatalf("取消返回 %v，ctx=%v", err, ctx.Err())
		}
	}
	if late {
		synctest.Test(t, run)
	} else {
		run(t)
	}
	elapsed := time.Since(start)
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

func TestFastForwardCancel(t *testing.T) {
	x := testkit.NewCheckouts(t)
	t.Setenv("HOME", x.Home)
	g := git.New(x.Locations)
	localTransport(t, "https://example.invalid/Demo/Repo.git", x.Remote)
	plan := planFor(t, g, x.First)
	pid := filepath.Join(x.Home, "pid")
	intercept(t, `case " $* " in *" merge "*) echo $$ > "`+pid+`"; exec sleep 60;; esac`)
	cancelTransfer(t, pid, func(ctx context.Context) error { _, err := g.FastForward(ctx, plan); return err })
	if f := inspect(t, g, x.First); f.Head != plan.Candidate.Head || f.Dirty {
		t.Fatal(f)
	}
}
