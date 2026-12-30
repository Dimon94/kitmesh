//go:build !windows

package app_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func sourceHostsWithGit(t *testing.T, l p.Locations, hosts ...string) {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, l, hosts...)
	if err := os.Symlink(gitBin, filepath.Join(l.Home, "bin", "git")); err != nil && !os.IsExist(err) {
		t.Fatal(err)
	}
}

func batch2Selection(t *testing.T, a *app.App, id p.SkillID, dir p.CanonicalPath, host p.Host, level p.ExposureLevel) p.Selection {
	t.Helper()
	m := a.Model()
	var row p.Row
	for _, s := range m.Catalog.Skills {
		if s.Workspace == "" && s.ID == id {
			row = s.Row
			break
		}
	}
	if row.RowID == "" {
		t.Fatalf("未找到技能行 id=%+v", id)
	}
	var orig p.Original
	for _, o := range m.Records.Originals {
		if o.Path == dir {
			orig = o
			break
		}
	}
	if orig.Path == "" {
		t.Fatalf("未找到原件登记 dir=%s", dir)
	}
	return p.Selection{
		Location: p.Location{RowID: row.RowID, Dir: row.Dir, DirectoryID: row.DirectoryID},
		ID:       id,
		Original: orig,
		Host:     host,
		Level:    level,
	}
}

func TestBatch2S3TakeoverAndRoutes(t *testing.T) {
	t.Run("普通未接管取消零写与一次性确认接管", func(t *testing.T) {
		l := testkit.New(t)
		repo := filepath.Join(l.Home, "kit")
		skillDir := filepath.Join(repo, "skills", "release-notes")
		testkit.Write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: release-notes\ndescription: 生成发布说明\n---\n# release-notes\n")
		testkit.Repository(t, repo, "https://github.com/demo/kit.git")
		sourceHostsWithGit(t, l, "antigravity", "codex")
		// 通过个人根软链接让扫描发现此未接管 Git 原件。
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
		// 明确选择 Antigravity 按需搜索，不猜宿主。
		c = a.SelectTakeover(c.SelectedOriginal, map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
		if c == nil || c.ID == 0 || c.Err != nil || c.MigrationPath == "" || len(c.FirstGuidance) != 1 {
			t.Fatalf("合并预览应含首次指引与 v2 升级：%+v", c)
		}
		id1 := c.ID

		// 取消零写，旧凭据失效。
		a.CancelPreview()
		if a.Model().ExposurePreview != nil {
			t.Fatal("取消后应清空 ExposurePreview")
		}
		if got, _ := os.ReadFile(regPath); !bytes.Equal(got, beforeReg) {
			t.Fatal("取消后不应改写 registry.json")
		}
		if got, _ := os.ReadFile(filepath.Join(l.Home, ".gemini", "GEMINI.md")); !bytes.Equal(got, beforeRule) {
			t.Fatal("取消后不应改写 GEMINI.md")
		}
		if err := a.ConfirmExposurePlan(id1); err != nil {
			t.Fatalf("取消后的旧凭据应无副作用返回 nil，实际：%v", err)
		}
		if got, _ := os.ReadFile(regPath); !bytes.Equal(got, beforeReg) {
			t.Fatal("旧凭据不应触发写入")
		}

		// 重新预览并确认一次，重复点击同一凭据零副作用。
		c = a.PreviewTakeover("row:release-notes", rowID)
		c = a.SelectTakeover(c.SelectedOriginal, map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
		id2 := c.ID
		if id2 == 0 || id2 == id1 {
			t.Fatalf("重新预览应生成新凭据：id1=%d id2=%d", id1, id2)
		}
		if err := a.ConfirmExposurePlan(id2); err != nil {
			t.Fatalf("确认接管失败：%v", err)
		}
		if err := a.ConfirmExposurePlan(id2); err != nil {
			t.Fatalf("重复点击已消费凭据应零副作用：%v", err)
		}

		rep := a.Model().ExposureReport
		if rep == nil || len(rep.Outcomes) != 1 || rep.Outcomes[0].Err != nil || !rep.Outcomes[0].RuleApplied {
			t.Fatalf("接管读回异常：%+v", rep)
		}
		if _, err := os.Stat(filepath.Join(l.Home, ".gemini", "config", "skills", "release-notes", "SKILL.md")); err != nil {
			t.Fatalf("Antigravity 专属入口未写入：%v", err)
		}
		if _, err := os.Stat(filepath.Join(l.Home, ".gemini", "config", "skills", "kitmesh-skill-index", "catalog.tsv")); err != nil {
			t.Fatalf("Antigravity 索引未写入：%v", err)
		}
		// 仅保留一份 v2 原始备份。
		backupBytes, err := os.ReadFile(c.MigrationPath)
		if err != nil || !bytes.Equal(backupBytes, beforeReg) {
			t.Fatalf("升级备份字节不匹配：err=%v", err)
		}
		ruleAfter, err := os.ReadFile(filepath.Join(l.Home, ".gemini", "GEMINI.md"))
		if err != nil || !strings.Contains(string(ruleAfter), "# 个人规则") || !strings.Contains(string(ruleAfter), "kitmesh-skill-index/SKILL.md") {
			t.Fatalf("个人指引未保留原正文或未写入固定短句：%q", string(ruleAfter))
		}
	})

	t.Run("多份同名原件不代选与三类分流", func(t *testing.T) {
		l := testkit.New(t)

		// 两份同名 deploy-check（来自两个不同仓库）。
		repoA := filepath.Join(l.Home, "team-skills")
		dirA := filepath.Join(repoA, "deploy-check")
		testkit.Write(t, filepath.Join(dirA, "SKILL.md"), "---\nname: deploy-check\ndescription: 团队版\n---\n# A\n")
		testkit.Repository(t, repoA, "https://github.com/demo/team-skills.git")

		repoB := filepath.Join(l.Home, "old-skills")
		dirB := filepath.Join(repoB, "deploy-check")
		testkit.Write(t, filepath.Join(dirB, "SKILL.md"), "---\nname: deploy-check\ndescription: 旧版\n---\n# B\n")
		testkit.Repository(t, repoB, "https://github.com/demo/old-skills.git")

		// 外部占位冲突 sql-review 原件仓库。
		repoSQL := filepath.Join(l.Home, "sql-repo")
		dirSQL := filepath.Join(repoSQL, "sql-review")
		testkit.Write(t, filepath.Join(dirSQL, "SKILL.md"), "---\nname: sql-review\ndescription: SQL 审查\n---\n# 原件\n")
		testkit.Repository(t, repoSQL, "https://github.com/demo/sql-repo.git")

		sourceHostsWithGit(t, l, "codex", "claude")

		// 分别通过独立宿主软链暴露两份未接管原件。
		if err := os.MkdirAll(filepath.Join(l.Home, ".codex", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(l.Home, ".claude", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dirA, filepath.Join(l.Home, ".claude", "skills", "deploy-a")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(dirB, filepath.Join(l.Home, ".claude", "skills", "deploy-b")); err != nil {
			t.Fatal(err)
		}

		// 未归因 custom-lint。
		testkit.Write(t, filepath.Join(l.Home, ".codex", "skills", "custom-lint", "SKILL.md"), "---\nname: custom-lint\ndescription: 自建检查\n---\n")

		// Magpie 管理 pdf-helper。
		magpieDir := filepath.Join(l.Home, ".config", "magpie", "library", "skills", "pdf-helper")
		testkit.Write(t, filepath.Join(magpieDir, "SKILL.md"), "---\nname: pdf-helper\ndescription: PDF 工具\n---\n")
		testkit.Write(t, filepath.Join(l.Home, ".config", "magpie", "library.json"), `{"skills":[{"name":"pdf-helper","source":{"kind":"github","repo":"demo/tools","path":"pdf-helper"}}]}`)
		if err := os.Symlink(magpieDir, filepath.Join(l.Home, ".codex", "skills", "pdf-helper")); err != nil {
			t.Fatal(err)
		}

		// 外部占位冲突 sql-review 软链与占位目录。
		if err := os.Symlink(dirSQL, filepath.Join(l.Home, ".codex", "skills", "sql-review-src")); err != nil {
			t.Fatal(err)
		}
		placeholder := filepath.Join(l.Home, ".claude", "skills", "sql-review", "SKILL.md")
		testkit.Write(t, placeholder, "---\nname: sql-review\ndescription: 外部占位\n---\n# 不可覆盖\n")

		a := app.Open(l)
		m := a.Model()

		// 1. 多份同名原件绝不代选。
		var deployRow p.RowID
		for _, s := range m.Catalog.Skills {
			if s.Name == "deploy-check" {
				deployRow = s.RowID
				break
			}
		}
		c := a.PreviewTakeover("row:deploy-check", deployRow)
		if len(c.Candidates) != 2 || c.SelectedOriginal != "" || c.ID != 0 {
			t.Fatalf("多份原件不得预选或直接授权：candidates=%d selected=%q id=%d", len(c.Candidates), c.SelectedOriginal, c.ID)
		}
		c = a.SelectTakeover(p.CanonicalPath(dirA), map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
		if c.ID == 0 || c.Err != nil {
			t.Fatalf("明确选定原件后应生成确认凭据：%+v", c)
		}
		if err := a.ConfirmExposurePlan(c.ID); err != nil {
			t.Fatalf("确认所选原件接管失败：%v", err)
		}
		if len(a.Model().Records.Managed) != 1 || !strings.Contains(string(a.Model().Records.Managed[0].CheckoutRoot), "team-skills") {
			t.Fatalf("应只接管所选原件：%+v", a.Model().Records.Managed)
		}

		// 2. 未归因分流到绑定来源。
		var unattrRow p.RowID
		for _, r := range a.Model().Catalog.Unattributed {
			if r.Name == "custom-lint" {
				unattrRow = r.RowID
				break
			}
		}
		cu := a.PreviewTakeover("row:custom-lint", unattrRow)
		if !cu.Unattributed || cu.ID != 0 {
			t.Fatalf("未归因应分流到绑定来源：%+v", cu)
		}

		// 3. Magpie 分流到交接。
		var magpieRow p.RowID
		for _, s := range a.Model().Catalog.Skills {
			if s.Name == "pdf-helper" {
				magpieRow = s.RowID
				break
			}
		}
		if magpieRow == "" {
			for _, r := range a.Model().Catalog.Unattributed {
				if r.Name == "pdf-helper" {
					magpieRow = r.RowID
					break
				}
			}
		}
		cm := a.PreviewTakeover("row:pdf-helper", magpieRow)
		if !cm.MagpieHandoff || cm.ID != 0 {
			t.Fatalf("Magpie 技能应分流到交接：%+v", cm)
		}

		// 4. 外部占位冲突不得覆盖。
		var sqlRow p.RowID
		for _, s := range a.Model().Catalog.Skills {
			if s.Name == "sql-review" {
				sqlRow = s.RowID
				break
			}
		}
		cs := a.PreviewTakeover("row:sql-review", sqlRow)
		cs = a.SelectTakeover(cs.SelectedOriginal, map[p.Host]p.ExposureLevel{p.Claude: p.Direct})
		if cs.ExternalConflict == nil || cs.ID != 0 {
			t.Fatalf("外部占位应阻止接管并引向冲突处理：%+v", cs)
		}
		if got, err := os.ReadFile(placeholder); err != nil || !strings.Contains(string(got), "# 不可覆盖") {
			t.Fatalf("外部占位被改动：err=%v got=%q", err, string(got))
		}
	})
}

func TestBatch2S4SharedReadersAndStaleConfirm(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi", "antigravity")
	dir := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 共享测试\n---\n# alpha\n")
	// 个人共享入口 + 项目入口。
	sharedEntry := filepath.Join(l.Home, ".agents", "skills", "alpha")
	if err := os.MkdirAll(filepath.Dir(sharedEntry), 0o755); err != nil {
		t.Fatal(err)
	}
	projectRoot := filepath.Join(l.Home, "Atlas")
	projectEntry := filepath.Join(projectRoot, ".agents", "skills", "alpha", "SKILL.md")
	testkit.Write(t, projectEntry, "---\nname: alpha\ndescription: 项目版本\n---\n# project\n")

	a := app.Open(l)
	if err := a.AddProject(projectRoot); err != nil {
		t.Fatal(err)
	}
	a.PreviewSource(dir)
	a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed})
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()

	// 安装后添加个人共享入口（模拟已有共享入口与专属入口并存）。
	if err := os.Symlink(dir, sharedEntry); err != nil {
		t.Fatal(err)
	}
	a.Rescan()

	id := a.Model().Records.Managed[0].ID
	sel := []p.Selection{batch2Selection(t, a, id, p.CanonicalPath(dir), p.Codex, p.ManualOnly)}
	c := a.PreviewExposurePlan("alpha@codex", sel)
	if c == nil || c.ID == 0 || !c.HasSharedReadable || len(c.SharedReaders) < 2 {
		t.Fatalf("应一次列全共享入口与项目读取方：%+v", c)
	}
	oldID := c.ID

	// 取消零写。
	a.CancelPreview()
	if got := a.Model().Records.Claims; !slices.Contains(got, p.Claim{ID: id, Host: p.Codex, Level: p.Indexed}) {
		t.Fatalf("取消不应改登记：%+v", got)
	}

	// 重新预览，随后在确认前制造读取方变化（新增第二个项目的同名入口）。
	c = a.PreviewExposurePlan("alpha@codex", sel)
	oldID = c.ID
	extraProject := filepath.Join(l.Home, "Beta")
	extraEntry := filepath.Join(extraProject, ".agents", "skills", "alpha", "SKILL.md")
	testkit.Write(t, extraEntry, "---\nname: alpha\ndescription: 新增读取方\n---\n")
	if err := a.AddProject(extraProject); err != nil {
		t.Fatal(err)
	}
	// 恢复 ExposurePreview 到 oldID 场景：改为直接新增共享入口变化（不走 AddProject 以免 Rescan 清空预览）。
	a.CancelPreview()
	if err := a.RemoveProject(p.CanonicalPath(extraProject)); err != nil {
		t.Fatal(err)
	}
	c = a.PreviewExposurePlan("alpha@codex", sel)
	oldID = c.ID
	// 确认前在 ~/.claude/skills/alpha 新增独立入口，改变 Preserved 读者集合。
	lateReader := filepath.Join(l.Home, ".claude", "skills", "alpha")
	if err := os.MkdirAll(filepath.Dir(lateReader), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir, lateReader); err != nil {
		t.Fatal(err)
	}

	if err := a.ConfirmExposurePlan(oldID); err == nil {
		t.Fatal("读取方变化后旧确认必须被拒绝")
	}
	if cur := a.Model().ExposurePreview; cur == nil || !cur.Stale || cur.ID != 0 {
		t.Fatalf("漂移后旧确认应作废：%+v", cur)
	}
	// 反例：即使移除新增读取方恢复旧状态，也不能重用 oldID！
	if err := os.Remove(lateReader); err != nil {
		t.Fatal(err)
	}
	if err := a.ConfirmExposurePlan(oldID); err != nil {
		t.Fatalf("已作废旧凭据应无副作用忽略，实际：%v", err)
	}
	if !slices.Contains(a.Model().Records.Claims, p.Claim{ID: id, Host: p.Codex, Level: p.Indexed}) {
		t.Fatal("恢复旧状态后重用旧凭据不应触发写入")
	}

	// 只读重新检查获得新凭据后，只改 Codex 专属入口，共享和项目不动。
	a.RecheckExposure()
	refreshed := a.Model().ExposurePreview
	if refreshed == nil || refreshed.ID == 0 || refreshed.ID == oldID || refreshed.Stale {
		t.Fatalf("重新检查后应生成新凭据：%+v", refreshed)
	}
	beforeProj, _ := os.ReadFile(projectEntry)
	if err := a.ConfirmExposurePlan(refreshed.ID); err != nil {
		t.Fatalf("重选后确认失败：%v", err)
	}
	rep := a.Model().ExposureReport
	if rep == nil || len(rep.Outcomes) != 1 || !rep.Outcomes[0].SharedReadable || rep.Outcomes[0].Err != nil {
		t.Fatalf("共享仍可读标记缺失或失败：%+v", rep)
	}
	if target, err := os.Readlink(sharedEntry); err != nil || target != dir {
		t.Fatalf("共享入口被改动：target=%q err=%v", target, err)
	}
	if afterProj, err := os.ReadFile(projectEntry); err != nil || !bytes.Equal(beforeProj, afterProj) {
		t.Fatalf("项目入口被改动：err=%v", err)
	}
}

func TestBatch2S5FourHostsAndRestoreHistory(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "claude", "codex", "pi", "antigravity")
	dir := filepath.Join(l.Home, "multi")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: multi\ndescription: 四宿主测试\n---\n# multi\n")

	a := app.Open(l)
	a.PreviewSource(dir)
	a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{
		p.Claude:      p.Direct,
		p.Codex:       p.Indexed,
		p.Pi:          p.ManualOnly,
		p.Antigravity: p.Direct,
	})
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()

	id := a.Model().Records.Managed[0].ID
	applyOne := func(host p.Host, level p.ExposureLevel) {
		t.Helper()
		c := a.PreviewExposurePlan("multi@"+string(host), []p.Selection{batch2Selection(t, a, id, p.CanonicalPath(dir), host, level)})
		if c == nil || c.ID == 0 || c.Err != nil {
			t.Fatalf("%s -> %s 预览失败：%+v", host, level, c)
		}
		if err := a.ConfirmExposurePlan(c.ID); err != nil {
			t.Fatalf("%s -> %s 确认失败：%v", host, level, err)
		}
	}

	// Pi：仅手动 -> 停用 -> 恢复仅手动（读回两侧一致，其他三宿主不动）。
	applyOne(p.Pi, p.Disabled)
	if _, err := os.Stat(filepath.Join(l.Home, ".pi", "agent", "skills", "multi", "SKILL.md")); !os.IsNotExist(err) {
		t.Fatalf("Pi 停用后入口应已撤回：%v", err)
	}
	var piPrev p.ExposureLevel
	for _, cl := range a.Model().Records.Claims {
		if cl.ID == id && cl.Host == p.Pi {
			piPrev = cl.PreviousLevel
		}
	}
	if piPrev != p.ManualOnly {
		t.Fatalf("Pi 停用后应记住仅手动历史，实际：%q", piPrev)
	}
	applyOne(p.Pi, piPrev)
	if _, err := os.Stat(filepath.Join(l.Home, ".pi", "agent", "skills", "multi", "SKILL.md")); err != nil {
		t.Fatalf("Pi 恢复仅手动后入口缺失：%v", err)
	}

	// Codex：切常驻 -> 停用，清空历史（缺历史）后默认按需恢复。
	applyOne(p.Codex, p.Disabled)
	// 人为构造“缺历史”的停用登记（PreviousLevel 为空）。
	regPath := filepath.Join(support(l), "registry.json")
	raw, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	cleaned := strings.Replace(string(raw), `"previousLevel":"indexed",`, "", 1)
	cleaned = strings.Replace(cleaned, `,"previousLevel":"indexed"`, "", 1)
	testkit.Write(t, regPath, cleaned)
	a.Rescan()

	var codexClaim p.Claim
	for _, cl := range a.Model().Records.Claims {
		if cl.ID == id && cl.Host == p.Codex {
			codexClaim = cl
		}
	}
	restoredLevel := codexClaim.Restored()
	if restoredLevel != p.Indexed {
		t.Fatalf("缺历史恢复应默认按需搜索，实际：%q", restoredLevel)
	}
	applyOne(p.Codex, restoredLevel)
	if _, err := os.Stat(filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index", "catalog.tsv")); err != nil {
		t.Fatalf("Codex 默认按需恢复后索引缺失：%v", err)
	}

	// 重开核对四宿主登记与未选槽均一致。
	reopened := app.Open(l)
	got := map[p.Host]p.ExposureLevel{}
	for _, cl := range reopened.Model().Records.Claims {
		if cl.ID == id {
			got[cl.Host] = cl.Level
		}
	}
	want := map[p.Host]p.ExposureLevel{
		p.Claude:      p.Direct,
		p.Codex:       p.Indexed,
		p.Pi:          p.ManualOnly,
		p.Antigravity: p.Direct,
	}
	for h, w := range want {
		if got[h] != w {
			t.Fatalf("重开后 %s 档位=%q，预期 %q", h, got[h], w)
		}
	}
}

func TestBatch2S12FirstGuidanceOnceAndLastRemoval(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "antigravity")
	rulePath := filepath.Join(l.Home, ".gemini", "GEMINI.md")
	userRule := "# 我的个人规则\n绝不覆盖我的自定义段落。\n"
	testkit.Write(t, rulePath, userRule)

	dir1 := filepath.Join(l.Home, "one")
	dir2 := filepath.Join(l.Home, "two")
	testkit.Write(t, filepath.Join(dir1, "SKILL.md"), "---\nname: one\ndescription: 第一项\n---\n")
	testkit.Write(t, filepath.Join(dir2, "SKILL.md"), "---\nname: two\ndescription: 第二项\n---\n")

	a := app.Open(l)
	for _, d := range []string{dir1, dir2} {
		a.PreviewSource(d)
		a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
		a.ConfirmInstall(a.Model().Preview.Review.ID)
		a.CancelPreview()
	}

	id1 := p.SkillID{Source: p.SourceKey(dir1)}
	id2 := p.SkillID{Source: p.SourceKey(dir2)}

	// 第一项切按需搜索：披露首次个人指引；取消零写。
	c1 := a.PreviewExposurePlan("one@antigravity", []p.Selection{batch2Selection(t, a, id1, p.CanonicalPath(dir1), p.Antigravity, p.Indexed)})
	if len(c1.FirstGuidance) != 1 || c1.FirstGuidance[0].RulePath != rulePath {
		t.Fatalf("第一项应披露首次个人指引：%+v", c1.FirstGuidance)
	}
	a.CancelPreview()
	if got, _ := os.ReadFile(rulePath); string(got) != userRule {
		t.Fatalf("取消后不应写入 GEMINI.md：%q", string(got))
	}

	// 确认第一项：写入受管段并保留用户正文。
	c1 = a.PreviewExposurePlan("one@antigravity", []p.Selection{batch2Selection(t, a, id1, p.CanonicalPath(dir1), p.Antigravity, p.Indexed)})
	if err := a.ConfirmExposurePlan(c1.ID); err != nil {
		t.Fatalf("第一项确认失败：%v", err)
	}
	afterFirst, _ := os.ReadFile(rulePath)
	if !strings.Contains(string(afterFirst), userRule) || strings.Count(string(afterFirst), "kitmesh-skill-index/SKILL.md") != 1 {
		t.Fatalf("第一项后 GEMINI.md 异常：%q", string(afterFirst))
	}

	// 第二项切按需搜索：不重复披露首次指引，不重复写入。
	c2 := a.PreviewExposurePlan("two@antigravity", []p.Selection{batch2Selection(t, a, id2, p.CanonicalPath(dir2), p.Antigravity, p.Indexed)})
	if len(c2.FirstGuidance) != 0 {
		t.Fatalf("第二项不应重复披露首次个人指引：%+v", c2.FirstGuidance)
	}
	if err := a.ConfirmExposurePlan(c2.ID); err != nil {
		t.Fatalf("第二项确认失败：%v", err)
	}
	afterSecond, _ := os.ReadFile(rulePath)
	if strings.Count(string(afterSecond), "kitmesh-skill-index/SKILL.md") != 1 {
		t.Fatalf("第二项重复写入个人指引：%q", string(afterSecond))
	}

	// 移除最后两项按需搜索：移除受管段且保留用户正文。
	for _, pair := range []struct {
		id  p.SkillID
		dir string
	}{{id1, dir1}, {id2, dir2}} {
		c := a.PreviewExposurePlan("off", []p.Selection{batch2Selection(t, a, pair.id, p.CanonicalPath(pair.dir), p.Antigravity, p.Disabled)})
		if err := a.ConfirmExposurePlan(c.ID); err != nil {
			t.Fatalf("停用失败：%v", err)
		}
	}
	afterLast, _ := os.ReadFile(rulePath)
	if strings.Contains(string(afterLast), "kitmesh-skill-index") || !strings.Contains(string(afterLast), "绝不覆盖我的自定义段落。") {
		t.Fatalf("末项移除后未清理受管段或丢失用户正文：%q", string(afterLast))
	}
}

func TestBatch2S16MigrationOnceAndProjectDiscrepancy(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "pi")
	proj := filepath.Join(l.Home, "Atlas")
	skillDir := filepath.Join(proj, ".agents", "skills", "lint")
	testkit.Write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")

	regDir := support(l)
	regPath := filepath.Join(regDir, "registry.json")
	writeJSON(t, regPath, registration(2, proj))
	v2Bytes, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}

	a := app.Open(l)
	// 只读扫描不升级。
	if got, _ := os.ReadFile(regPath); !bytes.Equal(got, v2Bytes) {
		t.Fatal("只读扫描不应升级 v2 登记")
	}

	sel := []p.Selection{{
		Location: p.Location{Workspace: p.CanonicalPath(proj), Dir: p.CanonicalPath(skillDir)},
		Host:     p.Pi,
		Level:    p.ManualOnly,
	}}
	c := a.PreviewExposurePlan("lint@pi", sel)
	if c == nil || c.ID == 0 || c.MigrationPath == "" {
		t.Fatalf("v2 项目改档应披露升级与备份路径：%+v", c)
	}
	// 取消不升级。
	a.CancelPreview()
	if got, _ := os.ReadFile(regPath); !bytes.Equal(got, v2Bytes) {
		t.Fatal("取消不应升级 v2 登记")
	}

	// 使登记目录只读：项目本机设置写入成功但登记提交失败 -> 状态待核实，绝不报成功！
	c = a.PreviewExposurePlan("lint@pi", sel)
	if err := os.Chmod(regDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(regDir, 0o700) })

	if err := a.ConfirmExposurePlan(c.ID); err == nil {
		t.Fatal("登记目录只读时不应报成功")
	}
	rep := a.Model().ExposureReport
	if rep == nil || len(rep.Outcomes) != 1 || !rep.Outcomes[0].AppliedProject || !rep.Outcomes[0].RegistryPending || !rep.Outcomes[0].Unverified {
		t.Fatalf("项目已写而登记未存时应明确列明差异且标待核实：%+v", rep)
	}
	// 项目本机设置已写入，而登记仍是原 v2 字节。
	if _, err := os.Stat(rep.Outcomes[0].ProjectConfigPath); err != nil {
		t.Fatalf("预期项目本机设置已写入：%v", err)
	}
	if got, _ := os.ReadFile(regPath); !bytes.Equal(got, v2Bytes) {
		t.Fatal("登记失败时原 v2 文件应保持原字节")
	}

	// 恢复目录权限后只读重查：不自动重写登记，且旧凭据仍失效。
	if err := os.Chmod(regDir, 0o700); err != nil {
		t.Fatal(err)
	}
	a.RecheckExposure()
	if rep := a.Model().ExposureReport; rep == nil || !rep.Rechecked || len(rep.RecheckSummary) == 0 {
		t.Fatalf("只读重查应产出差异摘要：%+v", rep)
	}
	if got, _ := os.ReadFile(regPath); !bytes.Equal(got, v2Bytes) {
		t.Fatal("只读重查不得自动覆盖或升级登记")
	}

	// 重新发起选择并确认：成功升级一次，保留一份原 v2 备份；后续再次改档不重复升级。
	c2 := a.PreviewExposurePlan("lint@pi", sel)
	if err := a.ConfirmExposurePlan(c2.ID); err != nil {
		t.Fatalf("重新选择确认失败：%v", err)
	}
	backup, err := os.ReadFile(c2.MigrationPath)
	if err != nil || !bytes.Equal(backup, v2Bytes) {
		t.Fatalf("v2 原字节备份不一致：err=%v", err)
	}
	if _, err := registry.New(l).Load(); err != nil {
		t.Fatal(err)
	}
	// 再次改档不再披露升级，且原备份不变。
	sel2 := []p.Selection{{
		Location: p.Location{Workspace: p.CanonicalPath(proj), Dir: p.CanonicalPath(skillDir)},
		Host:     p.Pi,
		Level:    p.Disabled,
	}}
	c3 := a.PreviewExposurePlan("lint@pi", sel2)
	if c3.MigrationPath != "" {
		t.Fatalf("已升级 v3 后不应再次披露升级：%+v", c3.MigrationPath)
	}
	if err := a.ConfirmExposurePlan(c3.ID); err != nil {
		t.Fatal(err)
	}
	if backup2, err := os.ReadFile(c2.MigrationPath); err != nil || !bytes.Equal(backup2, v2Bytes) {
		t.Fatal("后续提交不应覆盖原始备份")
	}

	// 反例：Codex 项目配置漂移被拒后，即使恢复旧字节也不能重用旧确认凭据，必须重新选择。
	t.Run("漂移被拒后恢复旧字节不可重用旧确认", func(t *testing.T) {
		l2 := testkit.New(t)
		testkit.SourceHosts(t, l2, "codex")
		pRoot := filepath.Join(l2.Home, "CodexProj")
		sDir := filepath.Join(pRoot, ".agents", "skills", "lint")
		testkit.Write(t, filepath.Join(sDir, "SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")
		cfgPath := filepath.Join(l2.Home, ".codex", "config.toml")
		origCfg := "# 原始配置\n"
		testkit.Write(t, cfgPath, origCfg)

		a2 := app.Open(l2)
		if err := a2.AddProject(pRoot); err != nil {
			t.Fatal(err)
		}
		s := []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(pRoot), Dir: p.CanonicalPath(sDir)},
			Host:     p.Codex,
			Level:    p.Disabled,
		}}
		p1 := a2.PreviewExposurePlan("lint@codex", s)
		if p1 == nil || p1.ID == 0 || p1.Err != nil {
			t.Fatalf("预览失败：%+v", p1)
		}
		oldID := p1.ID
		testkit.Write(t, cfgPath, origCfg+"\n# 漂移\n")
		if err := a2.ConfirmExposurePlan(oldID); err == nil {
			t.Fatal("配置漂移应拒绝写入")
		}
		// 恢复旧字节后再次尝试使用 oldID：仍必须零写入、拒绝重放！
		testkit.Write(t, cfgPath, origCfg)
		if err := a2.ConfirmExposurePlan(oldID); err != nil {
			t.Fatalf("已消费旧凭据应无副作用返回 nil，实际：%v", err)
		}
		if got, _ := os.ReadFile(cfgPath); string(got) != origCfg {
			t.Fatalf("恢复旧字节后重放旧凭据竟改写了配置：%q", string(got))
		}
		if len(a2.Model().Records.ProjectClaims) != 0 {
			t.Fatalf("恢复旧字节后重放旧凭据不应写入项目登记：%+v", a2.Model().Records.ProjectClaims)
		}
		// 重新预览获得新凭据后才可执行。
		p2 := a2.PreviewExposurePlan("lint@codex", s)
		if p2 == nil || p2.ID == 0 || p2.ID == oldID {
			t.Fatalf("重选应生成新凭据：old=%d new=%+v", oldID, p2)
		}
		if err := a2.ConfirmExposurePlan(p2.ID); err != nil {
			t.Fatalf("重选后确认失败：%v", err)
		}
	})
}

func TestBatch2ReviewOwnershipRecheckQueueAndExit(t *testing.T) {
	t.Run("外部Git原件接管后RemoveProject拒绝删除且Recheck核实实物缺失", func(t *testing.T) {
		l := testkit.New(t)
		repo := filepath.Join(l.Home, "kit")
		skillDir := filepath.Join(repo, "skills", "release-notes")
		testkit.Write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: release-notes\ndescription: 生成发布说明\n---\n# release-notes\n")
		testkit.Repository(t, repo, "https://github.com/demo/kit.git")
		sourceHostsWithGit(t, l, "antigravity", "codex")
		if err := os.MkdirAll(filepath.Join(l.Home, ".codex", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(skillDir, filepath.Join(l.Home, ".codex", "skills", "release-notes")); err != nil {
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
		c := a.PreviewTakeover("row:release-notes", rowID)
		// 仅入库限制仍保留：未安装外部 Git 原件拒绝直接 RegisterOriginals。
		rg := registry.New(l)
		if _, err := rg.Load(); err != nil {
			t.Fatal(err)
		}
		if _, err := rg.Commit(registry.RegisterOriginals([]p.Registration{{Original: c.Candidates[0].Original}})); err == nil {
			t.Fatal("外部 Git 原件仅入库应被拒绝")
		}
		c = a.SelectTakeover(c.SelectedOriginal, map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
		if err := a.ConfirmExposurePlan(c.ID); err != nil {
			t.Fatalf("接管失败：%v", err)
		}
		// RemoveProject 不能删除已接管外部 Git 个人原件。
		if _, err := rg.Load(); err != nil {
			t.Fatal(err)
		}
		if rec, err := rg.Commit(registry.RemoveProject(c.SelectedOriginal)); err == nil {
			t.Fatalf("RemoveProject 不应删除个人原件：originals=%+v managed=%+v", rec.Originals, rec.Managed)
		}
		// 成功后删除个人入口，RecheckExposure 不得误报“无需重复执行”。
		if err := os.Remove(filepath.Join(l.Home, ".gemini", "config", "skills", "release-notes", "SKILL.md")); err != nil {
			t.Fatal(err)
		}
		a.RecheckExposure()
		summary := strings.Join(a.Model().ExposureReport.RecheckSummary, " ")
		if strings.Contains(summary, "无需重复") {
			t.Fatalf("入口已删后 RecheckExposure 仍误报一致：%s", summary)
		}
	})

	t.Run("项目部分成功后删Pi设置Recheck不得误报已写入", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "pi")
		proj := filepath.Join(l.Home, "Atlas")
		skillDir := filepath.Join(proj, ".agents", "skills", "lint")
		testkit.Write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: lint\ndescription: 检查\n---\n")
		regDir := support(l)
		regPath := filepath.Join(regDir, "registry.json")
		writeJSON(t, regPath, registration(2, proj))

		a := app.Open(l)
		sel := []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(proj), Dir: p.CanonicalPath(skillDir)},
			Host:     p.Pi,
			Level:    p.ManualOnly,
		}}
		c := a.PreviewExposurePlan("lint@pi", sel)
		if err := os.Chmod(regDir, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(regDir, 0o700) })
		if err := a.ConfirmExposurePlan(c.ID); err == nil {
			t.Fatal("预期登记失败")
		}
		if err := os.Chmod(regDir, 0o700); err != nil {
			t.Fatal(err)
		}
		cfgPath := a.Model().ExposureReport.Outcomes[0].ProjectConfigPath
		if err := os.Remove(cfgPath); err != nil {
			t.Fatal(err)
		}
		a.RecheckExposure()
		summary := strings.Join(a.Model().ExposureReport.RecheckSummary, " ")
		if strings.Contains(summary, "已写入") {
			t.Fatalf("Pi 设置已删后 RecheckExposure 仍误报已写入：%s", summary)
		}
	})

	t.Run("并发alpha与beta排队承接及新旧入口同目标去重", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex")
		root := filepath.Join(l.Home, "a")
		cfg := filepath.Join(l.Home, ".codex", "config.toml")
		testkit.Write(t, cfg, "# init\n")
		var items []p.Selection
		for _, name := range []string{"alpha", "beta"} {
			dir := filepath.Join(root, ".agents", "skills", name)
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill(name))
			items = append(items, p.Selection{
				Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(dir)},
				Host:     p.Codex,
				Level:    p.Disabled,
			})
		}
		if err := app.Open(l).AddProject(root); err != nil {
			t.Fatal(err)
		}
		posted := make(chan func(), 8)
		a := app.OpenWithPost(l, func(f func()) { posted <- f })
		defer a.TerminateInFlight()
		(<-posted)()

		// 1. 新旧入口对同一 alpha 去重，不得重复入队。
		oldReview, err := a.PreviewExposure(items[:1])
		if err != nil {
			t.Fatal(err)
		}
		r1 := a.PreviewExposurePlan("alpha", items[:1])
		if err := a.ConfirmExposurePlan(r1.ID); err != nil {
			t.Fatal(err)
		}
		if err := a.ConfirmExposure(oldReview); err != nil {
			t.Fatal(err)
		}
		if len(a.Model().PendingExposure) != 1 {
			t.Fatalf("同目标新旧入口不应重复入队：pending=%d", len(a.Model().PendingExposure))
		}
		publish1 := <-posted

		// 2. 在 alpha 尚未 publish 时并发排队 beta，复用队列与 codexChain。
		r2 := a.PreviewExposurePlan("beta", items[1:])
		if err := a.ConfirmExposurePlan(r2.ID); err != nil {
			t.Fatal(err)
		}
		publish2 := <-posted
		publish1()
		publish2()

		got, _ := os.ReadFile(cfg)
		if !strings.Contains(string(got), "alpha/SKILL.md") || !strings.Contains(string(got), "beta/SKILL.md") {
			t.Fatalf("排队后配置应同时包含 alpha 与 beta：%s", string(got))
		}
		if len(a.Model().Records.ProjectClaims) != 2 {
			t.Fatalf("排队后应保留两条项目例外：%+v", a.Model().Records.ProjectClaims)
		}
	})

	t.Run("TerminateInFlight等待ConfirmExposurePlan结束", func(t *testing.T) {
		l := testkit.New(t)
		repo := filepath.Join(l.Home, "kit")
		skillDir := filepath.Join(repo, "skills", "release-notes")
		testkit.Write(t, filepath.Join(skillDir, "SKILL.md"), "---\nname: release-notes\ndescription: 生成发布说明\n---\n")
		testkit.Repository(t, repo, "https://github.com/demo/kit.git")
		sourceHostsWithGit(t, l, "antigravity", "codex")
		if err := os.MkdirAll(filepath.Join(l.Home, ".codex", "skills"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(skillDir, filepath.Join(l.Home, ".codex", "skills", "release-notes")); err != nil {
			t.Fatal(err)
		}
		posted := make(chan func(), 10)
		a := app.OpenWithPost(l, func(f func()) { posted <- f })
		(<-posted)()

		var rowID p.RowID
		for _, s := range a.Model().Catalog.Skills {
			if s.Name == "release-notes" {
				rowID = s.RowID
				break
			}
		}
		c := a.PreviewTakeover("row:release-notes", rowID)
		c = a.SelectTakeover(c.SelectedOriginal, map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})

		bin := filepath.Join(l.Home, "bin", "git")
		realGit, err := os.Readlink(bin)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(bin); err != nil {
			t.Fatal(err)
		}
		marker := filepath.Join(l.Home, "blocked")
		release := filepath.Join(l.Home, "resume")
		script := "#!/bin/sh\n/usr/bin/touch " + marker + "\nwhile [ ! -f " + release + " ]; do /bin/sleep .02; done\nexec " + realGit + " \"$@\"\n"
		if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := a.ConfirmExposurePlan(c.ID); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(3 * time.Second)
		for {
			if _, err := os.Stat(marker); err == nil {
				break
			}
			if time.Now().After(deadline) {
				testkit.Write(t, release, "")
				t.Fatal("未命中阻塞点")
			}
			time.Sleep(10 * time.Millisecond)
		}
		if len(a.Model().PendingExposure) != 1 {
			testkit.Write(t, release, "")
			t.Fatalf("在途 ConfirmExposurePlan 应挂入 PendingExposure，实际：%d", len(a.Model().PendingExposure))
		}
		done := make(chan struct{})
		go func() {
			a.TerminateInFlight()
			close(done)
		}()
		select {
		case <-done:
			testkit.Write(t, release, "")
			t.Fatal("Git 仍阻塞时 TerminateInFlight 不应提前返回")
		case <-time.After(200 * time.Millisecond):
		}
		testkit.Write(t, release, "")
		<-done
	})
}

func TestBatch2PiDriftAndProjectionRecheck(t *testing.T) {
	t.Run("Pi预览后外改新增beta有效停用记录拒写且零副作用", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "pi")
		root := filepath.Join(l.Home, "a")
		alphaDir := filepath.Join(root, ".agents", "skills", "alpha")
		betaDir := filepath.Join(root, ".agents", "skills", "beta")
		testkit.Write(t, filepath.Join(alphaDir, "SKILL.md"), skill("alpha"))
		testkit.Write(t, filepath.Join(betaDir, "SKILL.md"), skill("beta"))

		a := app.Open(l)
		if err := a.AddProject(root); err != nil {
			t.Fatal(err)
		}
		regPath := filepath.Join(support(l), "registry.json")
		beforeReg, err := os.ReadFile(regPath)
		if err != nil {
			t.Fatal(err)
		}

		alphaSel := []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(alphaDir)},
			Host:     p.Pi,
			Level:    p.Indexed,
		}}
		c := a.PreviewExposurePlan("alpha@pi", alphaSel)
		if c == nil || c.ID == 0 || c.Err != nil {
			t.Fatalf("预览 alpha 失败：%+v", c)
		}
		oldID := c.ID

		// 外部向 Pi 配置写入 beta 有效停用记录。
		cfgPath := filepath.Join(l.Home, ".pi", "agent", "kitmesh-project-skills.json")
		extPath := filepath.Join(l.Home, ".pi", "agent", "extensions", "kitmesh-project-skills", "index.ts")
		indexRoot := filepath.Join(support(l), "project-indexes", "pi")
		betaFile := filepath.Join(betaDir, "SKILL.md")
		externalCfg := `{"skills":{"` + betaFile + `":"disabled"},"skillMeta":{"` + betaFile + `":{"name":"beta","projectRoot":"` + root + `"}},"projectIndexes":{}}`
		testkit.Write(t, cfgPath, externalCfg)

		if err := a.ConfirmExposurePlan(oldID); err == nil {
			t.Fatal("Pi 配置外改后确认必须失败")
		}
		// 保留外部 beta，零写登记、扩展和按需索引。
		if got, err := os.ReadFile(cfgPath); err != nil || string(got) != externalCfg {
			t.Fatalf("Pi 配置被覆盖：err=%v got=%q", err, string(got))
		}
		if got, err := os.ReadFile(regPath); err != nil || !bytes.Equal(got, beforeReg) {
			t.Fatalf("Pi 外改拒写后不应改写登记：err=%v", err)
		}
		if _, err := os.Stat(extPath); !os.IsNotExist(err) {
			t.Fatalf("Pi 外改拒写后不应写入扩展：%v", err)
		}
		if _, err := os.Stat(indexRoot); !os.IsNotExist(err) {
			t.Fatalf("Pi 外改拒写后不应写入按需索引：%v", err)
		}
		// 首次拒写后只读重查、重选 alpha 并确认：必须保留外部 beta 且不把 beta 顺带写入登记！
		a.RecheckExposure()
		c2 := a.PreviewExposurePlan("alpha@pi", []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(alphaDir)},
			Host:     p.Pi,
			Level:    p.ManualOnly,
		}})
		if c2 == nil || c2.ID == 0 || c2.ID == oldID || c2.Err != nil {
			t.Fatalf("重选 alpha 预览失败：%+v", c2)
		}
		if err := a.ConfirmExposurePlan(c2.ID); err != nil {
			t.Fatalf("重选 alpha 确认失败：%v", err)
		}
		afterCfg, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(afterCfg), "alpha/SKILL.md") || !strings.Contains(string(afterCfg), "beta/SKILL.md") {
			t.Fatalf("重选 alpha 后丢失了未选的 beta：%s", string(afterCfg))
		}
		// 登记中只应有 alpha，不能把 beta 顺带登记。
		claims := a.Model().Records.ProjectClaims
		if len(claims) != 1 || claims[0].Path != p.CanonicalPath(alphaDir) || claims[0].Level != p.ManualOnly {
			t.Fatalf("不应把未选 beta 顺带登记：%+v", claims)
		}
		// 旧确认凭据仍不可重放。
		if err := a.ConfirmExposurePlan(oldID); err != nil {
			t.Fatalf("已作废旧凭据应无副作用返回 nil，实际：%v", err)
		}
	})

	t.Run("预览前已存在未选beta与无法安全合并拒写", func(t *testing.T) {
		// 1. 预览前已有未选 beta 与另一项目索引：只改 alpha，保留 beta 与另一项目索引，不顺带登记 beta。
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "pi")
		rootA := filepath.Join(l.Home, "projA")
		rootB := filepath.Join(l.Home, "projB")
		alphaDir := filepath.Join(rootA, ".agents", "skills", "alpha")
		betaDir := filepath.Join(rootA, ".agents", "skills", "beta")
		otherIndexDir := filepath.Join(support(l), "project-indexes", "pi", "keep-other")
		testkit.Write(t, filepath.Join(alphaDir, "SKILL.md"), skill("alpha"))
		testkit.Write(t, filepath.Join(betaDir, "SKILL.md"), skill("beta"))
		testkit.Write(t, filepath.Join(otherIndexDir, "catalog.tsv"), "name\tdescription\tskill_md_path\n")

		cfgPath := filepath.Join(l.Home, ".pi", "agent", "kitmesh-project-skills.json")
		betaFile := filepath.Join(betaDir, "SKILL.md")
		preCfg := `{"skills":{"` + betaFile + `":"disabled"},"skillMeta":{"` + betaFile + `":{"name":"beta","projectRoot":"` + rootA + `"}},"projectIndexes":{"` + rootB + `":{"name":"kitmesh-project-index","description":"keep","filePath":"` + filepath.Join(otherIndexDir, "SKILL.md") + `","baseDir":"` + otherIndexDir + `"}}}`
		testkit.Write(t, cfgPath, preCfg)

		a := app.Open(l)
		if err := a.AddProject(rootA); err != nil {
			t.Fatal(err)
		}
		c := a.PreviewExposurePlan("alpha@pi", []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(rootA), Dir: p.CanonicalPath(alphaDir)},
			Host:     p.Pi,
			Level:    p.ManualOnly,
		}})
		if err := a.ConfirmExposurePlan(c.ID); err != nil {
			t.Fatalf("确认 alpha 失败：%v", err)
		}
		gotCfg, _ := os.ReadFile(cfgPath)
		if !strings.Contains(string(gotCfg), "beta/SKILL.md") || !strings.Contains(string(gotCfg), rootB) {
			t.Fatalf("未保留预览前已存在的 beta 或未选项目索引：%s", string(gotCfg))
		}
		if _, err := os.Stat(filepath.Join(otherIndexDir, "catalog.tsv")); err != nil {
			t.Fatalf("未选项目索引目录被误删：%v", err)
		}
		if claims := a.Model().Records.ProjectClaims; len(claims) != 1 || claims[0].Path != p.CanonicalPath(alphaDir) {
			t.Fatalf("不应将未选 beta 顺带登记：%+v", claims)
		}

		// 2. 无法安全合并（未选中按需技能缺少 projectRoot）：在写扩展、索引、配置、登记前明确拒写。
		l2 := testkit.New(t)
		testkit.SourceHosts(t, l2, "pi")
		root2 := filepath.Join(l2.Home, "proj2")
		a2Dir := filepath.Join(root2, ".agents", "skills", "alpha")
		b2Dir := filepath.Join(root2, ".agents", "skills", "beta")
		testkit.Write(t, filepath.Join(a2Dir, "SKILL.md"), skill("alpha"))
		testkit.Write(t, filepath.Join(b2Dir, "SKILL.md"), skill("beta"))
		cfg2 := filepath.Join(l2.Home, ".pi", "agent", "kitmesh-project-skills.json")
		ext2 := filepath.Join(l2.Home, ".pi", "agent", "extensions", "kitmesh-project-skills", "index.ts")
		idx2 := filepath.Join(support(l2), "project-indexes", "pi")
		badCfg := `{"skills":{"` + filepath.Join(b2Dir, "SKILL.md") + `":"indexed"},"skillMeta":{},"projectIndexes":{}}`
		testkit.Write(t, cfg2, badCfg)

		a2 := app.Open(l2)
		if err := a2.AddProject(root2); err != nil {
			t.Fatal(err)
		}
		reg2Path := filepath.Join(support(l2), "registry.json")
		beforeReg2, _ := os.ReadFile(reg2Path)
		cBad := a2.PreviewExposurePlan("alpha@pi", []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(root2), Dir: p.CanonicalPath(a2Dir)},
			Host:     p.Pi,
			Level:    p.Indexed,
		}})
		if err := a2.ConfirmExposurePlan(cBad.ID); err == nil {
			t.Fatal("缺少归属的未选按需项应拒写")
		}
		if got, _ := os.ReadFile(cfg2); string(got) != badCfg {
			t.Fatalf("拒写时不应改写 Pi 配置：%s", string(got))
		}
		if got, _ := os.ReadFile(reg2Path); !bytes.Equal(got, beforeReg2) {
			t.Fatal("拒写时不应改写登记")
		}
		if _, err := os.Stat(ext2); !os.IsNotExist(err) {
			t.Fatalf("拒写时不应写扩展：%v", err)
		}
		if _, err := os.Stat(idx2); !os.IsNotExist(err) {
			t.Fatalf("拒写时不应写索引：%v", err)
		}
	})

	t.Run("已登记beta实物外改与B索引缺失均不被改A波及", func(t *testing.T) {
		// ① beta 已登记 manualOnly，实物外改为 disabled；重查重选 alpha 必须保持 beta=disabled 且不改 beta 登记。
		l1 := testkit.New(t)
		testkit.SourceHosts(t, l1, "pi")
		rootA := filepath.Join(l1.Home, "A")
		alphaDir := filepath.Join(rootA, ".agents", "skills", "alpha")
		betaDir := filepath.Join(rootA, ".agents", "skills", "beta")
		testkit.Write(t, filepath.Join(alphaDir, "SKILL.md"), skill("alpha"))
		testkit.Write(t, filepath.Join(betaDir, "SKILL.md"), skill("beta"))

		a1 := app.Open(l1)
		if err := a1.AddProject(rootA); err != nil {
			t.Fatal(err)
		}
		cb := a1.PreviewExposurePlan("beta@pi", []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(rootA), Dir: p.CanonicalPath(betaDir)},
			Host:     p.Pi,
			Level:    p.ManualOnly,
		}})
		if err := a1.ConfirmExposurePlan(cb.ID); err != nil {
			t.Fatal(err)
		}
		cfg1 := filepath.Join(l1.Home, ".pi", "agent", "kitmesh-project-skills.json")
		raw1, err := os.ReadFile(cfg1)
		if err != nil {
			t.Fatal(err)
		}
		testkit.Write(t, cfg1, strings.Replace(string(raw1), `"manualOnly"`, `"disabled"`, 1))

		a1.RecheckExposure()
		ca := a1.PreviewExposurePlan("alpha@pi", []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(rootA), Dir: p.CanonicalPath(alphaDir)},
			Host:     p.Pi,
			Level:    p.ManualOnly,
		}})
		if err := a1.ConfirmExposurePlan(ca.ID); err != nil {
			t.Fatalf("改 alpha 失败：%v", err)
		}
		after1, _ := os.ReadFile(cfg1)
		if !strings.Contains(string(after1), `beta/SKILL.md": "disabled"`) {
			t.Fatalf("已登记但实物外改的 beta 被覆盖回旧登记：%s", string(after1))
		}
		// 登记中 beta 仍保持原 manualOnly（未被顺带改写）。
		var betaClaim p.ExposureLevel
		for _, cl := range a1.Model().Records.ProjectClaims {
			if cl.Path == p.CanonicalPath(betaDir) {
				betaClaim = cl.Level
			}
		}
		if betaClaim != p.ManualOnly {
			t.Fatalf("beta 登记被意外改写：%q", betaClaim)
		}

		// ② B 索引记录与 catalog.tsv 已删除，只改 A 不得重建 B 索引，且不清理未选项目的残留索引目录。
		l2 := testkit.New(t)
		testkit.SourceHosts(t, l2, "pi")
		projA := filepath.Join(l2.Home, "A")
		projB := filepath.Join(l2.Home, "B")
		aDir := filepath.Join(projA, ".agents", "skills", "alpha")
		bDir := filepath.Join(projB, ".agents", "skills", "beta")
		testkit.Write(t, filepath.Join(aDir, "SKILL.md"), skill("alpha"))
		testkit.Write(t, filepath.Join(bDir, "SKILL.md"), skill("beta"))

		a2 := app.Open(l2)
		if err := a2.AddProject(projA); err != nil {
			t.Fatal(err)
		}
		if err := a2.AddProject(projB); err != nil {
			t.Fatal(err)
		}
		cB := a2.PreviewExposurePlan("beta@pi", []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(projB), Dir: p.CanonicalPath(bDir)},
			Host:     p.Pi,
			Level:    p.Indexed,
		}})
		if err := a2.ConfirmExposurePlan(cB.ID); err != nil {
			t.Fatal(err)
		}
		// 删除 B 的索引目录与配置中的 projectIndexes 记录，并留一个未选项目残留目录。
		piIdxRoot := filepath.Join(support(l2), "project-indexes", "pi")
		if err := os.RemoveAll(piIdxRoot); err != nil {
			t.Fatal(err)
		}
		leftover := filepath.Join(piIdxRoot, "unselected-leftover")
		testkit.Write(t, filepath.Join(leftover, "catalog.tsv"), "keep\n")
		cfg2 := filepath.Join(l2.Home, ".pi", "agent", "kitmesh-project-skills.json")
		bFile := filepath.Join(bDir, "SKILL.md")
		testkit.Write(t, cfg2, `{"skills":{"`+bFile+`":"indexed"},"skillMeta":{"`+bFile+`":{"name":"beta","projectRoot":"`+projB+`"}},"projectIndexes":{}}`)

		cA := a2.PreviewExposurePlan("alpha@pi", []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(projA), Dir: p.CanonicalPath(aDir)},
			Host:     p.Pi,
			Level:    p.ManualOnly,
		}})
		if err := a2.ConfirmExposurePlan(cA.ID); err != nil {
			t.Fatalf("改 A 失败：%v", err)
		}
		after2, _ := os.ReadFile(cfg2)
		if !strings.Contains(string(after2), `"projectIndexes": {}`) {
			t.Fatalf("改 A 时重建了已删除的 B 索引记录：%s", string(after2))
		}
		if entries, err := os.ReadDir(piIdxRoot); err != nil || len(entries) != 1 || entries[0].Name() != "unselected-leftover" {
			t.Fatalf("改 A 时重建了 B 索引目录或误清了未选残留目录：err=%v entries=%v", err, entries)
		}
	})

	t.Run("Pi队列自身连续写入alpha与beta承接保留", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "pi")
		root := filepath.Join(l.Home, "a")
		var items []p.Selection
		for _, name := range []string{"alpha", "beta"} {
			dir := filepath.Join(root, ".agents", "skills", name)
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill(name))
			items = append(items, p.Selection{
				Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(dir)},
				Host:     p.Pi,
				Level:    p.ManualOnly,
			})
		}
		if err := app.Open(l).AddProject(root); err != nil {
			t.Fatal(err)
		}
		posted := make(chan func(), 8)
		a := app.OpenWithPost(l, func(f func()) { posted <- f })
		defer a.TerminateInFlight()
		(<-posted)()

		r1 := a.PreviewExposurePlan("alpha@pi", items[:1])
		if err := a.ConfirmExposurePlan(r1.ID); err != nil {
			t.Fatal(err)
		}
		pub1 := <-posted
		r2 := a.PreviewExposurePlan("beta@pi", items[1:])
		if err := a.ConfirmExposurePlan(r2.ID); err != nil {
			t.Fatal(err)
		}
		pub2 := <-posted
		pub1()
		pub2()

		cfgPath := filepath.Join(l.Home, ".pi", "agent", "kitmesh-project-skills.json")
		got, err := os.ReadFile(cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(got), "alpha/SKILL.md") || !strings.Contains(string(got), "beta/SKILL.md") {
			t.Fatalf("Pi 队列连续写入应同时保留 alpha 与 beta：%s", string(got))
		}
	})

	t.Run("Codex注释伪停用与删除Pi扩展后Recheck不得误报一致", func(t *testing.T) {
		// 1. Codex: enabled = true # enabled = false
		l1 := testkit.New(t)
		testkit.SourceHosts(t, l1, "codex")
		root1 := filepath.Join(l1.Home, "p")
		alpha1 := filepath.Join(root1, ".agents", "skills", "alpha")
		testkit.Write(t, filepath.Join(alpha1, "SKILL.md"), skill("alpha"))
		a1 := app.Open(l1)
		if err := a1.AddProject(root1); err != nil {
			t.Fatal(err)
		}
		c1 := a1.PreviewExposurePlan("alpha@codex", []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(root1), Dir: p.CanonicalPath(alpha1)},
			Host:     p.Codex,
			Level:    p.Disabled,
		}})
		if err := a1.ConfirmExposurePlan(c1.ID); err != nil {
			t.Fatal(err)
		}
		codexCfg := filepath.Join(l1.Home, ".codex", "config.toml")
		raw, err := os.ReadFile(codexCfg)
		if err != nil {
			t.Fatal(err)
		}
		testkit.Write(t, codexCfg, strings.Replace(string(raw), "enabled = false", "enabled = true # enabled = false", 1))
		a1.RecheckExposure()
		if s := strings.Join(a1.Model().ExposureReport.RecheckSummary, " "); strings.Contains(s, "无需重复") {
			t.Fatalf("Codex 注释伪停用被误报一致：%s", s)
		}

		// 2. Pi: 删除扩展文件 index.ts 后不得误报一致。
		l2 := testkit.New(t)
		testkit.SourceHosts(t, l2, "pi")
		root2 := filepath.Join(l2.Home, "p")
		alpha2 := filepath.Join(root2, ".agents", "skills", "alpha")
		testkit.Write(t, filepath.Join(alpha2, "SKILL.md"), skill("alpha"))
		a2 := app.Open(l2)
		if err := a2.AddProject(root2); err != nil {
			t.Fatal(err)
		}
		c2 := a2.PreviewExposurePlan("alpha@pi", []p.Selection{{
			Location: p.Location{Workspace: p.CanonicalPath(root2), Dir: p.CanonicalPath(alpha2)},
			Host:     p.Pi,
			Level:    p.ManualOnly,
		}})
		if err := a2.ConfirmExposurePlan(c2.ID); err != nil {
			t.Fatal(err)
		}
		extPath := filepath.Join(l2.Home, ".pi", "agent", "extensions", "kitmesh-project-skills", "index.ts")
		if err := os.Remove(extPath); err != nil {
			t.Fatal(err)
		}
		a2.RecheckExposure()
		if s := strings.Join(a2.Model().ExposureReport.RecheckSummary, " "); strings.Contains(s, "无需重复") {
			t.Fatalf("Pi 扩展被删后被误报一致：%s", s)
		}
	})
}
