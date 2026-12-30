package app_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

var codexPackage = func() string {
	command := "bin/codex"
	if runtime.GOOS == "windows" {
		command += ".cmd"
	}
	return `{"name":"@openai/codex","version":"synthetic","bin":{"codex":"` + command + `"}}`
}()

func TestS17Validity(t *testing.T) {
	x, a := surfaceSample(t)
	scope := p.SurfaceScope{Host: p.Codex}
	sample, control := x.Sessions[2], x.Sessions[4]
	inspect := func(samples ...p.SessionObservation) readmodel.SurfaceCell {
		a.CloseInspection()
		a.InspectSurface(scope)
		for _, s := range samples {
			a.ReviewSession(s)
		}
		return surfaceHost(t, a.Model().Inspection.Report, x.MainDir, p.Codex).Cells[2]
	}
	if got := inspect(sample, control); got.Verdict != p.Yes {
		t.Fatal("独立正对照", got)
	}
	for name, change := range map[string]func(*p.SessionObservation){
		"平台":  func(s *p.SessionObservation) { s.Platform = "other" },
		"版本":  func(s *p.SessionObservation) { s.HostVersion = "old" },
		"形态":  func(s *p.SessionObservation) { s.Runtime = "app" },
		"工作区": func(s *p.SessionObservation) { s.Workspace = "other" },
		"档位":  func(s *p.SessionObservation) { s.Level = p.Direct },
		"模式":  func(s *p.SessionObservation) { s.Mode = p.CLIIndex },
		"未来":  func(s *p.SessionObservation) { s.At = time.Now().Add(time.Hour) },
		"无时间": func(s *p.SessionObservation) { s.At = time.Time{} },
		"无摘要": func(s *p.SessionObservation) { s.TargetDigest = "" },
		"无对照": func(s *p.SessionObservation) { s.ControlSession = "" },
		"自引":  func(s *p.SessionObservation) { s.ControlSession = s.Session },
	} {
		bad := sample
		change(&bad)
		if got := inspect(bad, control); got.Verdict != p.Unknown || got.Reason == "" {
			t.Errorf("%s 获采信 %+v", name, got)
		}
		if got := inspect(bad, control, sample); got.Verdict != p.Yes {
			t.Errorf("%s 污染合格样本 %+v", name, got)
		}
	}
	for name, change := range map[string]func(*p.SessionObservation){
		"不存在":  func(c *p.SessionObservation) { c.Session = "other" },
		"互引":   func(c *p.SessionObservation) { c.ControlSession = sample.Session },
		"异宿主":  func(c *p.SessionObservation) { c.Host = p.Pi },
		"异工作区": func(c *p.SessionObservation) { c.Workspace = "other" },
		"过期":   func(c *p.SessionObservation) { c.TargetDigest = "old" },
		"未成功":  func(c *p.SessionObservation) { c.Verdict = p.No },
		"反证":   func(c *p.SessionObservation) { c.Deviation = "旁路" },
	} {
		bad := control
		change(&bad)
		if got := inspect(sample, bad); got.Verdict != p.Unknown {
			t.Errorf("错用对照 %s %+v", name, got)
		}
	}
	if got := inspect(sample, control, control); got.Verdict != p.Unknown {
		t.Error("对照别名重复", got)
	}
	failed := control
	failed.Verdict = p.No
	if got := inspect(sample, control, failed); got.Verdict != p.Unknown {
		t.Error("同一对照有成功也有失败", got)
	}
	failed.TargetDigest = "old"
	if got := inspect(sample, control, failed); got.Verdict != p.Yes {
		t.Error("过期的失败对照污染有效对照", got)
	}
	wrong := sample
	wrong.Deviation = "读取了另一份同名工作树"
	wrong.Session = "wrong"
	if got := inspect(wrong, control); got.Verdict != p.No || len(got.Counter) != 1 {
		t.Error("错读点名", got)
	}
	if got := inspect(wrong, control, sample); got.Verdict != p.Unknown || len(got.Counter) != 1 || len(got.Samples) != 1 {
		t.Error("点名反证冲突", got)
	}
	wrong.HostVersion = "old"
	if got := inspect(wrong, control); got.Verdict != p.Unknown || len(got.Counter) != 0 {
		t.Error("过期错读", got)
	}
	// 同样的内容也不能让会话自报的旁路目录变成受核对的原件。
	stray := sample
	stray.Target = p.Location{Dir: p.CanonicalPath(filepath.Join(x.Locations.Home, "other"))}
	for _, name := range []string{"SKILL.md", "resource.txt"} {
		data, err := os.ReadFile(filepath.Join(x.MainDir, name))
		if err != nil {
			t.Fatal(err)
		}
		testkit.Write(t, filepath.Join(string(stray.Target.Dir), name), string(data))
	}
	stray.Level = p.Unselected
	stray.Deviation = "另一份"
	inspect(stray, control)
	if h := surfaceHost(t, a.Model().Inspection.Report, string(stray.Target.Dir), p.Codex); h.Cells[2].Verdict != p.Unknown {
		t.Error("自报路径获采信")
	}
	index := filepath.Join(x.Locations.Home, ".codex/skills/kitmesh-skill-index")
	testkit.Write(t, filepath.Join(index, ".kitmesh-managed.json"), `{"schemaVersion":1,"kind":"skill-index","host":"codex"}`)
	testkit.Write(t, filepath.Join(index, "index.json"), "[]")
	if got := inspect(sample, control); got.Verdict != p.Unknown {
		t.Error("盘面已切换到 CLI，仍采信静态表")
	}
	if err := os.Rename(index, index+".off"); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(x.Locations.Home, "package.json")
	testkit.Write(t, manifest, strings.Replace(codexPackage, "synthetic", "new", 1))
	if got := inspect(sample, control); got.Verdict != p.Unknown {
		t.Error("版本变化", got)
	}
	if err := os.Remove(manifest); err != nil {
		t.Fatal(err)
	}
	if got := inspect(sample, control); got.Verdict != p.Unknown || !strings.Contains(got.Reason, "无法确认当前版本") {
		t.Error("缺版本", got)
	}
	testkit.Write(t, manifest, codexPackage)
	file := filepath.Join(x.MainDir, "resource.txt")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, file, "内容改变")
	if err := os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	a.InspectSurface(scope)
	if got := surfaceHost(t, a.Model().Inspection.Report, x.MainDir, p.Codex).Cells[2]; got.Verdict != p.Unknown {
		t.Error("资源已变", got)
	}
}

func TestS17SessionRoles(t *testing.T) {
	x, a := surfaceSample(t)
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".cmd"
	}
	testkit.Write(t, filepath.Join(x.Locations.Home, "package.json"), `{"version":"synthetic","bin":{"codex":"bin/codex`+suffix+`","pi":"bin/pi`+suffix+`"}}`)
	sample, control := x.Sessions[2], x.Sessions[4]
	control.Dimension = p.Explicit
	check := func(name string, explicit, onDemand p.Verdict, others ...p.SessionObservation) {
		t.Run(name, func(t *testing.T) {
			a.CloseInspection()
			a.InspectSurface(p.SurfaceScope{})
			a.ReviewSession(sample)
			for _, s := range others {
				a.ReviewSession(s)
			}
			got := verdicts(surfaceHost(t, a.Model().Inspection.Report, x.MainDir, p.Codex))
			if got[p.Explicit] != explicit || got[p.OnDemand] != onDemand {
				t.Fatalf("点名期望 %q，按需期望 %q，实际 %+v", explicit, onDemand, got)
			}
		})
	}
	wrong := control
	wrong.Deviation, wrong.Verdict = "错读了另一份同名原件", p.No
	check("对照同时有成功与错读", p.Unknown, p.Unknown, control, wrong)
	wrong.TargetDigest = "old"
	check("过期错读不影响对照", p.Yes, p.Unknown, control, wrong)
	pi := control
	pi.Host, pi.Level = p.Pi, p.Disabled
	check("仅异宿主对照", p.Unknown, p.Unknown, pi)
	check("异宿主同名对照", p.Yes, p.Unknown, control, pi)
	alt := control
	alt.Session = "alternate"
	reused := control
	reused.Dimension, reused.ControlSession, reused.Verdict = p.OnDemand, alt.Session, p.No
	check("对照兼任另一维观测", p.Unknown, p.Unknown, control, alt, reused)
	independent := sample
	independent.ControlSession = alt.Session
	check("已排除的观测不占用会话", p.Yes, p.Unknown, control, alt, reused, independent)
	reused.TargetDigest = "old"
	check("过期观测不占用对照名", p.Yes, p.Unknown, control, alt, reused)
	pi.Session = alt.Session
	foreign := sample
	foreign.Host, foreign.Level, foreign.ControlSession = p.Pi, p.Disabled, pi.Session
	check("异宿主同名观测", p.Yes, p.Unknown, control, pi, foreign)
}
