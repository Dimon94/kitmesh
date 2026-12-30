package app_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestS16RegistryInspection(t *testing.T) {
	x, a := surfaceSample(t)
	path := filepath.Join(support(x.Locations), "registry.json")
	before := disk(t, x.Locations)
	original := before[path]
	for _, tc := range []struct {
		body   string
		reason registry.Reason
	}{
		{"{", registry.Corrupt}, {`{"schemaVersion":4}`, registry.FutureVersion},
	} {
		a.InspectSurface(p.SurfaceScope{Host: p.Codex})
		for _, s := range x.Sessions {
			a.ReviewSession(s)
		}
		if verdicts(surfaceHost(t, a.Model().Inspection.Report, x.MainDir, p.Codex))[p.OnDemand] != p.Yes {
			t.Fatal("检查未取得按需证据")
		}
		testkit.Write(t, path, tc.body)
		before[path] = tc.body
		a.Rescan()
		m := a.Model()
		var blocked *registry.LoadError
		if !errors.As(m.Blocked, &blocked) || blocked.Reason != tc.reason || blocked.Path != path || m.Library.Count != 0 {
			t.Fatalf("登记受限原因或列表错误 %v", m.Blocked)
		}
		if m.Inspection != nil || m.Reader != nil {
			t.Errorf("%v 仍保留旧选择或证据", tc.reason)
		}
		if !reflect.DeepEqual(before, disk(t, x.Locations)) {
			t.Fatal("受限时改动了登记、入口或检出")
		}
		testkit.Write(t, path, original)
		before[path] = original
		a.Rescan()
		a.InspectSurface(p.SurfaceScope{Host: p.Codex})
		m = a.Model()
		if m.Blocked != nil || m.Inspection == nil || verdicts(surfaceHost(t, m.Inspection.Report, x.MainDir, p.Codex))[p.OnDemand] != p.Unknown {
			t.Errorf("%v 恢复后未重新核对或沿用旧证据", tc.reason)
		}
		if !reflect.DeepEqual(before, disk(t, x.Locations)) {
			t.Fatal("恢复时改动了登记、入口或检出")
		}
		a.CloseInspection()
	}
}

// 先完成检查读取，等受限扫描发布后再投递旧结果。
func TestS16LateInspectionAfterBlockedScan(t *testing.T) {
	l := testkit.New(t)
	testkit.Write(t, filepath.Join(l.Home, ".claude/skills/demo/SKILL.md"), skill("demo"))
	posted := make(chan func(), 1)
	a := app.OpenWithPost(l, func(f func()) { posted <- f })
	(<-posted)()
	a.InspectSkill(a.Model().Catalog.Unattributed[0], p.SurfaceScope{Host: p.Claude})
	late := <-posted
	if v := a.Model().Inspection; v == nil || !v.Loading {
		t.Fatal("检查未进入等待状态")
	}
	testkit.Write(t, filepath.Join(support(l), "registry.json"), "{")
	a.Rescan()
	(<-posted)()
	if m := a.Model(); m.Blocked == nil || m.Inspection != nil {
		t.Fatal("受限扫描未清空检查")
	}
	late()
	if m := a.Model(); m.Inspection != nil || m.Blocked == nil || m.Library.Count != 0 {
		t.Fatal("迟到结果恢复了旧检查")
	}
}
