package app_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestMagpieCustomConfigDir(t *testing.T) {
	l := testkit.New(t)
	l.ConfigDir = filepath.Join(l.Home, "custom-config")
	testkit.Write(t, filepath.Join(l.ConfigDir, "magpie", "library.json"), `{"skills":[]}`)
	if !app.Open(l).Model().Magpie.Detected {
		t.Fatal("未检测到自定义配置目录下的 Magpie 清单")
	}
}

func TestMagpieS1S2S3S15(t *testing.T) {
	x := testkit.NewMagpie(t)
	dir := filepath.Dir(x.Journal)
	reg := filepath.Join(dir, "registry.json")
	data := strings.Replace(string(readFile(t, reg)), `"directorySlug":"sample"`, `"directorySlug":"sample","githubUpstream":{"repository":"first/tools","file":"sample/SKILL.md","revision":"0123456789012345678901234567890123456789","historical":false,"matchesContent":true}`, 1)
	testkit.Write(t, reg, data)
	raw := strings.Replace(string(readFile(t, x.Manifest)), `"name":"off"`, `"name":"unknown","agents":["codex"],"bundle":"unknown"},{"name":"off"`, 1)
	testkit.Write(t, x.Manifest, raw)
	a := app.Open(x.Locations)
	sel := p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{"manual": {p.Claude}, "sample": {p.Codex}, "unknown": {p.Codex}}}
	a.PreviewMagpie(sel)
	r := a.Model().MagpiePane.Review
	if r.ID == 0 || r.OffHere != 1 || len(r.Impact.Targets) != 1 || r.Items[0].Claims[0].PreviousLevel != p.ManualOnly || !strings.Contains(r.Items[2].FailureReason, "归属") {
		t.Fatal(r)
	}
	a.PreviewMagpie(p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{"manual": {p.Claude}}})
	r2 := a.Model().MagpiePane.Review
	if r2.ID == 0 || r2.ID == r.ID {
		t.Fatal("改选后未获得新的有效确认")
	}
	a.ConfirmMagpie(r.ID)
	pane := a.Model().MagpiePane
	if pane == nil || pane.Err != nil || pane.Review == nil || pane.Review.ID != r2.ID {
		t.Fatal("旧确认消费了新选择", pane)
	}
	history := filepath.Join(dir, "audit-history.json")
	assertUnwritten := func(backup string) {
		t.Helper()
		if string(readFile(t, x.Manifest)) != raw || string(readFile(t, reg)) != data {
			t.Fatal("无效确认改写了原名单或登记")
		}
		entry := filepath.Join(x.Locations.Home, ".claude/skills/manual")
		if target, err := filepath.EvalSymlinks(entry); err != nil || target != filepath.Join(filepath.Dir(x.First), "manual") {
			t.Fatal("无效确认改变了原分发入口", target, err)
		}
		for _, file := range []string{x.Journal, x.Calls, history, backup, filepath.Join(dir, "TakeoverSources")} {
			if _, err := os.Lstat(file); !os.IsNotExist(err) {
				t.Fatal(file, err)
			}
		}
	}
	assertUnwritten(r2.BackupDirectory)
	a.PreviewMagpie(p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{}})
	if a.Model().MagpiePane.Review.ID != 0 {
		t.Fatal("空选择可以提交")
	}
	a.ConfirmMagpie(r.ID)
	a.PreviewMagpie(sel)
	id := a.Model().MagpiePane.Review.ID
	a.CancelPreview()
	a.ConfirmMagpie(id)
	a.PreviewMagpie(sel)
	id = a.Model().MagpiePane.Review.ID
	path := filepath.Join(filepath.Dir(x.First), "manual", "SKILL.md")
	testkit.Write(t, path, string(readFile(t, path))+"变更")
	a.ConfirmMagpie(id)
	if a.Model().MagpiePane.Err == nil || !strings.Contains(a.Model().MagpiePane.Err.Error(), "manual 的原件") {
		t.Fatal("原件改变仍执行")
	}
	a.PreviewMagpie(sel)
	id = a.Model().MagpiePane.Review.ID
	if err := os.Remove(x.Shared); err != nil {
		t.Fatal(err)
	}
	a.ConfirmMagpie(id)
	if a.Model().MagpiePane.Err == nil || !strings.Contains(a.Model().MagpiePane.Err.Error(), "读者") {
		t.Fatal("读者变化未拒绝")
	}
	assertUnwritten(r.BackupDirectory)
	if err := os.Mkdir(history, 0755); err != nil {
		t.Fatal(err)
	}
	a.PreviewMagpie(sel)
	id = a.Model().MagpiePane.Review.ID
	a.ConfirmMagpie(id)
	before := readFile(t, x.Journal)
	a.ConfirmMagpie(id)
	b := app.Open(x.Locations).Model().Magpie
	if !bytes.Equal(before, readFile(t, x.Journal)) || b.Status != p.BatchCompleted || b.Details.Disabled != 2 || b.Details.SucceededCount != 1 || b.Details.FailedCount != 1 || !strings.Contains(b.Details.HistoryFailure, "操作记录未保存") || a.Model().MagpiePane.Err != nil {
		t.Fatal(b)
	}
	if string(readFile(t, x.Calls)) != "library skill agents manual cursor\n" || len(readFile(t, filepath.Join(x.Locations.Home, ".claude/skills/manual/.kitmesh-managed.json"))) == 0 {
		t.Fatal("仅手动未完成或重复停发")
	}
	testkit.Write(t, reg, `{"schemaVersion":99}`)
	a = app.Open(x.Locations)
	a.PreviewMagpie(sel)
	if a.Model().Blocked == nil || a.Model().MagpiePane != nil {
		t.Fatal("受限登记仍可接管")
	}
}

func TestMagpieS9Busy(t *testing.T) {
	x := testkit.NewMagpie(t)
	x.Checkpoint(t, p.PhaseOriginalSecured)
	q := make(chan func(), 10)
	a := app.OpenWithPost(x.Locations, func(f func()) { q <- f })
	defer a.TerminateInFlight()
	drain := func() {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for a.Model().Loading {
			select {
			case f := <-q:
				f()
			case <-deadline:
				t.Fatal("没有收到重扫或执行结果")
			}
		}
	}
	drain()
	a.ResumeMagpie("other")
	if a.Model().Loading {
		t.Fatal("错误批次占用操作槽")
	}
	a.ResumeMagpie("legacy")
	if !a.Model().Loading || a.Model().MagpiePane.Working == "" {
		t.Fatal("未消费操作槽")
	}
	a.ResumeMagpie("legacy")
	a.UndoMagpie("legacy")
	a.PreviewMagpie(p.MagpieSelection{})
	a.CancelPreview()
	drain()
	b := a.Model().Magpie
	if b.Status != p.BatchCompleted || !slices.Equal(b.Skills[0].RemainingAgents, []string{"cursor"}) || strings.Count(string(readFile(t, x.Calls)), "agents manual") != 1 {
		t.Fatal(b)
	}
}
