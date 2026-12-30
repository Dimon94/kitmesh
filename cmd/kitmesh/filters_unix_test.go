//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestToolbarUpdateCandidate(t *testing.T) {
	f := testkit.NewCheckouts(t)
	t.Setenv("HOME", f.Home)
	t.Setenv("PATH", f.Home+":"+os.Getenv("PATH"))
	for _, root := range []string{string(f.First.Root), string(f.Second.Root)} {
		testkit.Git(t, root, "remote", "set-url", "origin", "git@example.invalid:Demo/Repo.git")
	}
	ssh := filepath.Join(f.Home, "ssh")
	testkit.Write(t, ssh, "#!/bin/sh\nexec git upload-pack \"$HOME/remote\"\n")
	if err := os.Chmod(ssh, 0755); err != nil {
		t.Fatal(err)
	}
	posts := make(chan func(), 32)
	a := app.OpenWithPost(f.Locations, func(fn func()) { posts <- fn })
	defer a.TerminateInFlight()
	a.WindowOpened()
	wait := func(done func() bool) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for !done() {
			select {
			case fn := <-posts:
				fn()
			case <-deadline:
				t.Fatal("等待检查超时")
			}
		}
	}
	wait(func() bool { return a.Model().Summary != nil })
	if len(a.Model().Candidates()) == 0 {
		t.Fatal(a.Model().Summary, a.Model().Errors)
	}
	view := ui.NewTester(func() { setTheme(); windowContent(a, f.Locations, newWindowState(a), ui.NewSignal(false)) }, 860, 640)
	defer view.Close()
	bounds := func(label string) ui.Rect {
		t.Helper()
		x, ok := view.AccessNamed(label)
		if !ok || x.Bounds.W <= 0 || x.Bounds.X+x.Bounds.W > 860 {
			t.Fatal(label, x.Bounds, view.Texts())
		}
		return x.Bounds
	}
	refresh, add := bounds("检查更新"), bounds("添加")
	check := func() {
		t.Helper()
		update := bounds("全部更新")
		if bounds("搜索 1 个技能").W != 240 || bounds("检查更新") != refresh || bounds("添加") != add || update.Y < add.Y+add.H {
			t.Fatal(update, refresh, add, view.Texts())
		}
	}
	check()
	button := focusButton(t, view, "检查更新")
	a.CheckNow()
	wait(func() bool { return a.Model().Progress.Total > 0 })
	view.Frame()
	bounds("检查中 0/2")
	sameButton(t, view, button, button.Name, true)
	if _, shown := view.AccessNamed("正在检查更新"); shown {
		t.Fatal("首帧不应提前显示检查动画")
	}
	view.Advance(time.Second)
	check()
	progress := bounds("检查中 0/2")
	if progress.X < bounds("全部更新").X+bounds("全部更新").W {
		t.Fatal(progress)
	}
	click := func(labels ...string) {
		t.Helper()
		for _, label := range labels {
			if err := view.Click(label); err != nil {
				t.Fatal(err, view.Texts())
			}
			view.Advance(time.Second)
		}
	}
	click("筛选", "宿主", "Codex")
	view.Key(0, ui.KeyEscape)
	view.Advance(time.Second)
	bounds("筛选 1")
	check()
	click("清除筛选")
	bounds("筛选")
	check()
	click("MCP")
	if bounds("重新核对") != refresh || bounds("添加服务器") != add {
		t.Fatal(refresh, add, view.Texts())
	}
	click("SKILL")
	check()
	wait(func() bool { return a.Model().Summary != nil })
}
