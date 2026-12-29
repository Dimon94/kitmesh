//go:build !windows

package app

import (
	"errors"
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

func TestPreviewPublicS1S2S3S7(t *testing.T) {
	l, tree := testkit.NewSource(t)
	root := string(tree.Root)
	testkit.Git(t, root, "branch", "preview")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	shim := filepath.Join(bin, "git")
	testkit.Write(t, shim, `#!/bin/sh
export GIT_ALLOW_PROTOCOL=file
exec "`+git+`" -c "url.file://`+root+`.insteadOf=https://github.com/Demo/Repo.git" "$@"
`)
	if err := os.Chmod(shim, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	a := Open(l)
	queue := make(chan func(), 1)
	a.post = func(fn func()) { queue <- fn }
	next := func() func() {
		t.Helper()
		select {
		case fn := <-queue:
			return fn
		case <-time.After(10 * time.Second):
			t.Fatal("等待来源读取超时")
			return nil
		}
	}
	support := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	empty := func() {
		t.Helper()
		if files, err := os.ReadDir(filepath.Join(support, "SourcePreviews")); err != nil || len(files) != 0 {
			t.Fatal(files, err)
		}
		for _, path := range []string{filepath.Join(support, "Sources"), filepath.Join(support, "registry.json"), filepath.Join(l.Home, ".codex")} {
			if _, err := os.Stat(path); !os.IsNotExist(err) {
				t.Fatal(path, err)
			}
		}
	}
	a.PreviewSource("http://example.invalid/private")
	next()()
	if a.Model().Preview.Err == nil {
		t.Fatal("未拒绝 HTTP")
	}
	if _, err := os.Stat(support); !os.IsNotExist(err) {
		t.Fatal("非法地址进入暂存", err)
	}
	a.PreviewSource("Demo/Repo")
	late := next()
	if !a.Model().Preview.Reading {
		t.Fatal("等待发布时应可取消")
	}
	a.CancelPreview()
	a.PreviewSource("https://github.com/Demo/Repo/tree/preview/alpha")
	late()
	if v := a.Model().Preview; !v.Reading || len(v.Candidates) != 0 {
		t.Fatal(v)
	}
	next()()
	v := a.Model().Preview
	if v.Err != nil || v.Branch != "preview" || len(v.Candidates) != 2 || len(v.Preselected) != 1 || v.Preselected[0].RelativeDir != "alpha" {
		t.Fatal(v)
	}
	for _, c := range v.Candidates {
		if c.Head == "" || c.Fingerprint == "" || c.ID.Source != "github.com/Demo/Repo" || !strings.Contains(c.Description, c.Name) || c.Original.Path == "" {
			t.Fatal(c)
		}
		if _, err := os.Stat(filepath.Join(string(c.Original.Path), "resource.txt")); err != nil {
			t.Fatal(err)
		}
		t.Log(c.Name, c.Description, c.ID, c.Head, c.Original.Path)
	}
	if _, err := os.Stat(string(v.Destination)); !os.IsNotExist(err) {
		t.Fatal("提前落位", err)
	}
	a.EditSource("Demo/Repo")
	empty()
	a.PreviewSource("Demo/Repo")
	late = next()
	a.CancelPreview()
	late()
	if a.Model().Preview != nil {
		t.Fatal("取消后旧预览复现")
	}
	empty()
}

func TestTerminateReleasesOnlyUnretainedPreviews(t *testing.T) {
	for _, phase := range []string{"visible", "waiting-for-window", "retained"} {
		t.Run(phase, func(t *testing.T) {
			l := publicInstall(t)
			a := Open(l)
			queue := make(chan func(), 1)
			a.post = func(fn func()) { queue <- fn }
			a.PreviewSource("Demo/Repo")
			var publish func()
			select {
			case publish = <-queue:
			case <-time.After(10 * time.Second):
				t.Fatal("来源读取未完成")
			}
			support := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
			stages := filepath.Join(support, "SourcePreviews")
			entries, err := os.ReadDir(stages)
			if err != nil || len(entries) != 1 {
				t.Fatal(entries, err)
			}
			staged := filepath.Join(stages, entries[0].Name())
			var retained string
			if phase != "waiting-for-window" {
				publish()
				v := a.Model().Preview
				if v.Err != nil || len(v.Candidates) == 0 {
					t.Fatal(v)
				}
				a.WindowClosed()
				if a.Model().Preview != v {
					t.Fatal("常驻关窗撤销了预览")
				}
				if _, err := os.Stat(staged); err != nil {
					t.Fatal("常驻关窗清理了暂存", err)
				}
				if phase == "retained" {
					a.post = nil
					a.SelectInstall([]p.SkillID{v.Candidates[0].ID}, map[p.Host]p.ExposureLevel{})
					if v = a.Model().Preview; v.Review == nil {
						t.Fatal(v)
					}
					a.ConfirmInstall(v.Review.ID)
					if v = a.Model().Preview; v.Result == nil {
						t.Fatal(v)
					}
					retained = string(v.Result.Originals[0])
				}
			}
			a.TerminateInFlight()
			if _, err := os.Lstat(staged); !os.IsNotExist(err) {
				t.Fatal("实际退出后暂存仍在", err)
			}
			if retained != "" {
				if _, err := os.Stat(filepath.Join(retained, "SKILL.md")); err != nil {
					t.Fatal("实际退出清理了已保留原件", err)
				}
			} else if _, err := os.Lstat(filepath.Join(support, "registry.json")); !os.IsNotExist(err) {
				t.Fatal("退出未登记的预览写入了登记", err)
			}
			t.Log("退出后本轮暂存已释放，已保留原件可读", retained)
		})
	}
}

func TestTerminateCancelsReadingSource(t *testing.T) {
	l := publicInstall(t)
	pidFile := filepath.Join(l.Home, "clone-pid")
	testkit.Write(t, filepath.Join(l.Home, "bin/git"), `#!/bin/sh

echo "$$" > "`+pidFile+`"
exec /bin/sleep 30
`)
	a := Open(l)
	queue := make(chan func(), 1)
	a.post = func(fn func()) { queue <- fn }
	a.PreviewSource("Demo/Repo")
	var pid int
	deadline := time.After(10 * time.Second)
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for pid == 0 {
		select {
		case <-tick.C:
			raw, _ := os.ReadFile(pidFile)
			pid, _ = strconv.Atoi(strings.TrimSpace(string(raw)))
		case <-deadline:
			t.Fatal("未启动受控克隆")
		}
	}
	t.Cleanup(func() {
		if syscall.Kill(pid, 0) == nil {
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
	})
	a.TerminateInFlight()
	stages := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "SourcePreviews")
	entries, err := os.ReadDir(stages)
	if err != nil || len(entries) != 0 {
		t.Fatal("退出未等待当前克隆回收", entries, err)
	}
	if err := syscall.Kill(pid, 0); err != syscall.ESRCH {
		t.Fatal("实际退出未终止克隆", err)
	}
	t.Log("实际退出等待克隆进程结束并释放暂存，无须处理窗口回调")
}

// #303：远程预览扫描检出时，退出取消必须结束 git config 的父子进程。
func TestTerminateReapsPreviewSourceScan(t *testing.T) {
	l, tree := testkit.NewSource(t)
	root := string(tree.Root)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	a := Open(l)
	queue := make(chan func(), 1)
	a.post = func(fn func()) { queue <- fn }
	bin := t.TempDir()
	pids := filepath.Join(bin, "config-pids")
	shim := filepath.Join(bin, "git")
	testkit.Write(t, shim, `#!/bin/sh
if [ "$*" = "config --local --get remote.origin.url" ]; then
  echo $$ >> "`+pids+`"
  sleep 5 &
  echo $! >> "`+pids+`"
  wait
  exit 0
fi
export GIT_ALLOW_PROTOCOL=file
exec "`+git+`" -c "url.file://`+root+`.insteadOf=https://github.com/Demo/Repo.git" "$@"
`)
	if err := os.Chmod(shim, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	a.PreviewSource("Demo/Repo")
	var ids []string
	for deadline := time.Now().Add(10 * time.Second); len(ids) < 2 && time.Now().Before(deadline); {
		data, _ := os.ReadFile(pids)
		ids = strings.Fields(string(data))
		time.Sleep(10 * time.Millisecond)
	}
	if len(ids) != 2 {
		t.Fatal("预览未进入检出的来源扫描", ids)
	}
	start := time.Now()
	a.TerminateInFlight()
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatal("退出等待未及时返回", elapsed)
	}
	for _, id := range ids {
		pid, err := strconv.Atoi(id)
		if err != nil || pid <= 0 {
			t.Fatal(id)
		}
		if !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			t.Fatal("Git 进程残留", pid)
		}
	}
	if data, _ := os.ReadFile(pids); len(strings.Fields(string(data))) != 2 {
		t.Fatal("取消后又启动了 Git", string(data))
	}
	t.Logf("退出耗时 %s，git 父子进程 %v 已回收", elapsed, ids)
}
