//go:build !windows

package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func committedExposureFixture(t *testing.T) (scopedIndexFixture, p.Selection, p.InstallTarget) {
	t.Helper()
	f := newScopedIndexFixture(t)
	item := f.choose(t, p.Codex, p.Disabled, p.Direct)[1]
	plan := planScopedIndex(t, f.app, []p.Selection{item}, 1)
	target := plan.Impact.Targets[0]
	batch := projection.NewExitBatch(f.app.Model().Records, nil)
	batch.WatchIndex(plan.Impact.Targets)
	r, _ := projection.New(f.loc, "").WithdrawIndexChange(context.Background(), target, &batch)
	if len(r.Issues) != 0 {
		t.Fatal(r.Issues)
	}
	reg := registry.New(f.loc)
	if _, err := reg.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Commit(registry.SetExposure([]p.Claim{target.Claim})); err != nil {
		t.Fatal(err)
	}
	return f, item, target
}

func TestS6PublicationResumesAfterRepeatedFailure(t *testing.T) {
	for _, initial := range []bool{false, true} {
		name := "提交后重开"
		if initial {
			name = "首次发布已失败"
		}
		t.Run(name, func(t *testing.T) {
			f, item, target := committedExposureFixture(t)
			if initial {
				first := app.Open(f.loc)
				plan := planScopedIndex(t, first, []p.Selection{item}, 1)
				chmodPath(t, target.Path, 0500)
				err := first.ConfirmExposurePlan(plan.ID)
				chmodPath(t, target.Path, 0755)
				if err == nil {
					t.Fatal("首次发布应失败")
				}
			}
			reopened := app.Open(f.loc)
			plan := planScopedIndex(t, reopened, []p.Selection{item}, 1)
			dir := filepath.Join(target.Path, "agents")
			before := readFile(t, f.table)
			chmodPath(t, dir, 0500)
			err := reopened.ConfirmExposurePlan(plan.ID)
			chmodPath(t, dir, 0755)
			if err == nil || !strings.Contains(err.Error(), filepath.Join(dir, "openai.yaml")) ||
				!strings.Contains(err.Error(), "重新选择") || strings.Contains(err.Error(), "所有 AI 的技能目录之外") {
				t.Fatalf("可续办的策略删除失败应提示重选：%v", err)
			}
			last := app.Open(f.loc)
			plan = planScopedIndex(t, last, []p.Selection{item}, 1)
			if err := last.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, f.table); !bytes.Equal(got, before) {
				t.Fatal("未选行受损")
			}
		})
	}
}

func TestS6PublicationFailureKeepsVerifiedWithdrawalResult(t *testing.T) {
	l, a, one, o, table := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.Indexed)
	item := batch2Selection(t, a, one.ID, o.Path, p.Antigravity, p.Direct)
	plan := planScopedIndex(t, a, []p.Selection{item}, 1)
	policy := filepath.Join(plan.Impact.Targets[0].Path, "agents", "openai.yaml")
	chmodPath(t, filepath.Dir(policy), 0500)
	err := a.ConfirmExposurePlan(plan.ID)
	chmodPath(t, filepath.Dir(policy), 0755)
	if err == nil {
		t.Fatal("应报告入口失败")
	}
	outcome := a.Model().ExposureReport.Outcomes[0]
	if !outcome.ClaimSaved || outcome.Readback.Index != p.Verified || outcome.Readback.Rule != p.Verified ||
		!strings.Contains(err.Error(), policy) || strings.Contains(err.Error(), "未核对索引") || strings.Contains(err.Error(), "入口保持原档位") {
		t.Fatalf("错误与各阶段状态不符：%v %+v", err, outcome.Readback)
	}
	for _, path := range []string{table, filepath.Join(l.Home, ".gemini", "GEMINI.md")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("应已撤回 %s：%v", path, err)
		}
	}
}

func TestS6PublicationReopensExactIntermediateFiles(t *testing.T) {
	for _, stage := range []string{"正文后", "策略后", "标记前", "手改", "旧临时同内容", "旧临时异内容", "根目录暂存残留"} {
		t.Run(stage, func(t *testing.T) {
			f, item, target := committedExposureFixture(t)
			body := filepath.Join(target.Path, "SKILL.md")
			policy := filepath.Join(target.Path, "agents", "openai.yaml")
			marker := filepath.Join(target.Path, ".kitmesh-managed.json")
			newBody := readFile(t, filepath.Join(string(item.Original.Path), "SKILL.md"))
			raw := batch1RegistryBytes(t, f.loc)
			table := readFile(t, f.table)
			oldMarker := readFile(t, marker)
			testkit.Write(t, body, string(newBody))
			var blocker, orphan string
			switch stage {
			case "策略后", "标记前":
				if err := os.Remove(policy); err != nil {
					t.Fatal(err)
				}
			case "手改":
				blocker = filepath.Join(target.Path, "user.txt")
				testkit.Write(t, blocker, "用户内容")
			case "旧临时同内容", "旧临时异内容":
				blocker = body + ".kitmesh-new"
				text := string(newBody)
				if stage == "旧临时异内容" {
					text = "用户内容"
				}
				testkit.Write(t, blocker, text)
			case "根目录暂存残留":
				f, err := os.CreateTemp(filepath.Dir(target.Path), ".kitmesh-*")
				if err != nil {
					t.Fatal(err)
				}
				orphan = f.Name()
				if _, err := f.Write(newBody); err != nil {
					t.Fatal(err)
				}
				if err := f.Close(); err != nil {
					t.Fatal(err)
				}
			}
			reopened := app.Open(f.loc)
			plan := reopened.PreviewExposurePlan("S6", []p.Selection{item})
			if blocker != "" {
				before := readFile(t, blocker)
				if plan.ID != 0 || !slices.ContainsFunc(plan.Impact.Skipped, func(s p.Skip) bool { return s.Path == blocker }) {
					t.Fatalf("没有指出须移走的文件 %s：%+v", blocker, plan.Impact.Skipped)
				}
				if !bytes.Equal(raw, batch1RegistryBytes(t, f.loc)) || !bytes.Equal(before, readFile(t, blocker)) ||
					!bytes.Equal(oldMarker, readFile(t, marker)) || !bytes.Equal(newBody, readFile(t, body)) {
					t.Fatal("拒绝补完后仍写入")
				}
				if err := os.Remove(blocker); err != nil {
					t.Fatal(err)
				}
				plan = planScopedIndex(t, reopened, []p.Selection{item}, 1)
			}
			if plan.ID == 0 {
				t.Fatalf("重开无法补完：%+v", plan.Impact.Skipped)
			}
			if err := reopened.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			if bytes.Equal(oldMarker, readFile(t, marker)) || !bytes.Equal(raw, batch1RegistryBytes(t, f.loc)) ||
				!bytes.Equal(table, readFile(t, f.table)) || !bytes.Equal(newBody, readFile(t, body)) {
				t.Fatal("补完缺失或改写未选内容")
			}
			if orphan != "" {
				info, err := os.Lstat(orphan)
				if err != nil || !info.Mode().IsRegular() || !bytes.Equal(newBody, readFile(t, orphan)) || !strings.HasPrefix(filepath.Base(orphan), ".kitmesh-") ||
					strings.HasSuffix(orphan, ".md") {
					t.Fatal("残留形态或字节变化")
				}
				reopened.Rescan()
				reopened.InspectSurface(p.SurfaceScope{Host: p.Antigravity})
				for _, c := range reopened.Model().Catalog.Installations {
					if c.AsFound == orphan {
						t.Fatal("残留被发现为技能")
					}
				}
				for _, s := range reopened.Model().Catalog.Skills {
					if string(s.Dir) == orphan {
						t.Fatal("残留进入来源列表")
					}
				}
				for _, issue := range reopened.Model().Inspection.Report.Issues {
					if issue.Path == orphan {
						t.Fatal(issue)
					}
				}
				other := f.choose(t, p.Antigravity, p.ManualOnly, p.Direct)[:1]
				otherPlan := planScopedIndex(t, reopened, other, 1)
				if err := reopened.ConfirmExposurePlan(otherPlan.ID); err != nil {
					t.Fatal(err)
				}
				if !bytes.Equal(newBody, readFile(t, orphan)) {
					t.Fatal("其他技能改档处理了暂存残留")
				}
			}
		})
	}
}

func TestS6PublicationKeepsManualIsolationAndFillsMissingResource(t *testing.T) {
	f := newScopedIndexFixture(t)
	item := f.choose(t, p.Codex, p.Disabled, p.ManualOnly)[1]
	entry := filepath.Join(filepath.Dir(filepath.Dir(f.table)), "two")
	policy := filepath.Join(entry, "agents", "openai.yaml")
	body := filepath.Join(entry, "SKILL.md")
	marker := filepath.Join(entry, ".kitmesh-managed.json")
	oldPolicy, oldBody, oldMarker := readFile(t, policy), readFile(t, body), readFile(t, marker)
	markerInfo, err := os.Stat(marker)
	if err != nil {
		t.Fatal(err)
	}
	policyInfo, err := os.Stat(policy)
	if err != nil {
		t.Fatal(err)
	}
	resource := filepath.Join(string(item.Original.Path), "new-resource.txt")
	testkit.Write(t, resource, "原件附带资源")
	plan := planScopedIndex(t, f.app, []p.Selection{item}, 1)
	link := filepath.Join(entry, filepath.Base(resource))
	chmodPath(t, entry, 0500)
	err = f.app.ConfirmExposurePlan(plan.ID)
	chmodPath(t, entry, 0755)
	if err == nil || !strings.Contains(err.Error(), link) {
		t.Fatalf("资源发布失败未报告：%v", err)
	}
	for _, a := range []*app.App{f.app, app.Open(f.loc)} {
		exposureClaim(t, a, item, p.ManualOnly)
		if !bytes.Equal(oldPolicy, readFile(t, policy)) || !bytes.Equal(oldBody, readFile(t, body)) {
			t.Fatal("仅手动发布中断破坏了既有隔离")
		}
	}
	reopened := app.Open(f.loc)
	plan = planScopedIndex(t, reopened, []p.Selection{item}, 1)
	if err := reopened.ConfirmExposurePlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	got, err := os.Readlink(link)
	if err != nil || got != resource {
		t.Fatalf("未补齐计划新增的链接：%s %v", got, err)
	}
	if after, err := os.Stat(policy); err != nil || !os.SameFile(policyInfo, after) || !bytes.Equal(oldPolicy, readFile(t, policy)) {
		t.Fatalf("仅手动补完改动了隔离：%v", err)
	}
	item.Level = p.Indexed
	plan = planScopedIndex(t, reopened, []p.Selection{item}, 1)
	if len(plan.Impact.Targets[0].Work.EntryFiles) != 0 {
		t.Fatal("仅手动改按需无需改写入口")
	}
	if err := reopened.ConfirmExposurePlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	if after, err := os.Stat(marker); err != nil || !os.SameFile(markerInfo, after) ||
		!bytes.Equal(oldMarker, readFile(t, marker)) || !bytes.Equal(oldBody, readFile(t, body)) ||
		!bytes.Equal(oldPolicy, readFile(t, policy)) {
		t.Fatalf("按需和仅手动应共用同一物理档位：%v", err)
	}
}

func refusesExposurePath(plan *app.ExposureConfirm, path string) bool {
	return slices.ContainsFunc(plan.Impact.Skipped, func(s p.Skip) bool {
		return s.Path == path && !s.Unchanged && s.Reason != ""
	})
}

func TestS6CommittedMarkerPreservesUserPolicy(t *testing.T) {
	for _, mode := range []string{"单项", "混合"} {
		t.Run(mode, func(t *testing.T) {
			l, a, skill, original, table := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.Direct)
			var other p.Selection
			if mode == "混合" {
				var two p.Skill
				var q p.Original
				a, two, q = batch1InstallPersonal(t, l, "two", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
				other = batch2Selection(t, a, two.ID, q.Path, p.Codex, p.Indexed)
			}
			item := batch2Selection(t, a, skill.ID, original.Path, p.Antigravity, p.Direct)
			dir := filepath.Join(filepath.Dir(filepath.Dir(table)), "one")
			policy := filepath.Join(dir, "agents", "openai.yaml")
			testkit.Write(t, policy, "policy:\n  allow_implicit_invocation: false\n")
			before := readFile(t, policy)
			marker := filepath.Join(dir, ".kitmesh-managed.json")
			markerBefore := readFile(t, marker)
			items := []p.Selection{item}
			if mode == "混合" {
				items = append(items, other)
			}
			plan := a.PreviewExposurePlan("S6", items)
			if !refusesExposurePath(plan, policy) || (plan.ID != 0) != (mode == "混合") {
				t.Errorf("已完成的标记不能授权撤策略：%+v", plan.Impact.Skipped)
			}
			if plan.ID != 0 {
				if err := a.ConfirmExposurePlan(plan.ID); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := os.ReadFile(policy); err != nil || !bytes.Equal(got, before) || !bytes.Equal(markerBefore, readFile(t, marker)) {
				t.Fatalf("用户策略或归属标记被改写：%s %v", got, err)
			}
		})
	}
}

func TestS6ConfirmationBindsAgentsPhysicalDirectory(t *testing.T) {
	for _, tc := range []struct {
		name     string
		from, to p.ExposureLevel
	}{
		{"仅手动改常驻", p.ManualOnly, p.Direct},
		{"按需改常驻", p.Indexed, p.Direct},
		{"预览后外部新建", p.Direct, p.ManualOnly},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, a, skill, original, _ := indexModeFixture(t, p.StaticIndex, p.Antigravity, tc.from)
			item := batch2Selection(t, a, skill.ID, original.Path, p.Antigravity, tc.to)
			plan := planScopedIndex(t, a, []p.Selection{item}, 1)
			dir := plan.Impact.Targets[0].Path
			agents := filepath.Join(dir, "agents")
			policy := filepath.Join(agents, "openai.yaml")
			reg := batch1RegistryBytes(t, l)
			body := readFile(t, filepath.Join(dir, "SKILL.md"))
			if tc.from == p.Direct {
				if err := os.Mkdir(agents, 0755); err != nil {
					t.Fatal(err)
				}
			} else {
				content := readFile(t, policy)
				if err := os.Rename(agents, agents+".other"); err != nil {
					t.Fatal(err)
				}
				testkit.Write(t, policy, string(content))
			}
			e := a.ConfirmExposurePlan(plan.ID)
			if e == nil || !bytes.Equal(reg, batch1RegistryBytes(t, l)) || !bytes.Equal(body, readFile(t, filepath.Join(dir, "SKILL.md"))) {
				t.Errorf("agents 变化后仍执行旧确认：%v", e)
			}
			if _, err := os.Stat(policy); (tc.from != p.Direct) != (err == nil) {
				t.Fatalf("外部目录中的策略被更改：%v", err)
			}
		})
	}
}

func TestS6RepairRefusesForeignFilesInManagedEntry(t *testing.T) {
	for _, first := range []bool{false, true} {
		name := "原有入口缺策略"
		if first {
			name = "刚发布入口缺正文"
		}
		t.Run(name, func(t *testing.T) {
			level := p.Indexed
			if first {
				level = p.Direct
			}
			l, a, skill, original, table := indexModeFixture(t, p.StaticIndex, p.Antigravity, level)
			host := p.Antigravity
			if first {
				host = p.Codex
				testkit.Write(t, filepath.Join(string(original.Path), "agents", "resource"), "原件附带资源")
			}
			item := batch2Selection(t, a, skill.ID, original.Path, host, p.ManualOnly)
			dir := filepath.Join(filepath.Dir(filepath.Dir(table)), "one")
			missing := filepath.Join(dir, "agents", "openai.yaml")
			if first {
				plan := planScopedIndex(t, a, []p.Selection{item}, 1)
				if err := a.ConfirmExposurePlan(plan.ID); err != nil {
					t.Fatal(err)
				}
				dir = plan.Impact.Targets[0].Path
				missing = filepath.Join(dir, "SKILL.md")
			}
			if err := os.Remove(missing); err != nil {
				t.Fatal(err)
			}
			foreign := filepath.Join(dir, "private.txt")
			testkit.Write(t, foreign, "用户文件")
			a = app.Open(l)
			raw := batch1RegistryBytes(t, l)
			plan := a.PreviewExposurePlan("S6", []p.Selection{item})
			if plan.ID != 0 || !refusesExposurePath(plan, foreign) {
				t.Errorf("应拒绝并指出外部文件：%+v", plan.Impact.Skipped)
			}
			if plan.ID != 0 {
				_ = a.ConfirmExposurePlan(plan.ID)
			}
			if _, err := os.Stat(missing); !os.IsNotExist(err) || !bytes.Equal(raw, batch1RegistryBytes(t, l)) || string(readFile(t, foreign)) != "用户文件" {
				t.Fatalf("拒绝时发生写入：%v", err)
			}
		})
	}
}

func TestS6UsesFullPathsForManagedMarkerAndTemp(t *testing.T) {
	for _, name := range []string{".kitmesh-managed.json", "resource.kitmesh-new"} {
		t.Run(name, func(t *testing.T) {
			l, a, skill, original, _ := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.Direct)
			source := filepath.Join(string(original.Path), "agents", name)
			testkit.Write(t, source, "用户提供的资源")
			item := batch2Selection(t, a, skill.ID, original.Path, p.Codex, p.ManualOnly)
			plan := planScopedIndex(t, a, []p.Selection{item}, 1)
			dir := plan.Impact.Targets[0].Path
			if err := a.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(dir, ".kitmesh-managed.json")
			if info, err := os.Lstat(marker); err != nil || !info.Mode().IsRegular() {
				t.Fatalf("根标记未发布：%v", err)
			}
			if link, err := os.Readlink(filepath.Join(dir, "agents", name)); err != nil || link != source {
				t.Fatalf("嵌套资源未保留：%s %v", link, err)
			}
			if err := os.Remove(filepath.Join(dir, "SKILL.md")); err != nil {
				t.Fatal(err)
			}
			reopened := app.Open(l)
			retry := planScopedIndex(t, reopened, []p.Selection{item}, 1)
			if err := reopened.ConfirmExposurePlan(retry.ID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestS6RefusesUnrecognizedBodyDigest(t *testing.T) {
	for _, digest := range []string{"", "其他版本"} {
		name := "未知"
		if digest == "" {
			name = "缺少"
		}
		t.Run(name, func(t *testing.T) {
			l, a, skill, original, table := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.Direct)
			dir := filepath.Join(filepath.Dir(filepath.Dir(table)), "one")
			marker := filepath.Join(dir, ".kitmesh-managed.json")
			var fields map[string]any
			if err := json.Unmarshal(readFile(t, marker), &fields); err != nil {
				t.Fatal(err)
			}
			fields["generatedBodySHA256"] = digest
			data, err := json.Marshal(fields)
			if err != nil {
				t.Fatal(err)
			}
			testkit.Write(t, marker, string(data))
			raw := batch1RegistryBytes(t, l)
			item := batch2Selection(t, a, skill.ID, original.Path, p.Antigravity, p.Direct)
			plan := a.PreviewExposurePlan("S6", []p.Selection{item})
			if plan.ID != 0 || !refusesExposurePath(plan, marker) ||
				!bytes.Equal(data, readFile(t, marker)) || !bytes.Equal(raw, batch1RegistryBytes(t, l)) {
				t.Fatalf("应拒绝无法识别的摘要并保留盘面：%+v", plan.Impact)
			}
		})
	}
}

func TestS6EmptyFirstPublicationOffersManualRecovery(t *testing.T) {
	l, a, skill, original, table := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.ManualOnly)
	item := batch2Selection(t, a, skill.ID, original.Path, p.Antigravity, p.ManualOnly)
	dir := filepath.Join(filepath.Dir(filepath.Dir(table)), "one")
	body := filepath.Join(dir, "SKILL.md")
	marker := filepath.Join(dir, ".kitmesh-managed.json")
	originalBody := filepath.Join(string(original.Path), "SKILL.md")
	before := readFile(t, originalBody)
	for _, path := range []string{body, marker, filepath.Join(dir, "agents", "openai.yaml"), filepath.Join(dir, "agents")} {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	a = app.Open(l)
	raw := batch1RegistryBytes(t, l)
	plan := a.PreviewExposurePlan("S6", []p.Selection{item})
	if plan.ID != 0 || !slices.ContainsFunc(plan.Impact.Skipped, func(skip p.Skip) bool {
		return skip.Path == marker && strings.Contains(skip.Reason, dir) &&
			strings.Contains(skip.Reason, "所有 AI 的技能目录之外") && strings.Contains(skip.Reason, "保留") &&
			strings.Contains(skip.Reason, "重新扫描") && strings.Contains(skip.Reason, "再次选择目标档位")
	}) {
		t.Errorf("空入口没有可执行的恢复提示：%+v", plan.Impact.Skipped)
	}
	for _, action := range []app.ExitAction{app.ExitStopHost, app.ExitRelease} {
		plan := a.PreviewExit("S6", skill.ID, action, item.Host)
		if plan.ID == 0 || plan.Err != nil || !slices.ContainsFunc(plan.Impact.Targets, func(target p.InstallTarget) bool {
			return target.Path == dir && slices.Equal(target.Work.EntryFiles, []string{dir})
		}) {
			t.Fatalf("退出应只披露待撤空目录：%+v", plan)
		}
	}
	if names, err := os.ReadDir(dir); err != nil || len(names) != 0 || !bytes.Equal(raw, batch1RegistryBytes(t, l)) {
		t.Fatalf("预览后空目录或登记有变化：%v %v", names, err)
	}
	moved := filepath.Join(l.Home, "held")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	a = app.Open(l)
	retry := planScopedIndex(t, a, []p.Selection{item}, 1)
	if err := a.ConfirmExposurePlan(retry.ID); err != nil {
		t.Fatal(err)
	}
	if names, err := os.ReadDir(moved); err != nil || len(names) != 0 ||
		!bytes.Equal(before, readFile(t, originalBody)) || len(readFile(t, body)) == 0 {
		t.Fatalf("移走空入口并重选后实物不符：%v %v", names, err)
	}
}

func TestS6MovedEntryRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, change string
		mode         p.IndexMode
		from, to     p.ExposureLevel
		last         bool
	}{
		{"原件正文更新", "原件", p.StaticIndex, p.Indexed, p.ManualOnly, false},
		{"静态表末行缺摘要", "摘要", p.StaticIndex, p.Indexed, p.Direct, true},
		{"CLI 表缺摘要", "摘要", p.CLIIndex, p.Indexed, p.Direct, false},
		{"CLI 表末行原件更新", "原件", p.CLIIndex, p.Indexed, p.ManualOnly, true},
		{"手改已登记正文", "正文", p.StaticIndex, p.ManualOnly, p.ManualOnly, false},
		{"手改旧档策略", "策略", p.StaticIndex, p.ManualOnly, p.Direct, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, a, one, original, table := indexModeFixture(t, tc.mode, p.Antigravity, tc.from)
			var retained, other []byte
			otherTable := filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index", "catalog.tsv")
			if !tc.last {
				a, _, _ = batch1InstallPersonal(t, l, "two", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed, p.Codex: p.Indexed})
				retained = recoveryRow(t, table, "two")
				other = readFile(t, otherTable)
			}
			dir := filepath.Join(filepath.Dir(filepath.Dir(table)), "one")
			body, marker, policy := filepath.Join(dir, "SKILL.md"), filepath.Join(dir, ".kitmesh-managed.json"), filepath.Join(dir, "agents", "openai.yaml")
			source := filepath.Join(string(original.Path), "SKILL.md")
			path := marker
			switch tc.change {
			case "原件":
				testkit.Write(t, source, string(readFile(t, source))+"\n更新原件正文\n")
			case "摘要":
				testkit.Write(t, marker, strings.Replace(string(readFile(t, marker)), "generatedBodySHA256", "ignored", 1))
			case "正文":
				path = body
				testkit.Write(t, body, "用户正文")
			case "策略":
				path = policy
				testkit.Write(t, policy, "用户策略")
			}
			files := map[string][]byte{}
			for _, file := range []string{body, marker, policy} {
				rel, err := filepath.Rel(dir, file)
				if err != nil {
					t.Fatal(err)
				}
				files[rel] = readFile(t, file)
			}
			before := readFile(t, table)
			raw := batch1RegistryBytes(t, l)
			a.Rescan()
			item := batch2Selection(t, a, one.ID, original.Path, p.Antigravity, tc.to)
			plan := a.PreviewExposurePlan("S6", []p.Selection{item})
			if plan.ID != 0 || !slices.ContainsFunc(plan.Impact.Skipped, func(skip p.Skip) bool {
				return skip.Path == path && strings.Contains(skip.Reason, dir) &&
					strings.Contains(skip.Reason, "所有 AI 的技能目录之外") && strings.Contains(skip.Reason, "重新扫描")
			}) || !bytes.Equal(before, readFile(t, table)) || !bytes.Equal(raw, batch1RegistryBytes(t, l)) {
				t.Fatalf("拒绝时未给出入口恢复操作或改动了盘面：%+v", plan.Impact.Skipped)
			}
			held := filepath.Join(l.Home, "held")
			if err := os.Rename(dir, held); err != nil {
				t.Fatal(err)
			}
			a.Rescan()
			plan = planScopedIndex(t, a, []p.Selection{item}, 1)
			work := plan.Impact.Targets[0].Work
			if tc.from == p.Indexed && (work.IndexExit == nil || work.IndexExit.Retire != tc.last || !slices.Contains(work.IndexFiles, table)) {
				t.Errorf("预览未披露选中索引行：%+v", work)
			}
			rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
			if tc.last && work.RemoveRulePath != rule {
				t.Errorf("预览未披露末位指引：%+v", work)
			}
			if err := a.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			exposureClaim(t, app.Open(l), item, tc.to)
			rebuilt := readFile(t, body)
			isolated := tc.to != p.Direct
			_, policyErr := os.Stat(policy)
			if strings.Contains(string(rebuilt), "disable-model-invocation: true") != isolated ||
				(isolated && policyErr != nil) || (!isolated && !os.IsNotExist(policyErr)) ||
				(tc.change == "原件" && !bytes.Contains(rebuilt, []byte("更新原件正文"))) {
				t.Fatalf("新入口与目标档位不符：%s %v", rebuilt, policyErr)
			}
			for name, content := range files {
				if !bytes.Equal(content, readFile(t, filepath.Join(held, name))) {
					t.Fatalf("移出的文件被改写：%s", name)
				}
			}
			if tc.last {
				for _, path := range []string{filepath.Dir(table), rule} {
					if _, err := os.Lstat(path); !os.IsNotExist(err) {
						t.Errorf("末位产物仍在 %s：%v", path, err)
					}
				}
			} else if got := readFile(t, table); bytes.Contains(got, []byte(body)) ||
				!bytes.Equal(retained, recoveryRow(t, table, "two")) || !bytes.Equal(other, readFile(t, otherTable)) {
				t.Fatalf("选中或保留的索引行读回不符：%s", got)
			}
		})
	}
}

func recoveryRow(t *testing.T, path, slug string) []byte {
	t.Helper()
	data := readFile(t, path)
	var rows [][]byte
	if filepath.Ext(path) == ".json" {
		var values []json.RawMessage
		if err := json.Unmarshal(data, &values); err != nil {
			t.Fatal(err)
		}
		for _, row := range values {
			rows = append(rows, row)
		}
	} else {
		rows = bytes.SplitAfter(data, []byte("\n"))
	}
	for _, row := range rows {
		if bytes.Contains(row, []byte("/"+slug+"/SKILL.md")) {
			return row
		}
	}
	t.Fatalf("缺少 %s 的索引行：%s", slug, data)
	return nil
}

func TestS6MovedIndexedRowRequiresExactContent(t *testing.T) {
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		t.Run(string(mode), func(t *testing.T) {
			l, a, one, original, table := indexModeFixture(t, mode, p.Antigravity, p.Indexed)
			dir := filepath.Join(filepath.Dir(filepath.Dir(table)), "one")
			held := filepath.Join(l.Home, "held")
			if err := os.Rename(dir, held); err != nil {
				t.Fatal(err)
			}
			a.Rescan()
			item := batch2Selection(t, a, one.ID, original.Path, p.Antigravity, p.Direct)
			raw := batch1RegistryBytes(t, l)
			for _, change := range []string{"入口重现", "行改变", "行不符"} {
				t.Run(change, func(t *testing.T) {
					originalTable := readFile(t, table)
					edited := bytes.Replace(originalTable, []byte("说明 one"), []byte("用户改过"), 1)
					if bytes.Equal(originalTable, edited) {
						t.Fatal("夹具没有改到目标行")
					}
					if change == "行不符" {
						if mode == p.CLIIndex {
							source := filepath.Join(string(original.Path), "SKILL.md")
							testkit.Write(t, source, strings.Replace(string(readFile(t, source)), "说明 one", "更新简介", 1))
							a.Rescan()
						} else {
							testkit.Write(t, table, string(edited))
						}
					}
					plan := planScopedIndex(t, a, []p.Selection{item}, 1)
					if change != "行不符" && plan.Impact.Targets[0].Work.IndexIssue != nil {
						t.Errorf("漂移前应核实所选行：%+v", plan.Impact.Targets[0].Work.IndexIssue)
					}
					switch change {
					case "入口重现":
						if err := os.Rename(held, dir); err != nil {
							t.Fatal(err)
						}
					case "行改变":
						testkit.Write(t, table, string(edited))
					}
					want := readFile(t, table)
					err := a.ConfirmExposurePlan(plan.ID)
					if err == nil || !bytes.Equal(want, readFile(t, table)) || !bytes.Equal(raw, batch1RegistryBytes(t, l)) {
						t.Errorf("拒绝时发生写入：%v", err)
					}
					switch change {
					case "入口重现":
						if err := os.Rename(dir, held); err != nil {
							t.Fatal(err)
						}
					case "行改变":
						testkit.Write(t, table, string(originalTable))
					case "行不符":
						row := "第 2 行"
						empty := bytes.SplitAfterN(originalTable, []byte("\n"), 2)[0]
						if mode == p.CLIIndex {
							row, empty = "第 1 项", []byte("[]")
						}
						if err == nil || !strings.Contains(err.Error(), table) || !strings.Contains(err.Error(), row) ||
							!strings.Contains(err.Error(), filepath.Join(dir, "SKILL.md")) || !strings.Contains(err.Error(), "删去该行后重新选择") {
							t.Errorf("未定位待手动删除的行：%v", err)
						}
						testkit.Write(t, table, string(empty))
					}
					a.Rescan()
				})
			}
			retry := planScopedIndex(t, a, []p.Selection{item}, 1)
			if err := a.ConfirmExposurePlan(retry.ID); err != nil {
				t.Fatal(err)
			}
			exposureClaim(t, app.Open(l), item, p.Direct)
			if !bytes.Contains(readFile(t, filepath.Join(held, "SKILL.md")), []byte("disable-model-invocation: true")) ||
				bytes.Contains(readFile(t, filepath.Join(dir, "SKILL.md")), []byte("disable-model-invocation: true")) {
				t.Fatal("移出和重建的入口档位不符")
			}
		})
	}
}

func TestS6MovedIndexedRowsCanLeaveTogether(t *testing.T) {
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		for _, scenario := range []string{"双常驻", "混合档位保留第三行", "手动删去未选行"} {
			t.Run(string(mode)+"/"+scenario, func(t *testing.T) {
				l, _, one, o, table := indexModeFixture(t, mode, p.Antigravity, p.Indexed)
				a, two, q := batch1InstallPersonal(t, l, "two", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
				to := p.Direct
				var retained []byte
				if scenario == "混合档位保留第三行" {
					a, _, _ = batch1InstallPersonal(t, l, "three", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
					retained = recoveryRow(t, table, "three")
					to = p.ManualOnly
				}
				items := []p.Selection{
					batch2Selection(t, a, one.ID, o.Path, p.Antigravity, p.Direct),
					batch2Selection(t, a, two.ID, q.Path, p.Antigravity, to),
				}
				root := filepath.Dir(filepath.Dir(table))
				dirs := []string{filepath.Join(root, "one"), filepath.Join(root, "two")}
				for _, dir := range dirs {
					marker := filepath.Join(dir, ".kitmesh-managed.json")
					testkit.Write(t, marker, strings.Replace(string(readFile(t, marker)), "generatedBodySHA256", "ignored", 1))
				}
				a.Rescan()
				refused := a.PreviewExposurePlan("S6", items)
				if refused.ID != 0 || len(refused.Impact.Skipped) != len(items) {
					t.Fatalf("缺失摘要的入口未拒绝：%+v", refused)
				}
				moved := make(map[string][]byte)
				for i, dir := range dirs {
					if !strings.Contains(refused.Impact.Skipped[i].Reason, "所有 AI 的技能目录之外") ||
						!strings.Contains(refused.Impact.Skipped[i].Reason, dir) {
						t.Fatalf("入口缺少恢复提示：%+v", refused.Impact.Skipped)
					}
					held := filepath.Join(l.Home, filepath.Base(dir)+"-held")
					if err := os.Rename(dir, held); err != nil {
						t.Fatal(err)
					}
					for _, name := range []string{"SKILL.md", ".kitmesh-managed.json", "agents/openai.yaml"} {
						path := filepath.Join(held, name)
						moved[path] = readFile(t, path)
					}
				}
				a.Rescan()
				raw, before := batch1RegistryBytes(t, l), readFile(t, table)
				single := planScopedIndex(t, a, items[:1], 1)
				err := a.ConfirmExposurePlan(single.ID)
				if err == nil || !strings.Contains(err.Error(), table) || !strings.Contains(err.Error(), "two") ||
					!strings.Contains(err.Error(), dirs[1]) || !strings.Contains(err.Error(), "选入本批") ||
					!strings.Contains(err.Error(), "删去索引") || !bytes.Equal(raw, batch1RegistryBytes(t, l)) ||
					!bytes.Equal(before, readFile(t, table)) {
					t.Errorf("未选行缺失时应零写并报告两条恢复路径：%v", err)
				}
				if scenario == "手动删去未选行" {
					row := recoveryRow(t, table, "two")
					if mode == p.CLIIndex {
						row = append([]byte(","), row...)
					}
					updated := bytes.Replace(before, row, nil, 1)
					if bytes.Equal(updated, before) {
						t.Fatal("未定位手动删除的行")
					}
					testkit.Write(t, table, string(updated))
					a.Rescan()
					items = items[:1]
				}
				plan := planScopedIndex(t, a, items, len(items))
				for _, target := range plan.Impact.Targets {
					if target.Work.IndexIssue != nil || !slices.Contains(target.Work.IndexFiles, table) {
						t.Errorf("预览未披露本次待撤行：%+v", target.Work)
					}
				}
				if err := a.ConfirmExposurePlan(plan.ID); err != nil {
					t.Fatal(err)
				}
				reopened := app.Open(l)
				for i, item := range items {
					exposureClaim(t, reopened, item, item.Level)
					body := readFile(t, filepath.Join(dirs[i], "SKILL.md"))
					if bytes.Contains(body, []byte("disable-model-invocation: true")) != (item.Level == p.ManualOnly) {
						t.Errorf("入口档位与读回不符：%s", body)
					}
				}
				for path, original := range moved {
					if !bytes.Equal(original, readFile(t, path)) {
						t.Errorf("移出文件被改写：%s", path)
					}
				}
				switch scenario {
				case "双常驻":
					for _, path := range []string{filepath.Dir(table), filepath.Join(l.Home, ".gemini", "GEMINI.md")} {
						if _, err := os.Lstat(path); !os.IsNotExist(err) {
							t.Errorf("末位产物仍在 %s：%v", path, err)
						}
					}
				case "混合档位保留第三行":
					if !bytes.Equal(retained, recoveryRow(t, table, "three")) {
						t.Fatal("第三个技能的索引行变化")
					}
				case "手动删去未选行":
					exposureClaim(t, reopened, p.Selection{ID: two.ID, Host: p.Antigravity}, p.Indexed)
					if bytes.Contains(readFile(t, table), []byte("/one/SKILL.md")) {
						t.Fatal("所选旧行仍在")
					}
				}
			})
		}
	}
}

func TestS6MovedIndexedRowCanLeaveAfterPeerRefusal(t *testing.T) {
	l, _, one, o, table := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.Indexed)
	a, two, q := batch1InstallPersonal(t, l, "two", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
	root := filepath.Dir(filepath.Dir(table))
	if err := os.Rename(filepath.Join(root, "two"), filepath.Join(l.Home, "two-held")); err != nil {
		t.Fatal(err)
	}
	custom := strings.Replace(string(readFile(t, table)), "说明 one", "手改保留项", 1)
	testkit.Write(t, table, custom)
	kept := recoveryRow(t, table, "one")
	a.Rescan()
	items := []p.Selection{
		batch2Selection(t, a, one.ID, o.Path, p.Antigravity, p.Direct),
		batch2Selection(t, a, two.ID, q.Path, p.Antigravity, p.ManualOnly),
	}
	plan := planScopedIndex(t, a, items, 2)
	if plan.Impact.Targets[0].Work.IndexIssue == nil || plan.Impact.Targets[1].Work.IndexIssue != nil {
		t.Fatalf("应逐目标核对旧行：%+v", plan.Impact.Targets)
	}
	if err := a.ConfirmExposurePlan(plan.ID); err == nil || !strings.Contains(err.Error(), "删去该行") {
		t.Errorf("未报告第一项拒绝：%v", err)
	}
	reopened := app.Open(l)
	exposureClaim(t, reopened, items[0], p.Indexed)
	exposureClaim(t, reopened, items[1], p.ManualOnly)
	if got := readFile(t, table); !bytes.Equal(kept, recoveryRow(t, table, "one")) || bytes.Contains(got, []byte("/two/SKILL.md")) {
		t.Fatalf("第一项失败影响了两项索引结果：%s", got)
	}
}

func TestS6MovedIndexedRowsDoNotShareHostAuthorization(t *testing.T) {
	l, _, one, o, table := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.Indexed)
	a, two, q := batch1InstallPersonal(t, l, "two", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	oneDir := filepath.Join(filepath.Dir(filepath.Dir(table)), "one")
	twoDir := filepath.Join(l.Home, ".codex", "skills", "two")
	other := filepath.Join(filepath.Dir(twoDir), "kitmesh-skill-index", "catalog.tsv")
	foreign := recoveryRow(t, other, "two")
	testkit.Write(t, table, string(append(readFile(t, table), foreign...)))
	for _, dir := range []string{oneDir, twoDir} {
		if err := os.Rename(dir, filepath.Join(l.Home, filepath.Base(dir)+"-held")); err != nil {
			t.Fatal(err)
		}
	}
	a.Rescan()
	items := []p.Selection{
		batch2Selection(t, a, one.ID, o.Path, p.Antigravity, p.Direct),
		batch2Selection(t, a, two.ID, q.Path, p.Codex, p.ManualOnly),
	}
	before := readFile(t, table)
	plan := planScopedIndex(t, a, items, 2)
	first, second := plan.Impact.Targets[0].Work, plan.Impact.Targets[1].Work
	if first.IndexIssue == nil || first.IndexIssue.Path != filepath.Join(twoDir, "SKILL.md") ||
		len(first.IndexFiles) != 0 || second.IndexIssue != nil || !slices.Contains(second.IndexFiles, other) {
		t.Errorf("预览未区分两个宿主的行归属：%+v %+v", first, second)
	}
	if err := a.ConfirmExposurePlan(plan.ID); err == nil || !strings.Contains(err.Error(), filepath.Join(twoDir, "SKILL.md")) {
		t.Errorf("未报告 Antigravity 表中的外来行：%v", err)
	}
	reopened := app.Open(l)
	exposureClaim(t, reopened, items[0], p.Indexed)
	exposureClaim(t, reopened, items[1], p.ManualOnly)
	if !bytes.Equal(before, readFile(t, table)) {
		t.Fatal("外来行导致 Antigravity 索引被改写")
	}
	if _, err := os.Lstat(oneDir); !os.IsNotExist(err) {
		t.Fatalf("被拒的 Antigravity 入口被重建：%v", err)
	}
	if _, err := os.Stat(filepath.Join(twoDir, "SKILL.md")); err != nil {
		t.Fatalf("Codex 入口未读回：%v", err)
	}
}
