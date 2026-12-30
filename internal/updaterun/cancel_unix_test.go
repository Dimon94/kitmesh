//go:build !windows

package updaterun_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

// 在指定 Git 调用进入真实进程组之后才取消。刷新由最后一项成功回调放行。
func TestCancelGitT14T17(t *testing.T) {
	s := setup(t)
	s.install(t)
	s.check(t)
	r := s.runner(s.log.RecordUpdate)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	cmd := filepath.Join(bin, "git")
	gate := filepath.Join(bin, "phase")
	pids := filepath.Join(bin, "pids")
	testkit.Write(t, cmd, fmt.Sprintf(`#!/bin/sh
if [ -f "%[1]s" ]; then
 case "$(/bin/cat "%[1]s") $* " in
 "review "*" fetch "*|refresh*)
 exec "%[2]s" -c 'alias.pause=!echo $$ $PPID > "%[3]s"; exec /bin/sleep 60' pause ;;
 esac
fi
exec "%[2]s" "$@"
`, gate, git, pids))
	if err := os.Chmod(cmd, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	run := func(phase string, fn func(context.Context) error) {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- fn(ctx) }()
		var ids []string
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			select {
			case e := <-done:
				t.Fatalf("%s 未到暂停点 %v", phase, e)
			default:
			}
			data, _ := os.ReadFile(pids)
			ids = strings.Fields(string(data))
			if len(ids) == 2 {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) || len(ids) != 2 {
			t.Fatal(phase, ids, err)
		}
		for _, id := range ids {
			pid, err := strconv.Atoi(id)
			if err != nil || pid <= 0 {
				t.Fatal(ids)
			}
			for deadline := time.Now().Add(time.Second); syscall.Kill(pid, 0) == nil && time.Now().Before(deadline); {
				time.Sleep(10 * time.Millisecond)
			}
			if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
				t.Fatal("进程未回收", pid)
			}
		}
		t.Log(phase, ids, "已回收")
		if err := os.Remove(pids); err != nil {
			t.Fatal(err)
		}
	}
	testkit.Write(t, gate, "review")
	run("T14", func(ctx context.Context) error {
		_, err := r.Review(ctx, p.UpdateSelection{Roots: []p.CanonicalPath{s.First.Root}})
		return err
	})
	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	rev, err := r.Review(t.Context(), p.UpdateSelection{Originals: []p.CanonicalPath{s.Original.Path}})
	if err != nil || len(rev.Originals) != 1 {
		t.Fatal(rev, err)
	}
	var got []p.Result
	run("T17", func(ctx context.Context) error {
		return r.Apply(ctx, rev.ID, func(x p.Result) {
			got = append(got, x)
			if err := os.WriteFile(gate, []byte("refresh"), 0600); err != nil {
				t.Error(err)
			}
		})
	})
	if len(got) != 1 || got[0].Outcome != p.UpdateSuccess || read(t, filepath.Join(string(s.Original.Path), "resource.txt")) != "目标资源\n" {
		t.Fatal(got)
	}
	for _, target := range rev.Originals[0].Impact.Targets {
		if _, err := os.Lstat(filepath.Join(target.Path, "resource.txt")); !os.IsNotExist(err) {
			t.Fatal("退出后写入入口", target.Path, err)
		}
	}
}
