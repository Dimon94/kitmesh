//go:build unix

package app_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestExposureBatchRetainsRegistryInvalidationCause(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude")
	_, sk, o := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed})
	a := app.Open(l)
	plan := planScopedIndex(t, a, []p.Selection{batch2Selection(t, a, sk.ID, o.Path, p.Codex, p.Direct), batch2Selection(t, a, sk.ID, o.Path, p.Claude, p.Direct)}, 2)
	regPath := filepath.Join(support(l), "registry.json")
	if e := os.WriteFile(regPath, append(readFile(t, regPath), ' '), 0600); e != nil {
		t.Fatal(e)
	}
	if err := a.ConfirmExposurePlan(plan.ID); err == nil {
		t.Fatal("登记外改后应拒绝确认")
	}
	rep := a.Model().ExposureReport
	if rep == nil || len(rep.Outcomes) != 2 {
		t.Fatalf("缺少逐宿主结果：%+v", rep)
	}
	for _, o := range rep.Outcomes {
		if o.ClaimSaved || !o.Readback.RegistryUnknown || len(o.Readback.Issues) != 1 ||
			o.Readback.Issues[0].Path != regPath || !strings.Contains(o.Readback.Issues[0].Reason, "已在外部更改") {
			t.Errorf("宿主 %s 丢失登记未知或原始原因：%+v", o.Host, o.Readback)
		}
	}
}
func TestTakeoverRegistryFailureReportsUnknownAndMigrationPath(t *testing.T) {
	l := testkit.New(t)
	repo := filepath.Join(l.Home, "kit")
	skillDir := filepath.Join(repo, "skills", "release-notes")
	testkit.Write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: release-notes\ndescription: 生成发布说明\n---\n# release-notes\n")
	testkit.Repository(t, repo, "https://github.com/demo/kit.git")
	sourceHostsWithGit(t, l, "antigravity", "codex")
	testkit.Write(t, filepath.Join(l.Home, ".gemini", "GEMINI.md"), "# 个人规则\n保持简洁。\n")
	if err := os.MkdirAll(filepath.Join(l.Home, ".codex", "skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(skillDir, filepath.Join(l.Home, ".codex", "skills", "release-notes")); err != nil {
		t.Fatal(err)
	}
	regPath := filepath.Join(support(l), "registry.json")
	writeJSON(t, regPath, registration(2))
	beforeReg, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	beforeRule, err := os.ReadFile(filepath.Join(l.Home, ".gemini", "GEMINI.md"))
	if err != nil {
		t.Fatal(err)
	}

	a := app.Open(l)
	var rowID p.RowID
	for _, s := range a.Model().Catalog.Skills {
		if s.Name == "release-notes" {
			rowID = s.RowID
			break
		}
	}
	if rowID == "" {
		t.Fatalf("未发现未接管技能 release-notes: %+v", a.Model().Catalog.Skills)
	}

	c := a.PreviewTakeover("row:release-notes", rowID)
	if c == nil || len(c.Candidates) != 1 || c.SelectedOriginal == "" {
		t.Fatalf("单原件接管预览异常：%+v", c)
	}
	c = a.SelectTakeover(c.SelectedOriginal, map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
	if c == nil || c.ID == 0 || c.Err != nil || c.MigrationPath == "" || len(c.FirstGuidance) != 1 {
		t.Fatalf("合并预览应含首次指引与 v2 升级：%+v", c)
	}
	if e := os.WriteFile(regPath, append(beforeReg, ' '), 0600); e != nil {
		t.Fatal(e)
	}
	if err := a.ConfirmExposurePlan(c.ID); err == nil {
		t.Fatal("登记外改后应拒绝接管")
	}
	rep := a.Model().ExposureReport
	if rep == nil || len(rep.Outcomes) != 1 {
		t.Fatalf("缺少接管失败结果：%+v", rep)
	}
	o := rep.Outcomes[0]
	if o.ClaimSaved || !o.Readback.RegistryUnknown || o.MigrationPath != c.MigrationPath ||
		len(o.Readback.Issues) != 1 || o.Readback.Issues[0].Path != regPath ||
		!strings.Contains(o.Readback.Issues[0].Reason, "已在外部更改") {
		t.Fatalf("接管失败丢失登记事实或原件位置：%+v", o)
	}
	if !bytes.Equal(beforeRule, readFile(t, filepath.Join(l.Home, ".gemini", "GEMINI.md"))) ||
		!bytes.Equal(append(beforeReg, ' '), readFile(t, regPath)) {
		t.Fatal("登记提交失败后改写了登记或规则")
	}
}
func TestExposureQueuePreservesDistinctUnlistedFailures(t *testing.T) {
	for _, tc := range []struct {
		name, second string
		wantVersion  int
	}{
		{"不同原因", `{"schemaVersion":99}`, 1},
		{"相同原因", "broken", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			_, sk, o := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			_, sk2, o2 := batch1InstallPersonal(t, l, "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			posts := make(chan func(), 12)
			a := app.OpenWithPost(l, func(f func()) { posts <- f })
			defer a.TerminateInFlight()
			next := func() func() {
				select {
				case publish := <-posts:
					return publish
				case <-time.After(5 * time.Second):
					t.Fatal("后台结果未到达")
					return nil
				}
			}
			next()()
			path := filepath.Join(support(l), "registry.json")
			plan := planScopedIndex(t, a, []p.Selection{batch2Selection(t, a, sk.ID, o.Path, p.Codex, p.ManualOnly)}, 1)
			testkit.Write(t, path, "broken")
			if err := a.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			first := next()
			plan2 := planScopedIndex(t, a, []p.Selection{batch2Selection(t, a, sk2.ID, o2.Path, p.Codex, p.ManualOnly)}, 1)
			testkit.Write(t, path, tc.second)
			if err := a.ConfirmExposurePlan(plan2.ID); err != nil {
				t.Fatal(err)
			}
			second := next()
			first()
			second()
			rep := a.Model().ExposureReport
			if rep == nil || rep.Err == nil || rep.UnlistedErr == nil {
				t.Fatalf("缺少无对应项的失败：%+v", rep)
			}
			for _, err := range []error{rep.Err, rep.UnlistedErr} {
				if strings.Count(err.Error(), "登记已损坏") != 1 || strings.Count(err.Error(), "登记版本过高") != tc.wantVersion {
					t.Errorf("两轮登记读取错误不完整或重复：%v", err)
				}
			}
		})
	}
}

func TestFinishExitFailureSummaryPreservesRawError(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	a, sk, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	plan := a.PreviewExit("alpha", sk.ID, app.ExitStopHost, p.Codex)
	target := plan.Impact.Targets[0]
	scope := p.ExitScope{ID: sk.ID, Claims: []p.Claim{target.Claim}, Targets: plan.Impact.Targets}
	reg := registry.New(l)
	rec, e := reg.Load()
	if e != nil {
		t.Fatal(e)
	}
	scope.Claims = rec.Claims
	chmodPath(t, target.Path, 0500)
	defer os.Chmod(target.Path, 0755)
	w := projection.New(l, "").WithdrawReviewed(scope, false)
	if len(w.Failed) == 0 || w.Failed[0].RawErr == "" {
		t.Fatalf("wrong setup %+v", w)
	}
	_, e = reg.Commit(registry.FinishExit(scope, w))
	if e == nil || !strings.Contains(e.Error(), w.Failed[0].Detail()) {
		t.Fatalf("撤回摘要缺少失败原文：%v，原文 %q", e, w.Failed[0].RawErr)
	}
}
