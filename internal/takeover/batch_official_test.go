package takeover_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/audit"
	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/takeover"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

type officialRecording struct {
	p.MagpieCLI
	calls   []string
	blocked string
}

func (c *officialRecording) Remove(name string) error {
	c.calls = append(c.calls, name+":rm")
	return c.MagpieCLI.Remove(name)
}

func (c *officialRecording) SetAgents(name string, agents []string) error {
	c.calls = append(c.calls, name+":"+strings.Join(agents, ","))
	if name == c.blocked {
		return c.MagpieCLI.SetAgents(name+"-missing", agents)
	}
	return c.MagpieCLI.SetAgents(name, agents)
}

func TestBatchS2S4S8S13S14S16Official(t *testing.T) {
	exe := os.Getenv("KITMESH_TEST_OFFICIAL_MAGPIE")
	if exe == "" {
		t.Skip("设置 KITMESH_TEST_OFFICIAL_MAGPIE 运行隔离官方进程")
	}
	l := testkit.New(t)
	l.ConfigDir = filepath.Join(l.Home, ".config")
	testkit.SourceHosts(t, l, "claude", "codex", "pi", "agy", "cursor")
	cli := takeover.MagpieCLI{Locations: l, Executable: exe}
	command := &officialRecording{MagpieCLI: cli}
	support := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	manifest := filepath.Join(l.ConfigDir, "magpie", "library.json")
	library := filepath.Join(filepath.Dir(manifest), "library", "skills")
	hosts := []p.Host{p.Claude, p.Codex, p.Pi, p.Antigravity}
	fixtures := []struct {
		name   string
		agents []string
		hosts  []p.Host
	}{
		{"alpha", []string{"claude", "codex", "pi", "agy"}, hosts},
		{"beta", []string{"pi", "cursor", "codex", "claude"}, []p.Host{p.Codex}},
		{"known", []string{"codex"}, []p.Host{p.Codex}},
		{"manual", []string{"claude"}, []p.Host{p.Claude}},
	}
	rows := make([]map[string]any, 0, len(fixtures))
	chosen := p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{"ghost-skill": {p.Codex}}}
	for _, f := range fixtures {
		extra := ""
		if f.name == "manual" {
			extra = "disable-model-invocation: true\n"
		}
		body := "---\nname: " + f.name + "\ndescription: 官方隔离样本\n" + extra + "---\n独有正文\n"
		dir := filepath.Join(library, f.name)
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), body)
		testkit.Write(t, filepath.Join(dir, "refs", "resource.txt"), f.name)
		row := map[string]any{"name": f.name, "agents": []string{}}
		if f.name == "known" {
			row["source"] = map[string]string{"kind": "github", "repo": "demo/tools", "path": "known"}
		}
		rows = append(rows, row)
		chosen.Hosts[p.DistributionID(f.name)] = f.hosts
	}
	raw, err := json.Marshal(map[string]any{"skills": rows})
	ok(t, err)
	testkit.Write(t, manifest, string(raw))
	for _, f := range fixtures {
		ok(t, cli.SetAgents(f.name, f.agents))
	}
	cursor := filepath.Join(l.Home, ".cursor", "skills", "beta")
	if _, err := os.Lstat(cursor); os.IsNotExist(err) {
		link(t, filepath.Join(library, "beta"), cursor)
	} else {
		ok(t, err)
	}
	var seeded map[string]json.RawMessage
	ok(t, json.Unmarshal(bytesAt(t, manifest), &seeded))
	var skills []json.RawMessage
	ok(t, json.Unmarshal(seeded["skills"], &skills))
	skills = append(skills, json.RawMessage(`{"name":"ghost-skill","agents":["codex"]}`))
	seeded["skills"], err = json.Marshal(skills)
	ok(t, err)
	raw, err = json.Marshal(seeded)
	ok(t, err)
	testkit.Write(t, manifest, string(raw))
	out, err := cli.Library()
	ok(t, err)
	if !strings.Contains(out, "alpha →") || !strings.Contains(out, "ghost-skill →") {
		t.Fatalf("官方进程没有读取本次隔离清单：%s", out)
	}
	take := takeover.New(l, support, command, nil, nil)
	scope, err := take.Preview(chosen)
	ok(t, err)
	betaKeep := filepath.Join(l.Home, ".claude", "skills", "beta")
	betaBefore := bytesAt(t, filepath.Join(betaKeep, "SKILL.md"))
	batch, err := take.Start(scope)
	ok(t, err)
	if batch.Status != p.BatchCompleted {
		t.Fatalf("批次未收口：%+v", batch.Skills)
	}
	details, err := take.Details(batch.BatchID)
	ok(t, err)
	if details.SucceededCount != 4 || details.FailedCount != 1 || len(command.calls) != 4 {
		t.Fatalf("真实隔离批次没有得到 4/1：%+v %v", details, command.calls)
	}
	for _, f := range fixtures {
		d := named(t, batch, p.DistributionID(f.name))
		if d.Phase != p.PhaseCompleted || !strings.HasPrefix(d.BackupSourcePath, batch.BackupDirectory+string(os.PathSeparator)) ||
			string(bytesAt(t, filepath.Join(d.BackupSourcePath, "refs", "resource.txt"))) != f.name {
			t.Fatalf("缺少完成记录或原树备份：%+v", d)
		}
		assertInstalled(t, l, d, f.hosts...)
	}
	ghost := named(t, batch, "ghost-skill")
	if ghost.Phase != p.PhaseFailed || !strings.Contains(ghost.FailureReason, filepath.Join(library, "ghost-skill", "SKILL.md")) ||
		!strings.Contains(ghost.FailureReason, "重新预览") {
		t.Fatalf("缺失项无法定位或处理：%+v", ghost)
	}
	ok(t, json.Unmarshal(bytesAt(t, manifest), &seeded))
	var remaining []struct {
		Name   string
		Agents []string
	}
	ok(t, json.Unmarshal(seeded["skills"], &remaining))
	if len(remaining) != 2 {
		t.Fatalf("原分发剩余记录有误：%+v", remaining)
	}
	for _, row := range remaining {
		switch row.Name {
		case "ghost-skill":
			if !slices.Equal(row.Agents, []string{"codex"}) {
				t.Fatalf("ghost 原名单被改变：%v", row.Agents)
			}
		case "beta":
			if !slices.Equal(slices.Sorted(slices.Values(row.Agents)), []string{"claude", "cursor", "pi"}) {
				t.Fatalf("非选中名单被改变：%v", row.Agents)
			}
		default:
			t.Fatalf("仍在 Magpie 分发：%+v", row)
		}
	}
	if !slices.Equal(betaBefore, bytesAt(t, filepath.Join(betaKeep, "SKILL.md"))) {
		t.Fatal("未选的 Claude Code 入口被修改")
	}
	h, err := audit.New(l).History()
	ok(t, err)
	if len(h.Items) != 1 || h.Items[0].Outcome != "partial" || h.Items[0].Takeover == nil {
		t.Fatalf("历史未记录真实部分结果：%+v", h)
	}
	summary := h.Items[0].Takeover
	if summary.Succeeded != 4 || summary.Failed != 1 || summary.IsUndo || summary.ToolName != "Magpie" ||
		summary.BackupPath != batch.BackupDirectory {
		t.Fatalf("历史摘要与原批不符：%+v", summary)
	}
	reopen := takeover.New(l, support, command, nil, nil)
	current, err := reopen.Current()
	ok(t, err)
	known := named(t, current, "known")
	if known.GitHubRepository != "demo/tools" || known.GitHubFile != "known/SKILL.md" || known.OriginalSourcePath == "" {
		t.Fatalf("重开丢失声明来源事实：%+v", known)
	}
	records, err := registry.New(l).Load()
	ok(t, err)
	scan := discovery.Scan(discovery.Roots(l.Home), records.Originals)
	evidence := identity.ReadEvidence(l, scan, records)
	if len(evidence.Completed) != 4 {
		t.Fatalf("未完成项进入目录归因或完成项丢失：%+v", evidence.Completed)
	}
	link := evidence.Associations[known.RelocatedSourcePath]
	if link.Repository != "demo/tools" || link.File != "known/SKILL.md" || link.Revision != "" || link.MatchesContent {
		t.Fatalf("同正文或声明来源误授更新资格：%+v", link)
	}
	again, err := reopen.Start(scope)
	ok(t, err)
	if again.BatchID != current.BatchID || len(command.calls) != 4 {
		t.Fatalf("真实官方进程被重复执行：%+v %v", again, command.calls)
	}
	t.Logf("官方 Magpie 隔离读回 %s，批次 %s，4 完成 / 1 未接管，4 次写命令", exe, batch.BatchID)

	t.Run("S4S11S15S16Undo", func(t *testing.T) {
		undoOfficialBatch(t, l, support, manifest, command, batch, fixtures[0].hosts)
	})
}

func (c *officialRecording) TakeOver(name string) error {
	c.calls = append(c.calls, name+":take-over")
	return c.MagpieCLI.TakeOver(name)
}

func undoOfficialBatch(t *testing.T, l p.Locations, support, manifest string, command *officialRecording, batch p.Batch, hosts []p.Host) {
	t.Helper()
	entry := func(host, name string) string { return filepath.Join(l.Home, host, name) }
	beta := entry(".codex/skills", "beta")
	cursor := entry(".cursor/skills", "beta")
	kept := bytesAt(t, filepath.Join(cursor, "SKILL.md"))
	marker := filepath.Join(beta, ".kitmesh-managed.json")
	journal := filepath.Join(support, "magpie-takeover-journal.json")
	rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
	if len(bytesAt(t, rule)) == 0 {
		t.Fatal("撤销前缺少 Antigravity 指引")
	}
	saveOfficialUndoEvidence(t, batch, "01-partial", support, manifest)
	command.blocked = "beta"
	take := takeover.New(l, support, command, nil, nil)
	blocked, err := take.Undo(batch.BatchID)
	if err == nil || blocked.Status != p.BatchUndoing || !strings.Contains(named(t, blocked, "beta").FailureReason, "beta-missing") {
		t.Fatalf("官方失败后缺少受阻结果：%+v %v", blocked, err)
	}
	info, err := os.Stat(marker)
	ok(t, err)
	t.Logf("%s/%s：批次 %s，原位标记 %s 权限 %v，受阻原因 %s", runtime.GOOS, runtime.GOARCH, batch.BatchID, marker, info.Mode(), named(t, blocked, "beta").FailureReason)
	h, err := audit.New(l).History()
	ok(t, err)
	if len(h.Items) != 1 || h.Items[0].Takeover.IsUndo || named(t, blocked, "alpha").Phase != p.PhaseUndone {
		t.Fatalf("受阻仍记成功或健康项未恢复：%+v %+v", h, blocked)
	}
	saveOfficialUndoEvidence(t, batch, "02-blocked", support, manifest)
	reopened := takeover.New(l, support, command, nil, nil)
	before := bytesAt(t, journal)
	current, err := reopened.Current()
	ok(t, err)
	if current.BatchID != batch.BatchID || current.Status != p.BatchUndoing || !slices.Equal(before, bytesAt(t, journal)) {
		t.Fatalf("重开改变原批：%+v", current)
	}
	command.blocked = ""
	count := len(command.calls)
	done, err := reopened.Undo(batch.BatchID)
	ok(t, err)
	if done.Status != p.BatchUndone || len(command.calls) != count+1 || !slices.Equal(kept, bytesAt(t, filepath.Join(cursor, "SKILL.md"))) {
		t.Fatalf("续撤重放已恢复项或修改 Cursor：%+v %v", done, command.calls)
	}

	alphaRoots := []string{".claude/skills", ".codex/skills", ".pi/agent/skills", ".gemini/config/skills"}
	if len(hosts) != len(alphaRoots) {
		t.Fatal(hosts)
	}
	for i, root := range alphaRoots {
		path := entry(root, "alpha")
		if hosts[i] == p.Antigravity {
			if !strings.Contains(string(bytesAt(t, filepath.Join(path, ".magpie-library"))), string(named(t, done, "alpha").OriginalSourcePath)) ||
				!slices.Equal(bytesAt(t, filepath.Join(path, "SKILL.md")), bytesAt(t, filepath.Join(named(t, done, "alpha").BackupSourcePath, "SKILL.md"))) {
				t.Fatal("官方 Antigravity 实体副本无法核实")
			}
			absent(t, filepath.Join(path, ".kitmesh-managed.json"))
		} else {
			assertOriginal(t, named(t, done, "alpha"), path)
		}
		if string(bytesAt(t, filepath.Join(path, "refs", "resource.txt"))) != "alpha" {
			t.Fatal(path)
		}
		info, err := os.Lstat(path)
		ok(t, err)
		t.Logf("原分发 %s 恢复到 %s，权限 %v", hosts[i], path, info.Mode())
		catalog := filepath.Join(l.Home, root, "kitmesh-skill-index", "catalog.tsv")
		if strings.Contains(string(bytesAt(t, catalog)), "\nalpha\t") {
			t.Fatal(catalog, hosts[i])
		}
	}
	assertOriginal(t, named(t, done, "beta"), beta)
	assertOriginal(t, named(t, done, "manual"), entry(".claude/skills", "manual"))
	if !strings.Contains(string(bytesAt(t, filepath.Join(entry(".claude/skills", "manual"), "SKILL.md"))), "disable-model-invocation: true") {
		t.Fatal("仅手动用法丢失")
	}
	if data, err := os.ReadFile(rule); err == nil && len(data) > 0 {
		t.Fatalf("末位 Antigravity 指引仍在：%s", data)
	} else if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var inventory struct {
		Skills []struct {
			Name   string
			Agents []string
		}
	}
	ok(t, json.Unmarshal(bytesAt(t, manifest), &inventory))
	for _, want := range batch.Skills {
		i := slices.IndexFunc(inventory.Skills, func(row struct {
			Name   string
			Agents []string
		}) bool {
			return row.Name == string(want.SkillName)
		})
		if i < 0 || !slices.Equal(slices.Sorted(slices.Values(inventory.Skills[i].Agents)), slices.Sorted(slices.Values(want.OriginalAgents))) {
			t.Fatalf("未恢复原名单 %s：%+v", want.SkillName, inventory)
		}
	}
	records, err := registry.New(l).Load()
	ok(t, err)
	if len(records.Managed)+len(records.Claims)+len(records.Originals) != 0 {
		t.Fatalf("仍有批内登记：%+v", records)
	}
	assertUndoHistory(t, l, batch, 4)
	saveOfficialUndoEvidence(t, batch, "03-undone", support, manifest)
	if dir := os.Getenv("KITMESH_TEST_UNDO_EVIDENCE"); dir != "" {
		ok(t, os.CopyFS(filepath.Join(dir, string(batch.BatchID), "backups"), os.DirFS(batch.BackupDirectory)))
	}
	t.Logf("同批 %s：原名单和正文已恢复，Cursor 内容保留，批内登记 0，撤销成功记录 1", batch.BatchID)
}

func saveOfficialUndoEvidence(t *testing.T, batch p.Batch, stage, support, manifest string) {
	t.Helper()
	dir := os.Getenv("KITMESH_TEST_UNDO_EVIDENCE")
	if dir == "" {
		return
	}
	dir = filepath.Join(dir, string(batch.BatchID), stage)
	for _, path := range []string{filepath.Join(support, "magpie-takeover-journal.json"), filepath.Join(support, "registry.json"),
		filepath.Join(support, "audit-history.json"), manifest} {
		testkit.Write(t, filepath.Join(dir, filepath.Base(path)), string(bytesAt(t, path)))
	}
}
