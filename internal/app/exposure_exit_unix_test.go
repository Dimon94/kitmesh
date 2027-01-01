//go:build !windows

package app_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func exitItem(t *testing.T, items []app.ExitItem, status app.ExitStatus, host p.Host, path string) {
	t.Helper()
	if !slices.ContainsFunc(items, func(i app.ExitItem) bool {
		return i.Status == status && i.Host == host && i.Path == path
	}) {
		t.Fatalf("缺少 %s %s %s：%+v", status, host, path, items)
	}
}

func TestBatch3S7ExitConfirmation(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi", "antigravity")
	_, _, _ = batch1InstallPersonal(t, l, "other", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
	a, sk, orig := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{
		p.Codex: p.Direct, p.Pi: p.ManualOnly, p.Antigravity: p.Indexed,
	})
	shared := filepath.Join(l.Home, ".agents", "skills", "alpha")
	if err := os.MkdirAll(filepath.Dir(shared), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(string(orig.Path), shared); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	regPath := filepath.Join(support(l), "registry.json")
	entry := filepath.Join(l.Home, ".codex", "skills", "alpha")
	rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
	ruleBytes := readFile(t, rule)
	for _, action := range []app.ExitAction{app.ExitStopHost, app.ExitStopAll, app.ExitRelease} {
		host := p.Host("")
		if action == app.ExitStopHost {
			host = p.Codex
		}
		preview := a.PreviewExit("alpha", sk.ID, action, host)
		if preview.Err != nil || preview.ID == 0 {
			t.Fatalf("退出预览失败：%+v", preview)
		}
		for _, reader := range []p.Host{p.Codex, p.Pi, p.Antigravity} {
			exitItem(t, preview.Exit.Items, app.ExitPreserved, reader, shared)
		}
		before := readFile(t, regPath)
		a.CancelPreview()
		if err := a.ConfirmExposurePlan(preview.ID); err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(before, readFile(t, regPath)) {
			t.Fatal("取消后登记变化")
		}
		readFile(t, filepath.Join(entry, "SKILL.md"))
	}
	confirm := func(action app.ExitAction, host p.Host) *app.ExitReport {
		t.Helper()
		preview := a.PreviewExit("alpha", sk.ID, action, host)
		if preview.Err != nil || preview.ID == 0 {
			t.Fatalf("退出预览失败：%+v", preview)
		}
		if err := a.ConfirmExposurePlan(preview.ID); err != nil {
			t.Fatal(err)
		}
		report := a.Model().ExposureReport.Exit
		if report == nil || report.Stage != app.ExitComplete {
			t.Fatalf("退出未核实：%+v", report)
		}
		after := readFile(t, regPath)
		if err := a.ConfirmExposurePlan(preview.ID); err != nil || !bytes.Equal(after, readFile(t, regPath)) {
			t.Fatal("重复确认触发写入")
		}
		return report
	}
	single := confirm(app.ExitStopHost, p.Codex)
	exitItem(t, single.Items, app.ExitRemoved, p.Codex, entry)
	if !slices.ContainsFunc(a.Model().Records.Claims, func(c p.Claim) bool {
		return c.ID == sk.ID && c.Host == p.Pi && c.Level == p.ManualOnly
	}) {
		t.Fatal("单停改动未选宿主")
	}
	confirm(app.ExitStopAll, "")
	reopened := app.Open(l)
	if !slices.ContainsFunc(reopened.Model().Records.Managed, func(m p.ManagedSkill) bool { return m.ID == sk.ID }) ||
		slices.ContainsFunc(reopened.Model().Records.Claims, func(c p.Claim) bool { return c.ID == sk.ID && c.Level != p.Disabled }) {
		t.Fatal("全停未保留管理或未停用全部主张")
	}
	confirm(app.ExitRelease, "")
	reopened = app.Open(l)
	if slices.ContainsFunc(reopened.Model().Records.Managed, func(m p.ManagedSkill) bool { return m.ID == sk.ID }) ||
		slices.ContainsFunc(reopened.Model().Records.Claims, func(c p.Claim) bool { return c.ID == sk.ID }) {
		t.Fatal("解除后仍在管理")
	}
	if !bytes.Equal(ruleBytes, readFile(t, rule)) {
		t.Fatal("其他消费者的规则变化")
	}
	readFile(t, filepath.Join(string(orig.Path), "SKILL.md"))
	if got, err := os.Readlink(shared); err != nil || got != string(orig.Path) {
		t.Fatalf("共享入口变化：%q %v", got, err)
	}
	var row p.RowID
	for _, s := range reopened.Model().Catalog.Skills {
		if s.ID == sk.ID {
			row = s.RowID
			break
		}
	}
	if c := reopened.PreviewTakeover("alpha", row); c.Err != nil || len(c.Candidates) == 0 {
		t.Fatalf("独立发现无法重新接管：%+v", c)
	}
}

func TestBatch3S8LostOnlyRegistry(t *testing.T) {
	for _, kind := range []string{"clean", "other-rows", "empty", "enabled", "anchor", "missing-local-anchor", "project-only", "entry", "catalog", "cli", "rule", "handoff-absent", "handoff-dangling", "grant", "gap", "unreadable", "late"} {
		t.Run(kind, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "antigravity")
			a, sk, orig := batch1InstallPersonal(t, l, "ghost", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			if kind != "enabled" {
				c := a.PreviewExposurePlan("ghost", []p.Selection{batch2Selection(t, a, sk.ID, orig.Path, p.Codex, p.Disabled)})
				if err := a.ConfirmExposurePlan(c.ID); err != nil || c.ID == 0 {
					t.Fatalf("停用失败：%v %+v", err, c)
				}
			}
			mustRemove := func(path string) {
				t.Helper()
				if err := os.RemoveAll(path); err != nil {
					t.Fatal(err)
				}
			}
			mustRemove(string(orig.Path))
			regPath := filepath.Join(support(l), "registry.json")
			root := filepath.Join(l.Home, ".codex", "skills")
			table := filepath.Join(root, "kitmesh-skill-index", "catalog.tsv")
			old := filepath.Join(l.Home, ".agents", "skills", "ghost")
			watched := map[string][]byte{}
			write := func(path, value string) { t.Helper(); testkit.Write(t, path, value); watched[path] = []byte(value) }
			switch kind {
			case "other-rows":
				other := filepath.Join(root, "other", "SKILL.md")
				write(table, "name\tdescription\tskill_md_path\nother\tx\t"+other+"\n")
				write(filepath.Join(filepath.Dir(table), "index.json"), fmt.Sprintf(`[{"name":"other","description":"x","skill_md_path":%q}]`, other))
			case "unreadable":
				if os.Geteuid() == 0 {
					t.Skip("root 忽略读取权限")
				}
				if err := os.Chmod(root, 0); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Chmod(root, 0755) })
			case "empty":
				raw := string(readFile(t, regPath))
				i := strings.Index(raw, `"visibilityClaims":[`) + len(`"visibilityClaims":[`)
				j := i + strings.Index(raw[i:], "]")
				write(regPath, raw[:i]+raw[j:])
			case "anchor":
				raw := string(readFile(t, regPath))
				i := strings.Index(raw, `"projectScanRoots":[`) + len(`"projectScanRoots":[`)
				path := filepath.Join(string(orig.Path), "second")
				write(regPath, raw[:i]+fmt.Sprintf(`{"canonicalPath":%q,"asFoundPath":%q},`, path, path)+raw[i:])
			case "missing-local-anchor":
				var raw struct {
					Roots []map[string]json.RawMessage `json:"projectScanRoots"`
				}
				var fields map[string]json.RawMessage
				if err := json.Unmarshal(readFile(t, regPath), &fields); err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(fields["projectScanRoots"], &raw.Roots); err != nil {
					t.Fatal(err)
				}
				delete(raw.Roots[0], "localSkillDirectory")
				fields["projectScanRoots"], _ = json.Marshal(raw.Roots)
				data, _ := json.Marshal(fields)
				write(regPath, string(data))
			case "project-only":
				raw := string(readFile(t, regPath))
				i := strings.Index(raw, `"projectScanRoots":[`) + len(`"projectScanRoots":[`)
				j := i + strings.Index(raw[i:], "]")
				project := filepath.Join(string(orig.Path), "project")
				write(regPath, raw[:i]+fmt.Sprintf(`{"canonicalPath":%q,"asFoundPath":%q}`, project, project)+raw[j:])
			case "entry":
				write(filepath.Join(root, "ghost", "SKILL.md"), skill("ghost"))
			case "catalog":
				write(table, "name\tdescription\tskill_md_path\nghost\tx\t"+filepath.Join(string(orig.Path), "SKILL.md")+"\n")
			case "cli":
				write(filepath.Join(filepath.Dir(table), "index.json"), fmt.Sprintf(`[{"name":"ghost","description":"x","skill_md_path":%q}]`, filepath.Join(root, "ghost", "SKILL.md")))
			case "rule":
				write(filepath.Join(l.Home, ".gemini", "GEMINI.md"), "<!-- kitmesh:skill-discovery:start -->\n未知规则段\n")
			case "handoff-absent", "handoff-dangling":
				raw := string(readFile(t, regPath))
				testkit.Write(t, regPath, strings.Replace(raw, `"directorySlug":"ghost"`, fmt.Sprintf(`"directorySlug":"ghost","externalHandoff":{"host":"codex","entryPath":%q,"distributor":"magpie","entryID":"ghost","stoppedAt":"2026-09-01T01:02:03Z"}`, old), 1))
				if kind == "handoff-dangling" {
					if err := os.MkdirAll(filepath.Dir(old), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(string(orig.Path), old); err != nil {
						t.Fatal(err)
					}
				}
			case "grant":
				raw := string(readFile(t, regPath))
				write(regPath, strings.Replace(raw, `"directorySlug":"ghost"`, fmt.Sprintf(`"directorySlug":"ghost","confirmedSharedLinks":[{"path":%q,"device":1,"inode":1,"creationSeconds":1,"creationNanoseconds":0}]`, filepath.Join(l.Home, ".agents", "skills", "ghost")), 1))
			case "gap":
				write(table, "not a table")
			}
			a = app.Open(l)
			if a.Model().Blocked != nil {
				t.Fatalf("fixture 校验失败：%v", a.Model().Blocked)
			}
			before := readFile(t, regPath)
			c := a.PreviewExit("ghost", sk.ID, app.ExitRelease, "")
			if kind == "clean" || kind == "other-rows" || kind == "handoff-absent" || kind == "late" {
				if c.ID == 0 || c.Err != nil || !c.Exit.RecordOnly {
					t.Fatalf("失联且干净的登记应可仅解除：%+v", c)
				}
				if kind == "late" {
					write(table, "name\tdescription\tskill_md_path\nghost\tx\t"+filepath.Join(root, "ghost", "SKILL.md")+"\n")
				}
				err := a.ConfirmExposurePlan(c.ID)
				if kind != "late" {
					records := app.Open(l).Model().Records
					if err != nil || len(records.Managed) != 0 || len(records.Claims) != 0 ||
						len(records.Originals) != 0 || len(records.ProjectRoots) != 0 {
						t.Fatalf("仅移除登记失败：%v", err)
					}
					for path, data := range watched {
						if !bytes.Equal(data, readFile(t, path)) {
							t.Fatalf("仅移除记录时改动 %s", path)
						}
					}
					return
				}
				if err == nil {
					t.Fatal("确认后出现的索引条目未拦截")
				}
			} else if c.ID != 0 || c.Err == nil {
				t.Fatalf("可确认失联解除 %s：%+v", kind, c)
			}
			if kind == "handoff-dangling" {
				if !slices.ContainsFunc(c.Exit.Items, func(item app.ExitItem) bool {
					return item.Status == app.ExitFailed && item.Kind == app.ExitHandoff && item.Path == old && strings.Contains(item.Reason, "Magpie 交接冲突")
				}) {
					t.Fatalf("断链仍占据交接路径，预览应披露冲突：%+v", c.Exit.Items)
				}
				if target, err := os.Readlink(old); err != nil || target != string(orig.Path) {
					t.Fatalf("冲突旧链变化：%q %v", target, err)
				}
			}
			if kind == "grant" && !strings.Contains(c.Err.Error(), "旧链接移除授权") {
				t.Fatalf("应披露旧链接移除授权：%v", c.Err)
			}
			if !bytes.Equal(before, readFile(t, regPath)) {
				t.Fatal("拒绝时登记变更")
			}
			for path, data := range watched {
				if !bytes.Equal(data, readFile(t, path)) {
					t.Fatalf("拒绝时改动 %s", path)
				}
			}
		})
	}
}

func TestBatch3S9InterruptedExit(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 忽略目录写权限")
	}
	for _, test := range []struct {
		name    string
		phase   app.ExitStage
		partial bool
	}{
		{name: string(app.ExitWithdraw), phase: app.ExitWithdraw},
		{name: "withdraw-partial", phase: app.ExitWithdraw, partial: true},
		{name: string(app.ExitCommit), phase: app.ExitCommit},
	} {
		t.Run(test.name, func(t *testing.T) {
			phase := test.phase
			l := testkit.New(t)
			t.Setenv("HOME", l.Home)
			testkit.SourceHosts(t, l, "claude", "codex", "pi", "antigravity")
			a, sk, orig := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{
				p.Claude: p.Direct, p.Codex: p.Direct, p.Pi: p.ManualOnly, p.Antigravity: p.Direct,
			})
			reg := filepath.Join(support(l), "registry.json")
			raw := string(readFile(t, reg))
			old := filepath.Join(l.Home, ".agents", "skills", "alpha")
			testkit.Write(t, reg, strings.Replace(raw, `"directorySlug":"alpha"`, fmt.Sprintf(`"directorySlug":"alpha","externalHandoff":{"host":"codex","entryPath":%q,"distributor":"magpie","entryID":"alpha","stoppedAt":"2026-09-01T01:02:03Z"}`, old), 1))
			if err := os.MkdirAll(filepath.Dir(old), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(string(orig.Path), old); err != nil {
				t.Fatal(err)
			}
			claude := filepath.Join(l.Home, ".claude", "skills", "alpha")
			codex := filepath.Join(l.Home, ".codex", "skills", "alpha")
			pi := filepath.Join(l.Home, ".pi", "agent", "skills", "alpha")
			ag := filepath.Join(l.Home, ".gemini", "config", "skills", "alpha")
			if err := os.RemoveAll(claude); err != nil {
				t.Fatal(err)
			}
			a = app.Open(l)
			before := readFile(t, reg)
			c := a.PreviewExit("alpha", sk.ID, app.ExitStopAll, "")
			if c.Err != nil || c.ID == 0 {
				t.Fatalf("预览失败：%+v", c)
			}
			var reset func()
			switch phase {
			case app.ExitWithdraw:
				if test.partial {
					reset = lockExitSkillBody(t, pi)
					break
				}
				if err := os.Chmod(pi, 0500); err != nil {
					t.Fatalf("%v；预览：%+v", err, c.Exit.Items)
				}
				reset = func() {
					if err := os.Chmod(pi, 0755); err != nil && !os.IsNotExist(err) {
						t.Fatal(err)
					}
				}
			case app.ExitCommit:
				if err := os.Chmod(support(l), 0500); err != nil {
					t.Fatal(err)
				}
				reset = func() {
					if err := os.Chmod(support(l), 0700); err != nil {
						t.Fatal(err)
					}
				}
			}
			defer reset()
			if err := a.ConfirmExposurePlan(c.ID); err == nil {
				t.Fatal("中断报成功")
			}
			reset()
			report := a.Model().ExposureReport.Exit
			if report == nil || report.Stage != phase || !report.MayRecreate || report.RemovalAuthorizationMayPersist {
				t.Fatalf("中断阶段或风险有误：%+v", report)
			}
			exitItem(t, report.Items, app.ExitMissing, p.Claude, claude)
			exitItem(t, report.Items, app.ExitPreserved, p.Codex, old)
			exitItem(t, report.Items, app.ExitPreserved, p.Pi, old)
			if phase == app.ExitWithdraw {
				if test.partial {
					exitItem(t, report.Items, app.ExitRemoved, p.Codex, codex)
				} else {
					exitItem(t, report.Items, app.ExitNotRun, p.Codex, codex)
				}
				exitItem(t, report.Items, app.ExitFailed, p.Pi, pi)
				exitItem(t, report.Items, app.ExitNotRun, p.Antigravity, ag)
			} else {
				exitItem(t, report.Items, app.ExitRemoved, p.Codex, codex)
				exitItem(t, report.Items, app.ExitFailed, "", reg)
				exitItem(t, report.Items, app.ExitRemoved, p.Pi, pi)
			}
			if !bytes.Equal(before, readFile(t, reg)) {
				t.Fatal("中断后登记变化")
			}
			watched := snapshotStopFiles(t, reg, filepath.Join(old, "SKILL.md"))
			if phase == app.ExitWithdraw {
				for _, dir := range []string{pi, ag} {
					body := filepath.Join(dir, "SKILL.md")
					watched[body] = readFile(t, body)
				}
				if !test.partial {
					body := filepath.Join(codex, "SKILL.md")
					watched[body] = readFile(t, body)
				}
			}
			a.RecheckExposure()
			if test.partial {
				assertExitPathMissing(t, codex)
			}
			m := a.Model()
			if r := m.ExposureReport; !r.Rechecked || len(r.RecheckSummary) == 0 || m.ExposurePreview != nil {
				t.Fatalf("重查未只读刷新：%+v", m)
			}
			if phase == app.ExitWithdraw {
				summary := strings.Join(m.ExposureReport.RecheckSummary, " ")
				if !strings.Contains(summary, "停用未完成，本次没有改动登记。请查看下方列出的位置，再重新选择。") || !strings.Contains(summary, pi) || strings.Contains(summary, "请检查登记") {
					t.Error(summary)
				}
			}
			assertStopFiles(t, watched)
			if err := a.ConfirmExposurePlan(c.ID); err != nil || !bytes.Equal(before, readFile(t, reg)) {
				t.Fatal("旧确认重放")
			}
			next := a.PreviewExit("alpha", sk.ID, app.ExitStopAll, "")
			if next.ID == 0 || next.ID == c.ID {
				t.Fatalf("未核发新选择：%+v", next)
			}
			if err := a.ConfirmExposurePlan(next.ID); err != nil || a.Model().ExposureReport.Exit.Stage != app.ExitComplete {
				t.Fatalf("新选择恢复失败：%v %+v", err, a.Model().ExposureReport)
			}
		})
	}
}

func TestBatch3S9ReadbackBoundary(t *testing.T) {
	l := testkit.New(t)
	repo := filepath.Join(l.Home, "tracked")
	testkit.Write(t, filepath.Join(repo, "SKILL.md"), skill("alpha"))
	testkit.Repository(t, repo, "https://github.com/demo/readback.git")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	sourceHostsWithGit(t, l, "codex", "pi")
	a := app.Open(l)
	link := filepath.Join(l.Home, ".claude", "skills", "alpha")
	if err := os.MkdirAll(filepath.Dir(link), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(repo, link); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	var row p.RowID
	for _, s := range a.Model().Catalog.Skills {
		if s.Dir == p.CanonicalPath(repo) {
			row = s.RowID
		}
	}
	takeover := a.PreviewTakeover("alpha", row)
	if takeover.Err != nil || len(takeover.Candidates) != 1 {
		t.Fatalf("原件预览失败：%+v", takeover)
	}
	approved := a.SelectTakeover(takeover.Candidates[0].Original.Path, map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.ManualOnly})
	if approved.ID == 0 {
		t.Fatalf("接管确认失败：%+v", approved)
	}
	if err := a.ConfirmExposurePlan(approved.ID); err != nil {
		t.Fatal(err)
	}
	id := approved.Candidates[0].ID
	c := a.PreviewExit("alpha", id, app.ExitStopAll, "")
	if c.Err != nil || c.ID == 0 {
		t.Fatalf("退出预览失败：%+v", c)
	}
	reg := filepath.Join(support(l), "registry.json")
	bin := filepath.Join(l.Home, "bin", "git")
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(c.Impact.Targets, func(t p.InstallTarget) bool { return t.Claim.Host == p.Pi })
	if i < 0 {
		t.Fatalf("退出未选择 Pi：%+v", c.Exit)
	}
	path := c.Impact.Targets[i].Path
	marker := filepath.Join(l.Home, "late-readback")
	script := fmt.Sprintf(`#!/bin/sh
if /usr/bin/grep -q '"exposureLevel":"disabled"' %q && [ ! -f %q ]; then
 /bin/mkdir -p %q
 echo 'post-commit occupant' > %q
 /usr/bin/touch %q
fi
exec %q "$@"
`, reg, marker, path, filepath.Join(path, "SKILL.md"), marker, git)
	if err := os.WriteFile(bin, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := a.ConfirmExposurePlan(c.ID); err == nil {
		t.Fatalf("读回发现新入口却报成功：%+v", a.Model().ExposureReport.Exit)
	}
	report := a.Model().ExposureReport.Exit
	if report == nil || report.Stage != app.ExitReadback || report.MayRecreate {
		t.Fatalf("提交后读回阶段或风险有误：%+v", report)
	}
	exitItem(t, report.Items, app.ExitRemoved, p.Pi, path)
	exitItem(t, report.Items, app.ExitFailed, p.Pi, path)
	after := readFile(t, reg)
	if !slices.ContainsFunc(a.Model().Records.Claims, func(c p.Claim) bool { return c.ID == id && c.Host == p.Pi && c.Level == p.Disabled }) {
		t.Fatal("读回失败掩盖已保存的停用")
	}
	a.RecheckExposure()
	if !bytes.Equal(after, readFile(t, reg)) || string(readFile(t, filepath.Join(path, "SKILL.md"))) != "post-commit occupant\n" ||
		!a.Model().ExposureReport.Rechecked || !strings.Contains(strings.Join(a.Model().ExposureReport.RecheckSummary, " "), path) {
		t.Fatal("重查未按实际结果只读核对")
	}
}

func TestExitFailurePreservesAllSharedReaders(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("需要可限制的目录权限")
	}
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi")
	a, sk, orig := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: p.Direct})
	shared := filepath.Join(l.Home, ".agents", "skills", "alpha")
	if err := os.MkdirAll(filepath.Dir(shared), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(string(orig.Path), shared); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	plan := a.PreviewExit("alpha", sk.ID, app.ExitStopAll, "")
	if plan.ID == 0 || plan.Err != nil {
		t.Fatalf("预览失败：%+v", plan)
	}
	entry := filepath.Join(l.Home, ".codex", "skills", "alpha")
	body := filepath.Join(entry, "SKILL.md")
	old := readFile(t, body)
	reg := batch1RegistryBytes(t, l)
	chmodPath(t, entry, 0500)
	t.Cleanup(func() { chmodPath(t, entry, 0755) })
	if err := a.ConfirmExposurePlan(plan.ID); err == nil {
		t.Fatal("受限专属入口应撤回失败")
	}
	report := a.Model().ExposureReport.Exit
	if report == nil || report.Stage != app.ExitWithdraw {
		t.Fatalf("缺少撤回阶段结果：%+v", report)
	}
	for _, h := range []p.Host{p.Codex, p.Pi} {
		exitItem(t, report.Items, app.ExitPreserved, h, shared)
	}
	if !slices.ContainsFunc(report.Items, func(i app.ExitItem) bool {
		return i.Host == p.Codex && i.Status == app.ExitFailed && i.Path == entry &&
			i.FailedPath == entry && strings.Contains(i.Reason, "文件类型与权限") && strings.Contains(i.RawErr, "permission denied")
	}) {
		t.Fatalf("专属入口失败没有具体文件和原因：%+v", report.Items)
	}
	got, err := os.Readlink(shared)
	if err != nil || got != string(orig.Path) || !bytes.Equal(old, readFile(t, body)) || !bytes.Equal(reg, batch1RegistryBytes(t, l)) {
		t.Fatal("撤回失败后磁盘或登记与报告不符")
	}
}

func TestRemoveManagedSkillReadback(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "antigravity")
	_, other, _ := batch1InstallPersonal(t, l, "other", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
	rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
	table := filepath.Join(l.Home, ".gemini/config/skills/kitmesh-skill-index/catalog.tsv")
	keptTable := readFile(t, table)
	_, sk, orig := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Antigravity: p.Indexed})
	file := filepath.Join(string(orig.Path), "SKILL.md")
	keptFile, keptRule := readFile(t, file), readFile(t, rule)
	reg := filepath.Join(support(l), "registry.json")
	link := filepath.Join(l.Home, ".agents/skills/alpha")
	testkit.Write(t, reg, strings.Replace(string(readFile(t, reg)), `"directorySlug":"alpha"`, fmt.Sprintf(`"directorySlug":"alpha","confirmedSharedLinks":[{"path":%q,"device":1,"inode":1,"creationSeconds":1,"creationNanoseconds":0}]`, link), 1))
	before := readFile(t, reg)
	a := app.Open(l)
	preview := func() *app.ExposureConfirm {
		t.Helper()
		c := a.PreviewExit("alpha", sk.ID, app.ExitRelease, "")
		if c.ID == 0 || c.Err != nil {
			t.Fatalf("移除预览失败：%+v", c)
		}
		return c
	}
	stale := preview()
	a.Rescan()
	c := preview()
	if err := a.ConfirmExposurePlan(stale.ID); err != nil || a.Model().ExposurePreview != c || !bytes.Equal(before, readFile(t, reg)) {
		t.Fatal("重扫前的确认影响了新预览或登记")
	}
	check := func(items []app.ExitItem, status app.ExitStatus) {
		t.Helper()
		for kind, path := range map[app.ExitItemKind]string{
			app.ExitEntry:    filepath.Join(l.Home, ".codex/skills/alpha"),
			app.ExitIndex:    filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv"),
			app.ExitRegistry: reg, app.ExitAuthorization: link,
		} {
			if !slices.ContainsFunc(items, func(i app.ExitItem) bool { return i.Kind == kind && i.Path == path && i.Status == status }) {
				t.Fatalf("缺少 %s %s %s：%+v", kind, status, path, items)
			}
		}
		exitItem(t, items, app.ExitPreserved, "", string(orig.Path))
	}
	check(c.Exit.Items, app.ExitNotRun)
	if err := a.ConfirmExposurePlan(c.ID); err != nil {
		t.Fatal(err)
	}
	report := a.Model().ExposureReport
	if report == nil || report.Exit == nil || report.Exit.Stage != app.ExitComplete {
		t.Fatalf("移除未核实：%+v", report)
	}
	check(report.Exit.Items, app.ExitRemoved)
	after := readFile(t, reg)
	if err := a.ConfirmExposurePlan(c.ID); err != nil || a.Model().ExposureReport != report || !bytes.Equal(after, readFile(t, reg)) {
		t.Fatal("重复消费了移除确认")
	}
	records := app.Open(l).Model().Records
	if len(records.Managed) != 1 || records.Managed[0].ID != other.ID || len(records.Claims) != 1 || records.Claims[0].ID != other.ID || !bytes.Equal(keptTable, readFile(t, table)) || !bytes.Equal(keptRule, readFile(t, rule)) || !bytes.Equal(keptFile, readFile(t, file)) {
		t.Fatal("移除影响其他受管技能、索引、规则或原件")
	}
}
