//go:build !windows

package app_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestS6MixedBatchStopsAndChanges(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sameSkill bool
		stopHost  p.Host
	}{
		{"不同技能", false, p.Claude},
		{"同一技能的不同宿主", true, p.Claude},
		{"同一宿主的同一索引表", false, p.Codex},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "claude", "codex")
			levels := map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Codex: p.Direct}
			alphaLevels := map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Codex: p.Direct}
			alphaLevels[tc.stopHost] = p.Indexed
			a, alpha, alphaOriginal := batch1InstallPersonal(t, l, "alpha", alphaLevels)
			gamma, gammaOriginal := alpha, alphaOriginal
			if !tc.sameSkill {
				a, gamma, gammaOriginal = batch1InstallPersonal(t, l, "gamma", levels)
			}
			a = app.Open(l)
			history := loadreport.NewHistory(l)
			beforeUsage, err := history.Load()
			if err != nil || len(beforeUsage) < 2 {
				t.Fatalf("缺少停用和改档前的宿主用法：%+v %v", beforeUsage, err)
			}
			historyPath := filepath.Join(support(l), "load-history.json")
			oldHistory := readFile(t, historyPath)
			items := []p.Selection{
				batch2Selection(t, a, alpha.ID, alphaOriginal.Path, tc.stopHost, p.Disabled),
				batch2Selection(t, a, gamma.ID, gammaOriginal.Path, p.Codex, p.Indexed),
			}
			plan := a.PreviewExposurePlan("S6", items)
			if plan.Err != nil || plan.ID == 0 || len(plan.Impact.Targets) != len(items) {
				t.Fatalf("披露缺少停用或改档：%+v", plan)
			}
			raw := batch1RegistryBytes(t, l)
			a.CancelPreview()
			if err := a.ConfirmExposurePlan(plan.ID); err != nil || !bytes.Equal(raw, batch1RegistryBytes(t, l)) ||
				!bytes.Equal(oldHistory, readFile(t, historyPath)) {
				t.Fatalf("取消后确认改变了登记或用法：%v", err)
			}
			plan = a.PreviewExposurePlan("S6", items)
			if err := a.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			report := a.Model().ExposureReport
			if report == nil || report.Err != nil || len(report.Outcomes) != len(items) {
				t.Fatalf("确认成功却缺少已披露的停用或改档结果：%+v", report)
			}
			for _, item := range items {
				match := func(c p.Claim) bool { return c.ID == item.ID && c.Host == item.Host && c.Level == item.Level }
				if !slices.ContainsFunc(a.Model().Records.Claims, match) || !slices.ContainsFunc(report.Outcomes, func(o app.ExposureTargetOutcome) bool {
					return match(o.Target.Claim) && o.Err == nil
				}) {
					t.Fatalf("目标没有读回已确认的档位：%+v", item)
				}
			}
			rows, err := history.Load()
			added := 2
			if tc.stopHost == p.Codex {
				added = 1
			}
			if err != nil || len(rows) != len(beforeUsage)+added {
				t.Fatalf("混合批应为每个变化的宿主新增一条用法：%+v %v", rows, err)
			}
			for i, item := range items {
				name := "alpha"
				if i == 1 && !tc.sameSkill {
					name = "gamma"
				}
				if !slices.ContainsFunc(rows[len(beforeUsage):], func(row p.LoadSnapshot) bool {
					return row.Host == item.Host && slices.ContainsFunc(row.Skills, func(u p.SkillUsage) bool {
						return u.Name == name && u.Level == item.Level
					})
				}) {
					t.Fatalf("混合用法没有计入宿主 %s 的 %s 档位：%+v", item.Host, item.Level, rows[len(beforeUsage):])
				}
			}
			if _, err := os.Lstat(plan.Impact.Targets[0].Path); !os.IsNotExist(err) {
				t.Fatalf("停用入口仍在：%v", err)
			}
			if tc.stopHost == p.Codex {
				table := readFile(t, filepath.Join(plan.Impact.Targets[1].IndexPath, "catalog.tsv"))
				if bytes.Contains(table, []byte(filepath.Join(plan.Impact.Targets[0].Path, "SKILL.md"))) ||
					!bytes.Contains(table, []byte(filepath.Join(plan.Impact.Targets[1].Path, "SKILL.md"))) {
					t.Fatalf("同一表未同时反映撤回和新增：%s", table)
				}
			}
			raw = batch1RegistryBytes(t, l)
			if err := a.ConfirmExposurePlan(plan.ID); err != nil || !bytes.Equal(raw, batch1RegistryBytes(t, l)) || a.Model().ExposureReport != report {
				t.Fatalf("重复确认改变了登记或结果：%v", err)
			}
		})
	}
}

func TestS6StaleBatchSkipsEditedBodyAndKeepsIndexRows(t *testing.T) {
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		t.Run(string(mode), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "claude", "pi")
			if mode == p.CLIIndex {
				exe, err := os.Executable()
				if err != nil {
					t.Fatal(err)
				}
				helper := filepath.Join(filepath.Dir(exe), "kitmesh-skill-search")
				if f, err := os.OpenFile(helper, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755); err == nil {
					if err := f.Close(); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Remove(helper) })
				} else if !os.IsExist(err) {
					t.Fatal(err)
				}
				r := registry.New(l)
				if _, err := r.Load(); err != nil {
					t.Fatal(err)
				}
				if _, err := r.Commit(registry.SetIndexMode(p.Codex, mode)); err != nil {
					t.Fatal(err)
				}
			}
			_, alpha, oa := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			_, beta, ob := batch1InstallPersonal(t, l, "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			batch1InstallPersonal(t, l, "hidden", map[p.Host]p.ExposureLevel{p.Codex: p.ManualOnly})
			a, gamma, og := batch1InstallPersonal(t, l, "gamma", map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Codex: p.Direct, p.Pi: p.Direct})
			items := []p.Selection{
				batch2Selection(t, a, alpha.ID, oa.Path, p.Codex, p.Indexed),
				batch2Selection(t, a, beta.ID, ob.Path, p.Codex, p.Direct),
				batch2Selection(t, a, gamma.ID, og.Path, p.Claude, p.Disabled),
				batch2Selection(t, a, gamma.ID, og.Path, p.Codex, p.Indexed),
			}
			codex := filepath.Join(l.Home, ".codex", "skills")
			betaBody := filepath.Join(codex, "beta", "SKILL.md")
			piBody := filepath.Join(l.Home, ".pi", "agent", "skills", "gamma", "SKILL.md")
			hiddenBody := filepath.Join(codex, "hidden", "SKILL.md")
			stopBody := filepath.Join(l.Home, ".claude", "skills", "gamma", "SKILL.md")
			indexName := "catalog.tsv"
			if mode == p.CLIIndex {
				indexName = "index.json"
			}
			table := filepath.Join(codex, "kitmesh-skill-index", indexName)
			preservedTable := readFile(t, table)
			if mode == p.CLIIndex {
				preservedTable = bytes.ReplaceAll(preservedTable, []byte(`"description":`), []byte(`"description" : `))
			} else {
				preservedTable = bytes.ReplaceAll(preservedTable, []byte("\n"), []byte("\r\n"))
			}
			testkit.Write(t, table, string(preservedTable))
			piBefore, hiddenBefore, stopBefore := readFile(t, piBody), readFile(t, hiddenBody), readFile(t, stopBody)
			plan := a.PreviewExposurePlan("S6", items)
			if plan.ID == 0 || !slices.ContainsFunc(plan.Impact.Targets, func(target p.InstallTarget) bool { return target.Claim.ID == beta.ID }) {
				t.Fatalf("编辑前 beta 应可改：%+v", plan)
			}
			edited := append(readFile(t, betaBody), []byte("\n手改正文\n")...)
			testkit.Write(t, betaBody, string(edited))
			raw := batch1RegistryBytes(t, l)
			if err := a.ConfirmExposurePlan(plan.ID); err == nil || !a.Model().ExposurePreview.Stale ||
				!bytes.Equal(raw, batch1RegistryBytes(t, l)) || !bytes.Equal(preservedTable, readFile(t, table)) || !bytes.Equal(stopBefore, readFile(t, stopBody)) {
				t.Fatalf("过期确认写入或未失效：%v", err)
			}
			plan = a.PreviewExposurePlan("S6", items)
			if plan.ID == 0 || !slices.ContainsFunc(plan.Impact.Skipped, func(skip p.Skip) bool {
				return skip.Host == p.Codex && !skip.Unchanged && skip.Location.Dir == ob.Path && skip.Path == betaBody && skip.Reason != ""
			}) || !slices.ContainsFunc(plan.Impact.Skipped, func(skip p.Skip) bool {
				return skip.Host == p.Codex && skip.Unchanged && skip.Location.Dir == oa.Path
			}) || len(plan.Impact.PreservedIndexRows) != 2 {
				t.Fatalf("未区分无需执行的 alpha 和手改的 beta，或保留行不完整：%+v", plan.Impact)
			}
			if err := a.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			contents := readFile(t, table)
			keep := bytes.TrimSuffix(preservedTable, []byte("]"))
			if !bytes.HasPrefix(contents, keep) || !bytes.Contains(contents, []byte(filepath.Join(codex, "gamma", "SKILL.md"))) ||
				!bytes.Equal(edited, readFile(t, betaBody)) || !bytes.Equal(piBefore, readFile(t, piBody)) || !bytes.Equal(hiddenBefore, readFile(t, hiddenBody)) {
				t.Fatalf("索引或未选正文未按披露保留：%s", contents)
			}
			if _, err := os.Stat(stopBody); !os.IsNotExist(err) {
				t.Fatalf("gamma 的 Claude 入口应已撤回：%v", err)
			}
		})
	}
}

func TestS6LateOccupantIsScopedAndRetryOnlyFillsMissing(t *testing.T) {
	l, checkout := testkit.NewSource(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	sourceHostsWithGit(t, l, "claude", "codex")
	bin := filepath.Join(l.Home, "bin", "git")
	if err := os.Remove(bin); err != nil {
		t.Fatal(err)
	}
	setupGit := fmt.Sprintf(`#!/bin/sh
export GIT_ALLOW_PROTOCOL=file
exec %q -c %q "$@"
`, git, "url.file://"+string(checkout.Root)+".insteadOf=https://github.com/Demo/Repo.git")
	if err := os.WriteFile(bin, []byte(setupGit), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", os.Getenv("PATH")+":/usr/bin:/bin")
	a := app.Open(l)
	a.PreviewSource("Demo/Repo")
	var ids []p.SkillID
	for _, skill := range a.Model().Preview.Candidates {
		ids = append(ids, skill.ID)
	}
	a.SelectInstall(ids, map[p.Host]p.ExposureLevel{p.Claude: p.Direct})
	if a.Model().Preview.Review == nil {
		t.Fatalf("未能准备两个合成 Git 原件：%+v", a.Model().Preview)
	}
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()
	alpha, beta := ids[0], ids[1]
	var alphaPath, betaPath p.CanonicalPath
	for _, o := range a.Model().Records.Originals {
		switch filepath.Base(string(o.Path)) {
		case alpha.RelativeDir:
			alphaPath = o.Path
		case beta.RelativeDir:
			betaPath = o.Path
		}
	}
	selectItems := func() []p.Selection {
		return []p.Selection{
			batch2Selection(t, a, alpha, alphaPath, p.Codex, p.Indexed),
			batch2Selection(t, a, beta, betaPath, p.Codex, p.Indexed),
		}
	}
	plan := a.PreviewExposurePlan("S6", selectItems())
	if plan.ID == 0 || len(plan.Impact.Targets) != 2 {
		t.Fatalf("批准范围缺少两个启用目标：%+v", plan)
	}
	dir := plan.Impact.Targets[0].Path
	occupied := filepath.Join(dir, "SKILL.md")
	stamp := filepath.Join(l.Home, "late-occupant")
	reg := filepath.Join(support(l), "registry.json")
	script := fmt.Sprintf(`#!/bin/sh
if /usr/bin/grep -q '"exposureLevel":"indexed"' %q && [ ! -f %q ]; then
 /bin/mkdir -p %q
 echo 'post-commit occupant' > %q
 /usr/bin/touch %q
fi
exec %q "$@"
`, reg, stamp, dir, occupied, stamp, git)
	if err := os.WriteFile(bin, []byte(script), 0755); err != nil {
		t.Fatal(err)
	}
	if err := a.ConfirmExposurePlan(plan.ID); err == nil {
		t.Fatal("提交后占位不能报全部成功")
	}
	res := a.Model().ExposureReport
	if res == nil || len(res.Outcomes) != 2 || res.Outcomes[0].Err == nil || !strings.Contains(res.Outcomes[0].Err.Error(), dir) || res.Outcomes[1].Err != nil ||
		string(readFile(t, occupied)) != "post-commit occupant\n" {
		t.Fatalf("晚冲突未单独定位或影响了另一个目标：%+v", res)
	}
	betaBody := filepath.Join(plan.Impact.Targets[1].Path, "SKILL.md")
	before, err := os.Stat(betaBody)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(occupied); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	plan = a.PreviewExposurePlan("S6", selectItems())
	if plan.ID == 0 || len(plan.Impact.Targets) != 1 || plan.Impact.Targets[0].Claim.ID != alpha {
		t.Fatalf("重选应只披露缺项：%+v", plan.Impact)
	}
	if err := a.ConfirmExposurePlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(betaBody)
	if err != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || len(a.Model().ExposureReport.Outcomes) != 1 {
		t.Fatalf("再次确认重放了已完成的目标：%v", err)
	}
}

func TestS6StopUnregisteredHostIsUnchangedInMixedBatch(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude")
	_, alpha, ao := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	_, beta, bo := batch1InstallPersonal(t, l, "beta", map[p.Host]p.ExposureLevel{p.Claude: p.Direct})
	a, gamma, goOrig := batch1InstallPersonal(t, l, "gamma", map[p.Host]p.ExposureLevel{p.Claude: p.Direct})
	claude := filepath.Join(l.Home, ".claude", "skills")
	codexBody := filepath.Join(l.Home, ".codex", "skills", "alpha", "SKILL.md")
	gammaBody := filepath.Join(claude, "gamma", "SKILL.md")
	testkit.Write(t, gammaBody, "用户改写的技能正文\n")
	before := snapshotStopFiles(t, codexBody, gammaBody)
	a.Rescan()
	items := []p.Selection{
		batch2Selection(t, a, alpha.ID, ao.Path, p.Claude, p.Disabled),
		batch2Selection(t, a, beta.ID, bo.Path, p.Claude, p.Disabled),
		batch2Selection(t, a, gamma.ID, goOrig.Path, p.Claude, p.Disabled),
	}
	plan := planScopedIndex(t, a, items, 1)
	if got := plan.Impact.Targets[0].Claim; got.ID != beta.ID || got.Host != p.Claude || got.Level != p.Disabled {
		t.Fatalf("实际待停用的目标不符：%+v", got)
	}
	if len(plan.Impact.Skipped) != 2 || !slices.ContainsFunc(plan.Impact.Skipped, func(skip p.Skip) bool {
		return skip.Location == items[0].Location && skip.Host == p.Claude && skip.Unchanged &&
			skip.Path == string(ao.Path) && skip.Reason == "该宿主尚未启用此技能，无需停用。"
	}) || !slices.ContainsFunc(plan.Impact.Skipped, func(skip p.Skip) bool {
		return skip.Location == items[2].Location && skip.Host == p.Claude && !skip.Unchanged &&
			skip.Path == gammaBody && strings.Contains(skip.Reason, "正文与标记记录不符")
	}) {
		t.Errorf("未启用和手改冲突没有分开披露：%+v", plan.Impact.Skipped)
	}
	if err := a.ConfirmExposurePlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	reopened := app.Open(l)
	exposureClaim(t, reopened, items[1], p.Disabled)
	exposureClaim(t, reopened, items[2], p.Direct)
	if slices.ContainsFunc(reopened.Model().Records.Claims, func(c p.Claim) bool {
		return c.ID == alpha.ID && c.Host == p.Claude
	}) {
		t.Fatal("给未启用宿主写入了新登记")
	}
	for _, dir := range []string{filepath.Join(claude, "alpha"), filepath.Join(claude, "beta")} {
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			t.Errorf("入口盘面不符 %s：%v", dir, err)
		}
	}
	assertStopFiles(t, before)
}

func TestS6StopUnregisteredHostPreservesExternalSameName(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude")
	levels := map[p.Host]p.ExposureLevel{p.Codex: p.Direct}
	_, alpha, ao := batch1InstallPersonal(t, l, "alpha", levels)
	a, beta, bo := batch1InstallPersonal(t, l, "beta", levels)
	foreign := filepath.Join(l.Home, ".claude", "skills", "alpha", "SKILL.md")
	testkit.Write(t, foreign, skill("alpha")+"\n由其他工具管理的内容\n")
	before := snapshotStopFiles(t, foreign)
	raw := batch1RegistryBytes(t, l)
	a.Rescan()
	items := []p.Selection{
		batch2Selection(t, a, alpha.ID, ao.Path, p.Claude, p.Disabled),
		batch2Selection(t, a, beta.ID, bo.Path, p.Claude, p.Disabled),
	}
	batch := a.PreviewExposurePlan("S6", items)
	if batch.ID != 0 || len(batch.Impact.Targets) != 0 || len(batch.Impact.Skipped) != 2 ||
		!slices.ContainsFunc(batch.Impact.Skipped, func(skip p.Skip) bool {
			return skip.Location == items[0].Location && skip.Unchanged && skip.Path == string(ao.Path) &&
				skip.Reason == "该宿主尚未启用此技能，无需停用。"
		}) {
		t.Errorf("全是无需停用的批次披露不符：%+v", batch)
	}
	if err := a.ConfirmExposurePlan(batch.ID); err != nil {
		t.Fatal(err)
	}
	single := a.PreviewExposurePlan("S6", items[:1])
	if single.ID != 0 || single.Err == nil {
		t.Errorf("无登记的单项停用取得了确认：%+v", single)
	}
	if err := a.ConfirmExposurePlan(single.ID); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(raw, batch1RegistryBytes(t, l)) {
		t.Fatal("没有待停用目标却写入了登记")
	}
	assertStopFiles(t, before)
}
