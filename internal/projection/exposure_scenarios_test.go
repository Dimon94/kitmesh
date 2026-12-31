package projection_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

// levelSet 按目录行和登记原件为 ids 在 host 上选 level，名称不参与选择。
func levelSet(f *fixture, host p.Host, level p.ExposureLevel, ids ...p.SkillID) []p.Selection {
	f.t.Helper()
	var items []p.Selection
	for _, k := range f.catalog().Skills {
		if k.Workspace != "" || !slices.Contains(ids, k.ID) {
			continue
		}
		for _, o := range f.records.Originals {
			if pathmatch.Directory(string(o.Path), string(k.Dir)) {
				items = append(items, p.Selection{Location: p.Location{RowID: k.RowID, Dir: k.Dir, DirectoryID: k.DirectoryID},
					ID: k.ID, Original: o, Host: host, Level: level})
			}
		}
	}
	if len(items) != len(ids) {
		f.t.Fatalf("目录行不足：%d/%d", len(items), len(ids))
	}
	return items
}

// relevel 经 PreviewExposure、SetExposure 与 Reconcile 走完一次个人档位确认。
func (f *fixture) relevel(items ...p.Selection) (p.Impact, []p.Readback) {
	f.t.Helper()
	impact, err := f.projector.PreviewExposure(p.SelectionSet{Operation: p.PersonalLevel, Items: items}, f.catalog(), f.records)
	if err != nil {
		f.t.Fatal(err)
	}
	var claims []p.Claim
	for _, t := range impact.Targets {
		claims = append(claims, t.Claim)
	}
	if records, err := f.registry.Commit(registry.SetExposure(claims)); err == nil {
		f.records = records
	} else if !errors.Is(err, registry.ErrNoChange) {
		f.t.Fatal(err)
	}
	return impact, f.projector.Reconcile(impact, f.records)
}

func TestS6S13AlphaBetaGammaBothModes(t *testing.T) {
	r := newExposureRig(t)
	l := r.x.Locations
	f := newFixture(t, l, r.x.Helper, "codex", "claude", "pi")
	both := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}
	f.installIndexed(both, "a-alpha", "b-beta")
	gamma := f.installIndexed(map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Claude: p.Direct}, "c-gamma")

	impact, readbacks := f.relevel(slices.Concat(levelSet(f, p.Codex, p.Indexed, gamma...), levelSet(f, p.Claude, p.Indexed, gamma...))...)
	if len(impact.Targets) != 2 || len(impact.Skipped) != 0 {
		t.Fatalf("应只改 gamma 两处：%+v", impact)
	}
	exposureVerified(t, readbacks)

	codex := filepath.Join(l.Home, ".codex", "skills")
	rows := strings.Split(read(t, filepath.Join(codex, "kitmesh-skill-index", "catalog.tsv")), "\n")
	var names []string
	for _, row := range rows[1:] {
		if name, _, ok := strings.Cut(row, "\t"); ok {
			names = append(names, name)
		}
	}
	// 静态表还含首装的 demo；alpha、beta 保留，gamma 按目录名排在其后。
	if !slices.Equal(names, []string{"a-alpha", "b-beta", "c-gamma", "demo"}) {
		t.Fatalf("Codex 静态表行 %v", names)
	}
	claude := filepath.Join(l.Home, ".claude", "skills")
	for _, name := range []string{"a-alpha", "b-beta", "c-gamma"} {
		out, code := search(t, filepath.Join(claude, "kitmesh-skill-index"), name)
		if code != 0 || !strings.Contains(out, filepath.Join(claude, name, "SKILL.md")) {
			t.Fatalf("Claude CLI 查不到 %s：%d %q", name, code, out)
		}
	}
	if present(filepath.Join(l.Home, ".pi", "agent", "skills")) {
		t.Fatal("未选 Pi 被改动")
	}

	// 确认后才出现的占位整处保留，重选只排除该行。
	placeholder := filepath.Join(l.Home, ".pi", "agent", "skills", "c-gamma")
	pi := levelSet(f, p.Pi, p.Indexed, gamma...)
	impact, err := f.projector.PreviewExposure(p.SelectionSet{Operation: p.PersonalLevel, Items: pi}, f.catalog(), f.records)
	if err != nil || len(impact.Targets) != 1 {
		t.Fatalf("Pi 预览 %v %+v", err, impact)
	}
	if _, err := f.registry.Commit(registry.SetExposure([]p.Claim{impact.Targets[0].Claim})); err != nil {
		t.Fatal(err)
	}
	f.records = f.load()
	if err := os.MkdirAll(placeholder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(placeholder, "notes.txt"), []byte("占位\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, rb := range f.projector.Reconcile(impact, f.records) {
		if rb.Entry != p.VerificationFailed {
			t.Fatalf("迟到占位被覆盖 %+v", rb)
		}
	}
	entries, _ := os.ReadDir(placeholder)
	if len(entries) != 1 || read(t, filepath.Join(placeholder, "notes.txt")) != "占位\n" {
		t.Fatalf("占位被改动 %v", entries)
	}
	impact, err = f.projector.PreviewExposure(p.SelectionSet{Operation: p.PersonalLevel, Items: pi}, f.catalog(), f.records)
	if err != nil || len(impact.Targets) != 0 || len(impact.Skipped) != 1 {
		t.Fatalf("重选应排除占位 %v %+v", err, impact)
	}
}

func TestS6RejectsBodyChangedAfterConfirm(t *testing.T) {
	r := newExposureRig(t)
	codex := entryOf(r, p.Codex)
	impact, err := r.projector.PreviewExposure(r.selection(t, r.catalog(t, r.records), map[p.Host]p.ExposureLevel{p.Codex: p.Direct}), r.catalog(t, r.records), r.records)
	if err != nil || len(impact.Targets) != 1 {
		t.Fatalf("%v %+v", err, impact)
	}
	if r.records, err = r.reg.Commit(registry.SetExposure([]p.Claim{impact.Targets[0].Claim})); err != nil {
		t.Fatal(err)
	}
	body := filepath.Join(r.x.MainDir, "SKILL.md")
	before := read(t, filepath.Join(codex, "SKILL.md"))
	if err := os.WriteFile(body, []byte(read(t, body)+"确认后新增。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	readbacks := r.projector.Reconcile(impact, r.records)
	if len(readbacks) != 1 || readbacks[0].Entry != p.VerificationFailed {
		t.Fatalf("应拒绝过期影响 %+v", readbacks)
	}
	if read(t, filepath.Join(codex, "SKILL.md")) != before || !present(filepath.Join(codex, "agents", "openai.yaml")) {
		t.Fatal("过期影响改写了入口")
	}
}

func TestS7S12RuleOrderAndBulkDisable(t *testing.T) {
	r := newExposureRig(t)
	home := r.x.Locations.Home
	gemini := filepath.Join(home, ".gemini", "GEMINI.md")
	if err := os.MkdirAll(filepath.Dir(gemini), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(gemini, []byte("用户规则\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(home, ".gemini", "config", "skills", "keep", "SKILL.md")
	if err := os.MkdirAll(filepath.Dir(keep), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, []byte("---\nname: keep\ndescription: 独立技能\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ag := entryOf(r, p.Antigravity)

	// S12：先常驻留下资源链接，再改按需；规则写入失败时报告未完成，旧链接与规则原样。
	_, readbacks := r.apply(t, map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
	exposureVerified(t, readbacks)
	link := filepath.Join(ag, "resource.txt")
	impact, err := r.projector.PreviewExposure(r.selection(t, r.catalog(t, r.records), map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed}), r.catalog(t, r.records), r.records)
	if err != nil || len(impact.Targets) != 1 || !impact.Targets[0].Work.AppendRule {
		t.Fatalf("%v %+v", err, impact)
	}
	if r.records, err = r.reg.Commit(registry.SetExposure([]p.Claim{impact.Targets[0].Claim})); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(home, "GEMINI.hardlink")
	if err := os.Link(gemini, extra); err != nil {
		t.Fatal(err)
	}
	readbacks = r.projector.Reconcile(impact, r.records)
	if len(readbacks) != 1 || readbacks[0].Rule != p.VerificationFailed || len(readbacks[0].Issues) == 0 {
		t.Fatalf("规则失败应报告未完成 %+v", readbacks)
	}
	if target, err := os.Readlink(link); err != nil || target != filepath.Join(r.x.MainDir, "resource.txt") {
		t.Fatalf("旧链接被改动 %q %v", target, err)
	}
	if read(t, gemini) != "用户规则\n" {
		t.Fatal("规则失败仍改写了个人规则")
	}
	remove(t, extra)
	_, readbacks = r.apply(t, map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
	exposureVerified(t, readbacks)
	if !strings.Contains(read(t, gemini), "kitmesh") {
		t.Fatal("修复后未写入指引")
	}

	// S7：末位消费者先撤规则；受管段重复时撤回失败，索引行与入口都保持原样。
	ruled := read(t, gemini)
	if err := os.WriteFile(gemini, []byte(ruled+strings.TrimPrefix(ruled, "用户规则\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	edited := read(t, gemini)
	index := filepath.Join(home, ".gemini", "config", "skills", "kitmesh-skill-index")
	off := map[p.Host]p.ExposureLevel{p.Codex: p.Disabled, p.Claude: p.Disabled, p.Antigravity: p.Disabled}
	impact, readbacks = r.apply(t, off)
	if len(impact.Targets) != 3 {
		t.Fatalf("统一停用应列出三处 %+v", impact)
	}
	for _, rb := range readbacks {
		failed := rb.Entry == p.VerificationFailed
		if failed != (rb.Target.Claim.Host == p.Antigravity) {
			t.Fatalf("%s 停用结果 %+v", rb.Target.Claim.Host, rb)
		}
	}
	if !present(filepath.Join(ag, "SKILL.md")) || !present(filepath.Join(index, "catalog.tsv")) || read(t, gemini) != edited {
		t.Fatal("规则撤回失败时动了索引行或入口")
	}
	if present(entryOf(r, p.Codex)) || present(entryOf(r, p.Claude)) {
		t.Fatal("其他宿主未停用")
	}

	if err := os.WriteFile(gemini, []byte(ruled), 0o644); err != nil {
		t.Fatal(err)
	}
	_, readbacks = r.apply(t, off)
	exposureVerified(t, readbacks)
	if present(ag) || read(t, filepath.Join(index, "catalog.tsv")) != "name\tdescription\tskill_md_path\n" || read(t, gemini) != "用户规则\n" || !present(keep) {
		t.Fatal("停用未按规则、索引、入口顺序撤净，或动了独立技能")
	}
}

func TestS8LostOriginalResidueAndZeroWrite(t *testing.T) {
	r := newExposureRig(t)
	home := r.x.Locations.Home
	if err := os.RemoveAll(string(r.x.Main.Root)); err != nil {
		t.Fatal(err)
	}
	release := p.SelectionSet{Operation: p.ReleaseManaged, Items: []p.Selection{{ID: r.x.ID}}}
	impact, err := r.projector.PreviewExposure(release, p.Catalog{}, r.records)
	if err != nil {
		t.Fatal(err)
	}
	residue := map[p.Host]bool{}
	for _, target := range impact.Targets {
		if len(target.Work.EntryFiles) == 0 || !target.Work.AddIndexRow {
			t.Fatalf("残留未逐项列出 %+v", target)
		}
		residue[target.Claim.Host] = true
	}
	if len(residue) != 2 || !residue[p.Codex] || !residue[p.Claude] {
		t.Fatalf("失联原件应逐宿主列出残留 %+v", impact.Targets)
	}
	var claims []p.Claim
	for _, c := range r.records.Claims {
		if c.ID == r.x.ID {
			claims = append(claims, c)
		}
	}
	only := p.ExitScope{ID: r.x.ID, Claims: claims, Release: true}
	if _, err := r.reg.Commit(registry.FinishExit(only, p.Withdrawal{})); err == nil {
		t.Fatal("仍有残留却只去登记")
	}

	stop := p.ExitScope{ID: r.x.ID, Claims: claims, Targets: impact.Targets}
	result := r.projector.Withdraw(stop)
	if len(result.Failed)+len(result.NotRun) != 0 {
		t.Fatalf("撤回残留失败 %+v", result)
	}
	if r.records, err = r.reg.Commit(registry.FinishExit(stop, result)); err != nil {
		t.Fatal(err)
	}
	if present(entryOf(r, p.Codex)) || present(entryOf(r, p.Claude)) ||
		read(t, filepath.Join(home, ".codex", "skills", "kitmesh-skill-index", "catalog.tsv")) != "name\tdescription\tskill_md_path\n" {
		t.Fatal("残留入口或索引行未撤净")
	}

	before := mtimes(t, home)
	impact, err = r.projector.PreviewExposure(release, p.Catalog{}, r.records)
	if err != nil || len(impact.Targets) != 0 || len(impact.Skipped) == 0 {
		t.Fatalf("核实全空应为零写计划 %v %+v", err, impact)
	}
	for _, skip := range impact.Skipped {
		if !strings.Contains(skip.Issue.Reason, "已确认缺失") {
			t.Fatalf("确认缺失须单独列出 %+v", skip)
		}
	}
	claims = claims[:0]
	for _, c := range r.records.Claims {
		if c.ID == r.x.ID {
			claims = append(claims, c)
		}
	}
	empty := p.ExitScope{ID: r.x.ID, Claims: claims, Release: true}
	result = r.projector.Withdraw(empty)
	for path, at := range mtimes(t, home) {
		if !before[path].Equal(at) && !strings.Contains(path, "com.dimon.kitmesh") {
			t.Fatalf("零写计划改动 %s", path)
		}
	}
	if r.records, err = r.reg.Commit(registry.FinishExit(empty, result)); err != nil {
		t.Fatal(err)
	}
	for _, c := range r.records.Claims {
		if c.ID == r.x.ID {
			t.Fatal("只去登记后仍有主张")
		}
	}
}

func TestS13S15PreviewModeAndRepair(t *testing.T) {
	r := newExposureRig(t)
	home := r.x.Locations.Home
	codex := filepath.Join(home, ".codex", "skills", "kitmesh-skill-index")
	claude := filepath.Join(home, ".claude", "skills", "kitmesh-skill-index")
	scope := p.SurfaceScope{Host: p.Codex}
	claudeBefore := mtimes(t, claude)

	set := p.SelectionSet{Operation: p.SelectIndexMode, Scope: scope, Mode: p.CLIIndex}
	impact, err := r.projector.PreviewExposure(set, r.catalog(t, r.records), r.records)
	if err != nil || len(impact.Targets) != 1 || impact.Targets[0].IndexMode != string(p.CLIIndex) {
		t.Fatalf("%v %+v", err, impact)
	}
	if r.records, err = r.reg.Commit(registry.SetIndexMode(p.Codex, p.CLIIndex)); err != nil {
		t.Fatal(err)
	}
	exposureVerified(t, r.projector.Reconcile(impact, r.records))
	linkTo(t, filepath.Join(codex, "search"), r.x.Helper)
	absent(t, filepath.Join(codex, "catalog.tsv"))
	if out, code := search(t, codex, "demo"); code != 0 || !strings.Contains(out, filepath.Join(entryOf(r, p.Codex), "SKILL.md")) {
		t.Fatalf("切换后查不到 %d %q", code, out)
	}

	// 查询工具不可执行：入口仍读回成功，索引如实失败。
	repair := p.SelectionSet{Operation: p.RepairIndex, Scope: scope}
	remove(t, filepath.Join(codex, "search"))
	if err := os.Chmod(r.x.Helper, 0o644); err != nil {
		t.Fatal(err)
	}
	impact, err = r.projector.PreviewExposure(repair, r.catalog(t, r.records), r.records)
	if err != nil || len(impact.Targets) != 1 {
		t.Fatalf("%v %+v", err, impact)
	}
	readbacks := r.projector.Reconcile(impact, r.records)
	if len(readbacks) != 1 || readbacks[0].Entry != p.Verified || readbacks[0].Index != p.VerificationFailed {
		t.Fatalf("不能以入口成功代替命令可用 %+v", readbacks)
	}
	if err := os.Chmod(r.x.Helper, 0o755); err != nil {
		t.Fatal(err)
	}
	if impact, err = r.projector.PreviewExposure(repair, r.catalog(t, r.records), r.records); err != nil {
		t.Fatal(err)
	}
	exposureVerified(t, r.projector.Reconcile(impact, r.records))
	linkTo(t, filepath.Join(codex, "search"), r.x.Helper)

	for path, at := range mtimes(t, claude) {
		if !claudeBefore[path].Equal(at) {
			t.Fatalf("修复越过授权宿主 %s", path)
		}
	}
}

func TestS6OtherOperationsKeepTheirEntryDiagnostics(t *testing.T) {
	for _, operation := range []p.Operation{p.RepairIndex, p.SelectIndexMode, p.PersonalLevel, p.ReleaseManaged, projection.UpdateExisting} {
		t.Run(string(operation), func(t *testing.T) {
			r := newExposureRig(t)
			body := filepath.Join(entryOf(r, p.Codex), "SKILL.md")
			catalog := r.catalog(t, r.records)
			set := p.SelectionSet{Operation: operation, Scope: p.SurfaceScope{Host: p.Codex}}
			if operation == p.SelectIndexMode {
				set.Mode = p.CLIIndex
			}
			set.Items = []p.Selection{{ID: r.x.ID, Host: p.Codex, Location: p.Location{Root: r.x.Main.Root}}}
			want := "恢复受管内容"
			var exitRecovery bool
			switch operation {
			case p.PersonalLevel:
				set = r.selection(t, catalog, map[p.Host]p.ExposureLevel{p.Codex: p.Disabled})
				fallthrough
			case p.ReleaseManaged:
				want = "正文与标记记录不符"
				exitRecovery = true
			}
			var approved p.Impact
			if operation == p.RepairIndex || operation == p.SelectIndexMode {
				var err error
				approved, err = r.projector.PreviewExposure(set, catalog, r.records)
				if err != nil || len(approved.Targets) != 1 {
					t.Fatalf("改动前预览失败：%+v %v", approved, err)
				}
			}
			testkit.Write(t, body, "用户正文")
			keepsDiagnostic := func(issue p.Issue) bool {
				return issue.Path == body && strings.Contains(issue.Reason, want) &&
					strings.Contains(issue.Reason, "所有 AI 的技能目录之外") == exitRecovery
			}
			preview, err := r.projector.PreviewExposure(set, catalog, r.records)
			if err != nil || !slices.ContainsFunc(preview.Skipped, func(skip p.Skip) bool {
				return keepsDiagnostic(skip.Issue)
			}) {
				t.Errorf("预览改用了改档提示：%+v %v", preview, err)
			}
			if len(approved.Targets) != 0 {
				if operation == p.SelectIndexMode {
					r.records, err = r.reg.Commit(registry.SetIndexMode(p.Codex, p.CLIIndex))
					if err != nil {
						t.Fatal(err)
					}
				}
				results := r.projector.Reconcile(approved, r.records)
				if len(results) != 1 || results[0].Entry != p.VerificationFailed || !slices.ContainsFunc(results[0].Issues, keepsDiagnostic) {
					t.Errorf("复核改用了改档提示：%+v", results)
				}
			}
		})
	}
}

func TestS6IndexPlanningKeepsArtifactDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		move       bool
	}{
		{"正文被改", "恢复受管内容", true},
		{"缺摘要", "标记缺少正文摘要", true},
		{"未知摘要", "标记的正文摘要与原件不符", true},
		{"历史暂存", "临时文件归属未知", false},
		{"外来文件", "入口包含外部文件", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newExposureRig(t)
			catalog := r.catalog(t, r.records)
			dir := entryOf(r, p.Codex)
			path := filepath.Join(dir, "SKILL.md")
			switch tc.name {
			case "正文被改":
				testkit.Write(t, path, "用户正文")
			case "缺摘要", "未知摘要":
				path = filepath.Join(dir, ".kitmesh-managed.json")
				var fields map[string]json.RawMessage
				if err := json.Unmarshal([]byte(read(t, path)), &fields); err != nil {
					t.Fatal(err)
				}
				delete(fields, "generatedBodySHA256")
				if tc.name == "未知摘要" {
					fields["generatedBodySHA256"] = json.RawMessage("\"unknown\"")
				}
				data, err := json.Marshal(fields)
				if err != nil {
					t.Fatal(err)
				}
				testkit.Write(t, path, string(data))
			case "历史暂存":
				path += ".kitmesh-new"
				testkit.Write(t, path, "旧暂存")
			case "外来文件":
				path = filepath.Join(dir, "notes.txt")
				testkit.Write(t, path, "外来内容")
			}
			for _, operation := range []p.Operation{p.RepairIndex, p.SelectIndexMode} {
				set := p.SelectionSet{Operation: operation, Scope: p.SurfaceScope{Host: p.Codex}}
				if operation == p.SelectIndexMode {
					set.Mode = p.CLIIndex
				}
				impact, err := r.projector.PreviewExposure(set, catalog, r.records)
				if err != nil || len(impact.Targets) != 0 || !slices.ContainsFunc(impact.Skipped, func(skip p.Skip) bool {
					return skip.Path == path && strings.Contains(skip.Reason, tc.want) &&
						!strings.Contains(skip.Reason, "所有 AI 的技能目录之外")
				}) {
					t.Errorf("%s 应沿用索引操作诊断：%+v %v", operation, impact, err)
				}
			}
			levels := r.selection(t, catalog, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			impact, err := r.projector.PreviewExposure(levels, catalog, r.records)
			if err != nil || len(impact.Targets) != 0 || !slices.ContainsFunc(impact.Skipped, func(skip p.Skip) bool {
				return skip.Path == path && strings.Contains(skip.Reason, "所有 AI 的技能目录之外") == tc.move &&
					(tc.move || strings.Contains(skip.Reason, "移走该文件"))
			}) {
				t.Errorf("改档诊断不符：%+v %v", impact, err)
			}
		})
	}
}

func TestSharedPublicationFailureSeparatesHostStatus(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 忽略入口写入权限")
	}
	for _, operation := range []p.Operation{projection.UpdateExisting, p.SelectIndexMode, p.RepairIndex} {
		t.Run(string(operation), func(t *testing.T) {
			r := newExposureRig(t)
			dir := entryOf(r, p.Codex)
			body := filepath.Join(dir, "SKILL.md")
			set := p.SelectionSet{Operation: operation, Scope: p.SurfaceScope{Host: p.Codex}}
			switch operation {
			case projection.UpdateExisting:
				set.Items = []p.Selection{{ID: r.x.ID, Host: p.Codex, Location: p.Location{Root: r.x.Main.Root}}}
			case p.SelectIndexMode:
				set.Mode = p.CLIIndex
				fallthrough
			case p.RepairIndex:
				if err := os.Remove(body); err != nil {
					t.Fatal(err)
				}
			}
			approved, err := r.projector.PreviewExposure(set, r.catalog(t, r.records), r.records)
			if err != nil || len(approved.Targets) != 1 {
				t.Fatalf("发布前预览失败：%+v %v", approved, err)
			}
			switch operation {
			case projection.UpdateExisting:
				original := filepath.Join(string(r.original.Path), "SKILL.md")
				testkit.Write(t, original, read(t, original)+"\n更新正文\n")
			case p.SelectIndexMode:
				r.records, err = r.reg.Commit(registry.SetIndexMode(p.Codex, set.Mode))
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(dir, 0500); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.Chmod(dir, 0755); err != nil {
					t.Error(err)
				}
			}()
			results := r.projector.Reconcile(approved, r.records)
			if len(results) != 1 || results[0].Entry != p.VerificationFailed ||
				!slices.ContainsFunc(results[0].Issues, func(iss p.Issue) bool {
					return iss.Path == body && strings.HasSuffix(iss.RawErr, "permission denied") && iss.HostReadUnconfirmed && !strings.Contains(iss.Reason, "permission denied")
				}) {
				t.Fatalf("入口发布错误缺少分隔：%+v", results)
			}
		})
	}
}
