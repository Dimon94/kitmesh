package takeover_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/audit"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/takeover"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func reopened(x fixture) *takeover.Takeover {
	return takeover.New(x.Locations, filepath.Dir(x.Journal), x.writer, registry.New(x.Locations), nil)
}

func named(t *testing.T, batch p.Batch, name p.DistributionID) p.Distribution {
	t.Helper()
	for _, d := range batch.Skills {
		if d.SkillName == name {
			return d
		}
	}
	t.Fatalf("批次 %s 缺少 %s", batch.BatchID, name)
	return p.Distribution{}
}

func assertInstalled(t *testing.T, loc p.Locations, d p.Distribution, hosts ...p.Host) {
	t.Helper()
	records, err := registry.New(loc).Load()
	ok(t, err)
	project := projection.New(loc, "")
	targets, _ := project.ClaimTargets(records)
	for _, host := range hosts {
		index := slices.IndexFunc(targets, func(target p.InstallTarget) bool {
			return target.Claim.ID.Source == d.ManagedSourceKey && target.Claim.Host == host
		})
		if index < 0 {
			t.Fatalf("找不到 %s 的 %s 主张：%+v", d.SkillName, host, records.Claims)
		}
		read := project.InspectInstallation(targets[index])
		if read.Entry != p.Verified || read.Index != p.Verified && read.Index != p.NotApplicable ||
			read.Rule != p.Verified && read.Rule != p.NotApplicable {
			t.Fatalf("%s 未完整安装：%+v", host, read)
		}
	}
}

func TestBatchS9OldCheckpoints(t *testing.T) {
	for _, phase := range []p.DistributionPhase{p.PhasePlanned, p.PhaseOriginalSecured, p.PhaseLegacyRevoked, p.PhaseProjectionInstalled, "commandApplied"} {
		t.Run(string(phase), func(t *testing.T) {
			x := sample(t, nil)
			seed := phase
			if phase == "commandApplied" {
				seed = p.PhaseOriginalSecured
			}
			x.Checkpoint(t, seed)
			if phase == p.PhasePlanned {
				raw := strings.Replace(string(bytesAt(t, x.Journal)), `"status":"interrupted"`, `"status":"running"`, 1)
				testkit.Write(t, x.Journal, raw)
			}
			entry := filepath.Join(x.Locations.Home, ".claude", "skills", "manual")
			if phase == "commandApplied" {
				ok(t, x.CLIAdapter.SetAgents("manual", []string{"cursor"}))
			}
			journal, manifest := bytesAt(t, x.Journal), bytesAt(t, x.Manifest)
			register := filepath.Join(filepath.Dir(x.Journal), "registry.json")
			registryBefore := bytesAt(t, register)
			var markerBefore os.FileInfo
			if phase == p.PhaseProjectionInstalled {
				path := filepath.Join(entry, ".kitmesh-managed.json")
				markerBefore, _ = os.Stat(path)
				if markerBefore == nil {
					t.Fatal("缺少旧投影标记")
				}
			}
			engine := reopened(x)
			current, err := engine.Current()
			ok(t, err)
			if current.BatchID != "legacy" || current.Status != p.BatchInterrupted || named(t, current, "manual").Phase != seed ||
				!slices.Equal(journal, bytesAt(t, x.Journal)) || !slices.Equal(manifest, bytesAt(t, x.Manifest)) ||
				!slices.Equal(registryBefore, bytesAt(t, register)) {
				t.Fatalf("读取改变现场或丢失检查点：%+v", current)
			}
			first, err := engine.Resume(current.BatchID)
			ok(t, err)
			d := named(t, first, "manual")
			if first.Status != p.BatchCompleted || d.Phase != p.PhaseCompleted {
				t.Fatalf("未完成旧批次：%+v", first)
			}
			assertInstalled(t, x.Locations, d, p.Claude)
			if markerBefore != nil {
				marker, err := os.Stat(filepath.Join(entry, ".kitmesh-managed.json"))
				ok(t, err)
				if !os.SameFile(markerBefore, marker) {
					t.Fatal("旧投影标记被重装")
				}
			}
			calls, err := os.ReadFile(x.Calls)
			if !errors.Is(err, os.ErrNotExist) {
				ok(t, err)
			}
			wantCalls := 0
			if phase == p.PhasePlanned || phase == p.PhaseOriginalSecured || phase == "commandApplied" {
				wantCalls = 1
			}
			if got := strings.Count(string(calls), "agents manual"); got != wantCalls {
				t.Fatalf("停发次数 %d，预期 %d：%s", got, wantCalls, calls)
			}
			done := bytesAt(t, x.Journal)
			second, err := reopened(x).Resume(current.BatchID)
			ok(t, err)
			if second.Status != p.BatchCompleted || !slices.Equal(done, bytesAt(t, x.Journal)) {
				t.Fatalf("再次继续重写批次：%+v", second)
			}
			h, err := audit.New(x.Locations).History()
			ok(t, err)
			if len(h.Items) != 1 {
				t.Fatalf("历史追加次数错误：%+v", h)
			}
		})
	}
}

func TestBatchS11S12UndoingAndDamagedJournal(t *testing.T) {
	x := sample(t, nil)
	scope, _ := x.preview("manual", p.Claude)
	x.Checkpoint(t, p.PhaseCompleted)
	before := bytesAt(t, x.Journal)
	engine := reopened(x)
	batch, err := engine.Current()
	ok(t, err)
	d := named(t, batch, "manual")
	ok(t, os.Remove(filepath.Join(d.BackupSourcePath, "SKILL.md")))
	if batch.Status != p.BatchUndoing || d.OriginalSourcePath == "" || len(d.OriginalAgents) != 2 || d.OriginalContentSHA256 == "" {
		t.Fatalf("撤销批次缺少恢复依据：%+v", batch)
	}
	if _, err := engine.Resume(batch.BatchID); err == nil {
		t.Fatal("续撤批次获准继续正向")
	}
	if _, err := engine.Start(scope); err == nil {
		t.Fatal("续撤批次获准启动新批")
	}
	if !slices.Equal(before, bytesAt(t, x.Journal)) {
		t.Fatal("拒绝时覆盖了旧账本")
	}
	testkit.Write(t, x.Journal, "{\"status\":\"interrupted\"}")
	if _, err := engine.Current(); err == nil {
		t.Fatal("损坏账本被当空批")
	}
	if _, err := engine.Start(scope); err == nil {
		t.Fatal("损坏账本可覆盖")
	}
	if !json.Valid(bytesAt(t, x.Journal)) || string(bytesAt(t, x.Journal)) != "{\"status\":\"interrupted\"}" {
		t.Fatal("损坏账本被改写")
	}
}

func TestBatchS2S3S15RepeatAndHistoryFailure(t *testing.T) {
	x := sample(t, nil)
	support := filepath.Dir(x.Journal)
	rpath := filepath.Join(support, "registry.json")
	raw := string(bytesAt(t, rpath))
	raw = strings.Replace(raw, `"directorySlug":"sample"`, `"directorySlug":"sample","githubUpstream":{"repository":"first/tools","file":"sample/SKILL.md","revision":"0123456789012345678901234567890123456789","historical":false,"matchesContent":true}`, 1)
	testkit.Write(t, rpath, raw)
	selection := p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{
		"sample": {p.Codex}, "off": {p.Codex}, "manual": {p.Claude},
		"sample-other": {p.Codex},
	}}
	scope, err := x.Preview(selection)
	ok(t, err)
	original := filepath.Join(filepath.Dir(x.First), "manual", "SKILL.md")
	testkit.Write(t, original, string(bytesAt(t, original))+"新的原件内容\n")
	if _, err := x.Start(scope); err == nil {
		t.Fatal("原内容变化后旧确认仍能开始")
	}
	absent(t, x.Journal)
	absent(t, x.Calls)

	delete(selection.Hosts, "sample-other")
	x.manifest(func(rows []map[string]any) []map[string]any {
		return append(rows, map[string]any{"name": "unknown", "agents": []string{"codex"}, "bundle": "unverified"})
	})
	selection.Hosts["unknown"] = []p.Host{p.Codex}
	scope, err = x.Preview(selection)
	ok(t, err)
	ok(t, os.MkdirAll(filepath.Join(support, "audit-history.json"), 0755))
	batch, err := x.Start(scope)
	var historyErr *takeover.HistoryError
	if !errors.As(err, &historyErr) || batch.Status != p.BatchCompleted {
		t.Fatalf("历史失败污染批次：%+v %v", batch, err)
	}
	result, err := reopened(x).Details(batch.BatchID)
	ok(t, err)
	if result.SucceededCount != 1 || result.FailedCount != 1 || result.Disabled != 2 || result.Unselected != 1 ||
		result.HistoryFailure == "" || len(result.Skipped["unknown"]) != 1 || result.Skipped["unknown"][0].Host != p.Codex {
		t.Fatalf("原记录计数或宿主明细有误：%+v", result)
	}
	assertInstalled(t, x.Locations, named(t, batch, "manual"), p.Claude)
	originalLink, err := os.Readlink(x.Target)
	ok(t, err)
	current, err := reopened(x).Current()
	ok(t, err)
	if current.BatchID != batch.BatchID || named(t, current, "sample").Phase != p.PhaseFailed {
		t.Fatalf("重开丢失停用结果：%+v", current)
	}
	done, calls := bytesAt(t, x.Journal), bytesAt(t, x.Calls)
	again, err := reopened(x).Start(scope)
	ok(t, err)
	if again.BatchID != batch.BatchID || !slices.Equal(done, bytesAt(t, x.Journal)) ||
		!slices.Equal(calls, bytesAt(t, x.Calls)) || strings.Count(string(calls), "agents manual") != 1 ||
		originalLink == "" {
		t.Fatalf("重复确认改写了现场：%+v %s", again, calls)
	}
	d := named(t, batch, "manual")
	// #269 正向核实现存的真实登记、投影与留存名单。
	markerPath := filepath.Join(x.Locations.Home, ".claude", "skills", "manual", ".kitmesh-managed.json")
	marker, err := os.Stat(markerPath)
	ok(t, err)
	_, err = x.Revoke(p.MagpieItem{Distribution: withPhase(d, p.PhaseLegacyRevoked)}, nil)
	ok(t, err)
	after, err := os.Stat(markerPath)
	ok(t, err)
	if !os.SameFile(marker, after) || !slices.Equal(calls, bytesAt(t, x.Calls)) {
		t.Fatal("核实现有投影时重放停发或重装")
	}
}

func withPhase(d p.Distribution, phase p.DistributionPhase) p.Distribution {
	d.Phase = phase
	return d
}

func TestBatchS5OldFailedResidual(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		name := "verified"
		if conflict {
			name = "conflict"
		}
		t.Run(name, func(t *testing.T) {
			x := sample(t, nil)
			x.Checkpoint(t, p.PhaseLegacyRevoked)
			original := filepath.Join(filepath.Dir(x.First), "manual")
			entry := filepath.Join(x.Locations.Home, ".claude", "skills", "manual")
			shared := filepath.Join(x.Locations.Home, ".agents", "skills", "manual")
			link(t, original, shared)
			target := original
			if conflict {
				target = x.Second
			}
			link(t, target, entry)
			var batch p.Batch
			ok(t, json.Unmarshal(bytesAt(t, x.Journal), &batch))
			batch.Status = p.BatchCompleted
			batch.Skills[0].Phase = p.PhaseFailed
			batch.Skills[0].FailureReason = "Claude Code 旧入口仍存在：" + entry
			raw, err := json.Marshal(batch)
			ok(t, err)
			testkit.Write(t, x.Journal, string(raw))
			recovered, err := x.Resume(batch.BatchID)
			ok(t, err)
			d := named(t, recovered, "manual")
			if conflict {
				got, err := os.Readlink(entry)
				ok(t, err)
				if d.Phase != p.PhaseFailed || got != target || !strings.Contains(d.FailureReason, entry) {
					t.Fatalf("异源占位被放行：%+v %s", d, got)
				}
			} else {
				if d.Phase != p.PhaseCompleted {
					t.Fatalf("已停发的旧残链未续办：%+v", d)
				}
				assertInstalled(t, x.Locations, d, p.Claude)
			}
			got, err := os.Readlink(shared)
			ok(t, err)
			if got != original {
				t.Fatalf("共享读者已改变：%s", got)
			}
			absent(t, x.Calls)
		})
	}
}

type beforeAgents struct {
	p.MagpieCLI
	once func() error
}

func (c *beforeAgents) SetAgents(name string, agents []string) error {
	if name == "sample" && c.once != nil {
		fail := c.once
		c.once = nil
		return fail()
	}
	return c.MagpieCLI.SetAgents(name, agents)
}

func TestBatchS6S7GroupWaitsForAllRecords(t *testing.T) {
	x := sample(t, func(cli takeover.MagpieCLI) p.MagpieCLI {
		return &beforeAgents{MagpieCLI: cli, once: func() error { return errors.New("原 Codex 停发暂时受限") }}
	})
	ok(t, os.Remove(filepath.Join(filepath.Dir(x.Journal), "registry.json")))
	selection := p.MagpieSelection{
		Hosts:   map[p.DistributionID][]p.Host{"sample": {p.Codex}, "sample-other": {p.Claude}, "manual": {p.Claude}},
		Sources: map[p.GroupID]p.CanonicalPath{"sample": p.CanonicalPath(x.Second)},
	}
	unset := selection
	unset.Sources = nil
	noSelection, err := x.Preview(unset)
	ok(t, err)
	if _, err := x.Start(noSelection); err == nil {
		t.Fatal("未选同名来源获准写入")
	}
	absent(t, x.Journal)
	approved, err := x.Preview(selection)
	ok(t, err)
	partial, err := x.Start(approved)
	ok(t, err)
	failed := named(t, partial, "sample")
	candidate := named(t, partial, "sample-other")
	if partial.Status != p.BatchInterrupted || failed.Phase != p.PhaseOriginalSecured || !strings.Contains(failed.FailureReason, "暂时受限") ||
		candidate.Phase != p.PhaseOriginalSecured || len(candidate.GroupHosts) != 2 {
		t.Fatalf("同名组尚未保全或错误放行：%+v", partial)
	}
	manual := named(t, partial, "manual")
	if manual.Phase != p.PhaseCompleted {
		t.Fatalf("同名组失败阻断了独立项：%+v", manual)
	}
	assertInstalled(t, x.Locations, manual, p.Claude)
	manualMarker := filepath.Join(x.Locations.Home, ".claude", "skills", "manual", ".kitmesh-managed.json")
	marker, err := os.Stat(manualMarker)
	ok(t, err)
	absent(t, filepath.Join(x.Locations.Home, ".claude", "skills", "sample"))
	reopen := reopened(x)
	current, err := reopen.Current()
	ok(t, err)
	if !strings.Contains(named(t, current, "sample").FailureReason, "暂时受限") || named(t, current, "sample-other").RelocatedSourcePath == "" {
		t.Fatalf("重开丢失冲突或候选：%+v", current)
	}
	index := filepath.Join(x.Locations.Home, ".claude", "skills", "kitmesh-skill-index")
	testkit.Write(t, index, "外部索引占位")
	pending, err := reopen.Resume(current.BatchID)
	ok(t, err)
	if pending.Status != p.BatchInterrupted || !strings.Contains(named(t, pending, "sample-other").FailureReason, "kitmesh-skill-index") {
		t.Fatalf("同名组索引缺口未阻断：%+v", pending)
	}
	ok(t, os.Remove(index))
	end, err := reopened(x).Resume(current.BatchID)
	ok(t, err)
	active := named(t, end, "sample-other")
	if end.Status != p.BatchCompleted || active.Phase != p.PhaseCompleted || named(t, end, "sample").Phase != p.PhaseCompleted {
		t.Fatalf("组内目标未全部交出：%+v", end)
	}
	assertInstalled(t, x.Locations, active, p.Claude, p.Codex)
	for _, root := range []string{".claude", ".codex"} {
		dir := filepath.Join(x.Locations.Home, root, "skills", "sample")
		if string(bytesAt(t, filepath.Join(dir, "resource.txt"))) != "second" {
			t.Fatalf("宿主安装了未选候选：%s", dir)
		}
	}
	r := registry.New(x.Locations)
	_, err = r.Load()
	ok(t, err)
	options, err := r.MagpieOptions(p.SkillID{Source: active.ManagedSourceKey})
	ok(t, err)
	if len(options) != 2 || options[0].Repository != "first/tools" || options[1].Repository != "second/tools" || options[1].File != "sample/SKILL.md" {
		t.Fatalf("同名候选和仓库事实丢失：%+v", options)
	}
	h, err := audit.New(x.Locations).History()
	ok(t, err)
	if len(h.Items) != 1 || h.Items[0].Takeover.Succeeded != 3 {
		t.Fatalf("同名组没有按原分发记录计数：%+v", h)
	}
	calls := string(bytesAt(t, x.Calls))
	markerAfter, err := os.Stat(manualMarker)
	ok(t, err)
	if strings.Count(calls, "agents manual") != 1 || !os.SameFile(marker, markerAfter) {
		t.Fatalf("续办重放了已完成的独立项：%s", calls)
	}
}

type commitHook struct {
	*registry.Registry
	before func()
	after  func()
	calls  int
}

func (r *commitHook) Commit(change registry.Change) (p.Records, error) {
	r.calls++
	if r.before != nil {
		r.before()
		r.before = nil
	}
	out, err := r.Registry.Commit(change)
	if err == nil && r.after != nil {
		r.after()
		r.after = nil
	}
	return out, err
}

func TestBatchS10RegistryDriftAndInstallGap(t *testing.T) {
	x := sample(t, nil)
	dir := filepath.Dir(x.Journal)
	x.Checkpoint(t, p.PhaseLegacyRevoked)
	entry := filepath.Join(x.Locations.Home, ".claude", "skills", "manual")
	path := filepath.Join(dir, "registry.json")
	reg := &commitHook{Registry: registry.New(x.Locations)}
	reg.before = func() {
		raw := bytesAt(t, path)
		testkit.Write(t, path, strings.Replace(string(raw), `"schemaVersion":3`, `"schemaVersion":3,"unrelated":"preserve"`, 1))
	}
	engine := takeover.New(x.Locations, dir, x.writer, reg, nil)
	drift, err := engine.Resume("legacy")
	ok(t, err)
	if d := named(t, drift, "manual"); drift.Status != p.BatchInterrupted || d.Phase != p.PhaseLegacyRevoked ||
		!strings.Contains(d.FailureReason, "登记尚未确认") || reg.calls != 1 {
		t.Fatalf("登记漂移被误报为完成：%+v", drift)
	}
	absent(t, entry)
	reg.after = func() { testkit.Write(t, entry, "外部占位") }
	blocked, err := engine.Resume("legacy")
	ok(t, err)
	d := named(t, blocked, "manual")
	if blocked.Status != p.BatchInterrupted || d.ManagedSourceKey == "" || d.Phase != p.PhaseLegacyRevoked ||
		string(bytesAt(t, entry)) != "外部占位" || reg.calls != 2 {
		t.Fatalf("登记后入口受阻的现场被误覆盖：%+v", blocked)
	}
	registryBefore := bytesAt(t, path)
	ok(t, os.Remove(entry))
	complete, err := engine.Resume("legacy")
	ok(t, err)
	if complete.Status != p.BatchCompleted || reg.calls != 2 || !slices.Equal(registryBefore, bytesAt(t, path)) ||
		!strings.Contains(string(registryBefore), "unrelated") {
		t.Fatalf("续办重复提交或丢失无关字段：%+v", complete)
	}
	assertInstalled(t, x.Locations, named(t, complete, "manual"), p.Claude)
	absent(t, x.Calls)
}

func TestBatchS10IndexBeforeRule(t *testing.T) {
	x := sample(t, nil)
	x.Checkpoint(t, p.PhaseLegacyRevoked)
	testkit.SourceHosts(t, x.Locations, "agy")
	var batch p.Batch
	ok(t, json.Unmarshal(bytesAt(t, x.Journal), &batch))
	d := &batch.Skills[0]
	d.RevokedHosts, d.RevokedAgentNames, d.OriginalAgents = []p.Host{p.Antigravity}, []string{"agy"}, []string{"cursor", "agy"}
	d.DefaultLevel = p.Indexed
	raw, err := json.Marshal(batch)
	ok(t, err)
	testkit.Write(t, x.Journal, string(raw))
	root := filepath.Join(x.Locations.Home, ".gemini", "config", "skills")
	index := filepath.Join(root, "kitmesh-skill-index")
	marker := filepath.Join(root, "manual", ".kitmesh-managed.json")
	rule := filepath.Join(x.Locations.Home, ".gemini", "GEMINI.md")
	testkit.Write(t, index, "外部索引文件")
	first, err := x.Resume(batch.BatchID)
	ok(t, err)
	if first.Status != p.BatchInterrupted || !strings.Contains(named(t, first, "manual").FailureReason, index) ||
		string(bytesAt(t, index)) != "外部索引文件" {
		t.Fatalf("索引不可用仍继续安装规则：%+v", first)
	}
	absent(t, rule)
	installed, err := os.Stat(marker)
	ok(t, err)
	ok(t, os.Remove(index))
	ok(t, os.Mkdir(rule, 0755))
	second, err := reopened(x).Resume(batch.BatchID)
	ok(t, err)
	if second.Status != p.BatchInterrupted || !strings.Contains(named(t, second, "manual").FailureReason, rule) {
		t.Fatalf("规则不可用仍报告完成：%+v", second)
	}
	indexFile := filepath.Join(index, "SKILL.md")
	indexed, err := os.Stat(indexFile)
	ok(t, err)
	ok(t, os.Remove(rule))
	last, err := reopened(x).Resume(batch.BatchID)
	ok(t, err)
	if last.Status != p.BatchCompleted {
		t.Fatalf("补齐规则后仍未完成：%+v", last)
	}
	for path, info := range map[string]os.FileInfo{marker: installed, indexFile: indexed} {
		after, err := os.Stat(path)
		ok(t, err)
		if !os.SameFile(info, after) {
			t.Fatalf("补规则时重写已完成文件：%s", path)
		}
	}
	assertInstalled(t, x.Locations, named(t, last, "manual"), p.Antigravity)
	absent(t, x.Calls)
}

func TestBatchStartSameApprovalAfterUndo(t *testing.T) {
	x := sample(t, nil)
	path := filepath.Join(filepath.Dir(x.Journal), "registry.json")
	before := bytesAt(t, path)
	approved, _ := x.preview("manual", p.Claude)
	first, err := x.Start(approved)
	ok(t, err)
	d := named(t, first, "manual")
	if first.Status != p.BatchCompleted || d.Phase != p.PhaseCompleted {
		t.Fatalf("首批未完成：%+v", first)
	}

	// 各写者已恢复旧分发、入口和登记后，撤销方保留本批的确认摘要。
	ok(t, os.RemoveAll(filepath.Join(x.Locations.Home, ".claude", "skills", "manual")))
	ok(t, x.Restore(d))
	testkit.Write(t, path, string(before))
	var journal map[string]json.RawMessage
	ok(t, json.Unmarshal(bytesAt(t, x.Journal), &journal))
	for i := range first.Skills {
		if first.Skills[i].SkillName == "manual" {
			first.Skills[i].Phase = p.PhaseUndone
		}
	}
	journal["status"] = json.RawMessage(`"undone"`)
	journal["skills"], err = json.Marshal(first.Skills)
	ok(t, err)
	raw, err := json.Marshal(journal)
	ok(t, err)
	testkit.Write(t, x.Journal, string(raw))

	engine := reopened(x)
	second, err := engine.Start(approved)
	ok(t, err)
	if second.BatchID == first.BatchID || second.Status != p.BatchCompleted {
		t.Fatalf("同一确认未开启新批：旧批 %s，返回 %s（%s）", first.BatchID, second.BatchID, second.Status)
	}
	d = named(t, second, "manual")
	if d.Phase != p.PhaseCompleted || !strings.HasPrefix(d.BackupSourcePath, second.BackupDirectory+string(os.PathSeparator)) {
		t.Fatalf("新批未独立完成保全和接管：%+v", d)
	}
	assertInstalled(t, x.Locations, d, p.Claude)
}
