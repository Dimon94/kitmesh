package takeover_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/takeover"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

type fixture struct {
	testkit.Magpie
	t *testing.T
	*takeover.Takeover
	CLIAdapter takeover.MagpieCLI
	writer     p.MagpieCLI
}

func sample(t *testing.T, wrap func(takeover.MagpieCLI) p.MagpieCLI) fixture {
	t.Helper()
	x := testkit.NewMagpie(t)
	cli := takeover.MagpieCLI{Locations: x.Locations, Executable: x.CLI}
	var writer p.MagpieCLI = cli
	if wrap != nil {
		writer = wrap(cli)
	}
	return fixture{x, t, takeover.New(x.Locations, filepath.Dir(x.Journal), writer, registry.New(x.Locations), nil), cli, writer}
}

func (x fixture) manifest(edit func([]map[string]any) []map[string]any) {
	x.t.Helper()
	var m struct{ Skills []map[string]any }
	ok(x.t, json.Unmarshal(bytesAt(x.t, x.Manifest), &m))
	data, err := json.Marshal(map[string]any{"skills": edit(m.Skills)})
	ok(x.t, err)
	testkit.Write(x.t, x.Manifest, string(data))
}

func (x fixture) preview(name string, hosts ...p.Host) (p.MagpieScope, p.MagpieItem) {
	x.t.Helper()
	s, err := x.Preview(p.MagpieSelection{Hosts: map[p.DistributionID][]p.Host{p.DistributionID(name): hosts}})
	ok(x.t, err)
	for _, item := range s.Items {
		if string(item.SkillName) == name {
			return s, item
		}
	}
	x.t.Fatalf("缺少分发 %s", name)
	return s, p.MagpieItem{}
}

func (x fixture) secure(s p.MagpieScope, item p.MagpieItem) p.MagpieItem {
	x.t.Helper()
	d, err := x.Secure(item, filepath.Join(s.BackupDirectory, "test"))
	ok(x.t, err)
	item.Distribution = d
	return item
}

func (x fixture) revoke(item p.MagpieItem) p.Distribution {
	x.t.Helper()
	d, err := x.Revoke(item, nil)
	ok(x.t, err)
	if d.Phase != p.PhaseLegacyRevoked {
		x.t.Fatalf("未确认停发：%+v", d)
	}
	return d
}

func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func bytesAt(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	ok(t, err)
	return b
}

func absent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("%s 仍存在或不可核实：%v", path, err)
	}
}

func link(t *testing.T, from, to string) {
	t.Helper()
	ok(t, os.MkdirAll(filepath.Dir(to), 0755))
	ok(t, os.Symlink(from, to))
}

func TestS1S2PreviewOnlyAndSelectedDifference(t *testing.T) {
	x := sample(t, nil)
	x.manifest(func(rows []map[string]any) []map[string]any {
		rows[0]["agents"] = []string{"codex", "claude", "pi", "cursor"}
		return rows
	})
	// 此场景使用不同于已停用同名样本的登记。
	claude := filepath.Join(x.Locations.Home, ".claude/skills/sample")
	link(t, x.First, claude)
	work := filepath.Join(x.Locations.Home, "work")
	project := filepath.Join(work, ".codex/skills/sample")
	const projectBody = "---\nname: sample\ndescription: 项目\n---\n项目原文"
	testkit.Write(t, filepath.Join(project, "SKILL.md"), projectBody)
	reg := records{ProjectRoots: []p.RegisteredRoot{{AsFound: work, Path: p.CanonicalPath(work)}}}
	x.Takeover = takeover.New(x.Locations, filepath.Dir(x.Journal), x.CLIAdapter, reg, nil)
	before := bytesAt(t, x.Manifest)
	s, item := x.preview("sample", p.Codex)
	for _, entry := range []string{"顶部", "设置", "直链"} {
		got, _ := x.preview("sample", p.Codex)
		if !reflect.DeepEqual(got, s) {
			t.Fatalf("%s 返回不同范围", entry)
		}
	}
	if !slices.Equal(item.RemainingAgents, []string{"claude", "pi", "cursor"}) || len(s.Impact.Targets) != 1 || item.OriginalSourcePath == "" {
		t.Fatalf("目标或保留名单错误：%+v", item)
	}
	if !slices.ContainsFunc(s.Impact.Targets[0].Preserved, func(i p.Installation) bool { return i.AsFound == project && i.Workspace == p.CanonicalPath(work) }) {
		t.Fatal("未披露独立项目入口")
	}
	if !slices.Equal(before, bytesAt(t, x.Manifest)) {
		t.Fatal("预览写入了清单")
	}
	absent(t, x.Calls)
	absent(t, s.BackupDirectory)
	ok(t, os.Remove(x.Shared))
	if err := x.Validate(s); err == nil {
		t.Fatal("读者变化后仍接受旧范围")
	}
	link(t, x.First, x.Shared)
	s, _ = x.preview("sample", p.Codex)
	body := filepath.Join(x.First, "resource.txt")
	beforeBody := bytesAt(t, body)
	testkit.Write(t, body, "已改正文资源")
	if err := x.Validate(s); err == nil {
		t.Fatal("资源变化后仍接受旧范围")
	}
	testkit.Write(t, body, string(beforeBody))
	s, item = x.preview("sample", p.Codex)
	ok(t, x.Validate(s))
	// 替身的可写名单只有 Claude Code、Codex 和 Cursor。Pi 差集由上面的完整名单单独核对。
	x.manifest(func(rows []map[string]any) []map[string]any {
		rows[0]["agents"] = []string{"codex", "claude", "cursor"}
		return rows
	})
	s, item = x.preview("sample", p.Codex)
	x.revoke(x.secure(s, item))
	absent(t, x.Target)
	for _, path := range []string{claude, x.Cursor, x.Shared} {
		if !slices.Equal(bytesAt(t, filepath.Join(path, "resource.txt")), beforeBody) {
			t.Fatalf("保留入口变化：%s", path)
		}
	}
	if string(bytesAt(t, filepath.Join(project, "SKILL.md"))) != projectBody ||
		string(bytesAt(t, x.Calls)) != "library skill agents sample claude,cursor\n" {
		t.Fatal("停发扩大到其他工具或项目")
	}
}

type records p.Records

func (r records) Load() (p.Records, error) { return p.Records(r), nil }

func TestS3DisabledAndS16HostEvidence(t *testing.T) {
	x := sample(t, nil)
	reg := records{Claims: []p.Claim{{ID: p.SkillID{Source: p.SourceKey(x.First)}, Host: p.Codex, Level: p.Disabled, PreviousLevel: p.ManualOnly}}}
	x.Takeover = takeover.New(x.Locations, filepath.Dir(x.Journal), x.CLIAdapter, reg, nil)
	_, disabled := x.preview("sample", p.Codex)
	if len(disabled.RevokedHosts) != 0 || len(disabled.Claims) != 1 || disabled.Claims[0].PreviousLevel != p.ManualOnly {
		t.Fatalf("停用主张丢失：%+v", disabled)
	}
	s, off := x.preview("off", p.Codex)
	if !off.OffHere || len(s.Impact.Targets) != 0 || x.Validate(s) == nil {
		t.Fatal("停用项仍可确认")
	}
	claudeRoot := filepath.Join(x.Locations.Home, ".claude")
	ok(t, os.Rename(claudeRoot, claudeRoot+"-original"))
	link(t, claudeRoot+"-original", claudeRoot)
	s, blocked := x.preview("manual", p.Claude)
	if len(blocked.RevokedHosts) != 0 || !slices.ContainsFunc(s.Impact.Skipped, func(skip p.Skip) bool {
		return skip.Host == p.Claude && skip.Issue.Path == claudeRoot
	}) {
		t.Fatalf("专属路径受限原因缺失：%+v", s.Impact.Skipped)
	}
	ok(t, os.Remove(claudeRoot))
	ok(t, os.Rename(claudeRoot+"-original", claudeRoot))
	entry := filepath.Join(claudeRoot, "skills/manual")
	ok(t, os.Remove(entry))
	link(t, x.Second, entry)
	_, unknown := x.preview("manual", p.Claude)
	if len(unknown.RevokedHosts) != 0 || !strings.Contains(unknown.FailureReason, "归属") {
		t.Fatalf("异源目标被选中：%+v", unknown)
	}
	ok(t, os.Remove(entry))
	link(t, filepath.Join(filepath.Dir(x.First), "manual"), entry)
	s, healthy := x.preview("manual", p.Claude)
	if healthy.DefaultLevel != p.ManualOnly || len(s.Impact.Targets) != 1 || s.Impact.Targets[0].Path != entry {
		t.Fatalf("健康目标或手动档未确认：%+v", healthy)
	}
	x.revoke(x.secure(s, healthy))
	t.Logf("宿主执行资格与实际链接已核对：%s；受限根：%s", entry, claudeRoot)
}

type cliFault struct {
	p.MagpieCLI
	set func(string, []string) error
}

func (c cliFault) SetAgents(name string, agents []string) error {
	return c.set(name, agents)
}

func TestS5S9S10RevokeReadback(t *testing.T) {
	for _, mode := range []string{"命令后中断", "名单仍在分发", "未知入口", "副本不符", "残留专属链接", "实体不可删", "名单不符", "原库位变更", "专属父目录变更", "原件内容已改"} {
		t.Run(mode, func(t *testing.T) {
			var x fixture
			calls := 0
			x = sample(t, func(cli takeover.MagpieCLI) p.MagpieCLI {
				return cliFault{cli, func(name string, agents []string) error {
					calls++
					if mode == "名单仍在分发" {
						return nil
					}
					err := cli.SetAgents(name, agents)
					ok(t, err)
					switch mode {
					case "残留专属链接":
						link(t, x.First, x.Target)
					case "未知入口":
						link(t, x.Second, x.Target)
					case "实体不可删":
						ok(t, os.CopyFS(x.Target, os.DirFS(x.First)))
					case "名单不符":
						x.manifest(func(rows []map[string]any) []map[string]any {
							rows[0]["agents"] = []string{"claude", "cursor"}
							return rows
						})
						link(t, x.First, x.Target)
					case "原库位变更":
						ok(t, os.Rename(x.First, x.First+"-old"))
						link(t, x.First+"-old", x.First)
						link(t, x.First, x.Target)
					case "专属父目录变更":
						root := filepath.Dir(x.Target)
						ok(t, os.Rename(root, root+"-old"))
						link(t, x.First, filepath.Join(root+"-old", filepath.Base(x.Target)))
						link(t, root+"-old", root)
					case "原件内容已改":
						testkit.Write(t, filepath.Join(x.First, "resource.txt"), "已改")
						link(t, x.First, x.Target)
					}
					return nil
				}}
			})
			x.Takeover = takeover.New(x.Locations, filepath.Dir(x.Journal), x.writer, records{}, nil)
			s, item := x.preview("sample", p.Codex)
			item = x.secure(s, item)
			if mode == "副本不符" {
				testkit.Write(t, filepath.Join(string(item.RelocatedSourcePath), "resource.txt"), "已改")
			}
			var checkpoint func(p.Distribution) error
			if mode == "命令后中断" {
				checkpoint = func(p.Distribution) error { return errors.New("停发后中断") }
			}
			d, err := x.Revoke(item, checkpoint)
			switch mode {
			case "命令后中断":
				if err == nil || d.Phase != p.PhaseLegacyRevoked {
					t.Fatalf("未暴露停发检查点：%+v %v", d, err)
				}
				x.revoke(item)
			case "残留专属链接":
				ok(t, err)
				absent(t, x.Target)
			case "副本不符":
				if err == nil || calls != 0 {
					t.Fatalf("副本不符仍停发：调用 %d，错误 %v", calls, err)
				}
				return
			default:
				if err == nil {
					t.Fatalf("状态不明时放行：%+v", d)
				}
				if _, e := os.Lstat(x.Target); e != nil {
					t.Fatalf("目标未保留：%v", e)
				}
			}
			if calls != 1 {
				t.Fatalf("调用次数 %d", calls)
			}
			for _, path := range []string{x.First, x.Shared, x.Cursor} {
				bytesAt(t, filepath.Join(path, "resource.txt"))
			}
		})
	}
}

func TestS8MissingOriginalDoesNotBlockFourIndependentRecords(t *testing.T) {
	x := sample(t, nil)
	var names []string
	x.manifest(func(rows []map[string]any) []map[string]any {
		for _, name := range []string{"one", "two", "three", "four", "ghost"} {
			names = append(names, name)
			rows = append(rows, map[string]any{"name": name, "agents": []string{"claude"}})
			if name != "ghost" {
				dir := filepath.Join(filepath.Dir(x.First), name)
				testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: "+name+"\ndescription: 样本\n---\n正文\n")
				root := filepath.Join(x.Magpie.Locations.Home, ".claude/skills")
				rel, err := filepath.Rel(root, dir)
				ok(t, err)
				link(t, rel, filepath.Join(root, name))
			}
		}
		return rows
	})
	selection := p.MagpieSelection{Hosts: make(map[p.DistributionID][]p.Host)}
	for _, name := range names {
		selection.Hosts[p.DistributionID(name)] = []p.Host{p.Claude}
	}
	s, err := x.Preview(selection)
	ok(t, err)
	ok(t, x.Validate(s))
	var completed int
	for _, item := range s.Items {
		if item.SkillName == "ghost" {
			_, err := x.Secure(item, filepath.Join(s.BackupDirectory, "test"))
			if err == nil || !strings.Contains(err.Error(), "ghost") ||
				!strings.Contains(err.Error(), "找不到原文件") || !strings.Contains(err.Error(), string(item.OriginalSourcePath)) {
				t.Fatalf("缺失原件的错误：%v", err)
			}
			continue
		}
		if len(item.RevokedHosts) != 0 {
			d := x.revoke(x.secure(s, item))
			completed++
			absent(t, string(d.OriginalSourcePath))
			if !slices.Equal(bytesAt(t, filepath.Join(d.BackupSourcePath, "SKILL.md")), bytesAt(t, filepath.Join(string(d.RelocatedSourcePath), "SKILL.md"))) {
				t.Fatalf("%s 的副本和备份不一致", d.SkillName)
			}
		}
	}
	list, err := x.CLIAdapter.Library()
	ok(t, err)
	calls := string(bytesAt(t, x.Calls))
	if completed != 4 || strings.Count(calls, "library skill rm ") != 4 || strings.Contains(calls, "ghost") || !strings.Contains(list, "ghost → claude") {
		t.Fatalf("完成 %d，命令 %q，名单 %q", completed, calls, list)
	}
}

func TestS11S12RestoreReadbackAndConflicts(t *testing.T) {
	for _, mode := range []string{"外部命令失败", "原位占用", "缺少备份", "副本已改"} {
		t.Run(mode, func(t *testing.T) {
			var restoring bool
			x := sample(t, func(cli takeover.MagpieCLI) p.MagpieCLI {
				return cliFault{cli, func(name string, agents []string) error {
					if restoring && mode == "外部命令失败" {
						return errors.New("Magpie 暂不可用")
					}
					return cli.SetAgents(name, agents)
				}}
			})
			s, item := x.preview("manual", p.Claude)
			d := x.revoke(x.secure(s, item))
			entry := filepath.Join(x.Magpie.Locations.Home, ".claude/skills/manual")
			preserved := filepath.Join(x.Magpie.Locations.Home, ".cursor/skills/manual/SKILL.md")
			original := bytesAt(t, preserved)
			before := bytesAt(t, x.Manifest)
			switch mode {
			case "原位占用":
				testkit.Write(t, filepath.Join(entry, "SKILL.md"), "新内容")
			case "缺少备份":
				ok(t, os.RemoveAll(d.BackupSourcePath))
			case "副本已改":
				testkit.Write(t, filepath.Join(string(d.RelocatedSourcePath), "SKILL.md"), "修改过的副本")
			}
			restoring = true
			if err := x.Restore(d); err == nil {
				t.Fatal("无法核实时报告恢复成功")
			}
			if !slices.Equal(before, bytesAt(t, x.Manifest)) || !slices.Equal(original, bytesAt(t, preserved)) {
				t.Fatal("恢复失败改动原名单或 Cursor")
			}
			if mode == "原位占用" && string(bytesAt(t, filepath.Join(entry, "SKILL.md"))) != "新内容" {
				t.Fatal("原位新内容遭覆盖")
			}
			if mode == "外部命令失败" {
				absent(t, entry)
				restoring = false
				ok(t, x.Restore(d))
				ok(t, x.Restore(d))
				if !slices.Equal(bytesAt(t, filepath.Join(entry, "SKILL.md")), original) ||
					strings.Count(string(bytesAt(t, x.Calls)), "library skill agents manual claude,cursor") != 1 {
					t.Fatal("恢复入口或重开后的命令次数错误")
				}
			}
		})
	}
}

func TestS9ResumeSwiftCheckpoints(t *testing.T) {
	for _, phase := range []p.DistributionPhase{p.PhasePlanned, p.PhaseOriginalSecured} {
		t.Run(string(phase), func(t *testing.T) {
			x := sample(t, nil)
			x.Checkpoint(t, phase)
			var batch p.Batch
			ok(t, json.Unmarshal(bytesAt(t, x.Journal), &batch))
			item := p.MagpieItem{Distribution: batch.Skills[0]}
			if phase == p.PhasePlanned {
				d, err := x.Secure(item, batch.BackupDirectory)
				ok(t, err)
				item.Distribution = d
			}
			d := x.revoke(item)
			x.revoke(p.MagpieItem{Distribution: d})
			if string(bytesAt(t, x.Calls)) != "library skill agents manual cursor\n" {
				t.Fatal("旧检查点命令被重放")
			}
		})
	}
}

func TestS4HostAndIndependentOriginals(t *testing.T) {
	x := sample(t, nil)
	l := x.Magpie.Locations
	outside := filepath.Join(l.Home, "independent")
	body := "---\nname: independent\ndescription: 独立来源\n---\n原内容\n"
	testkit.Write(t, filepath.Join(outside, "SKILL.md"), body)
	lib := filepath.Join(filepath.Dir(x.First), "independent")
	link(t, outside, lib)
	claude := filepath.Join(l.Home, ".claude/skills")
	rel, err := filepath.Rel(claude, lib)
	ok(t, err)
	link(t, rel, filepath.Join(claude, "independent"))
	owned := filepath.Join(claude, "host-original")
	testkit.Write(t, filepath.Join(owned, "SKILL.md"), strings.Replace(body, "name: independent", "name: host-original", 1))
	x.manifest(func(rows []map[string]any) []map[string]any {
		return append(rows,
			map[string]any{"name": "independent", "agents": []string{"claude"}},
			map[string]any{"name": "host-original", "agents": []string{"claude"}, "home": map[string]any{
				"dir": owned, "entries": []map[string]string{{"agent": "claude", "path": owned}},
			}})
	})
	s, host := x.preview("host-original", p.Claude)
	host = x.secure(s, host)
	d, err := x.Revoke(host, nil)
	if err == nil || d.Phase != p.PhaseLegacyRevoked ||
		!slices.Equal(bytesAt(t, filepath.Join(owned, "SKILL.md")), bytesAt(t, filepath.Join(string(d.RelocatedSourcePath), "SKILL.md"))) {
		t.Fatalf("宿主实体原件未保全或遭误删：%+v %v", d, err)
	}
	s, external := x.preview("independent", p.Claude)
	d = x.revoke(x.secure(s, external))
	if d.RelocatedSourcePath != "" || string(bytesAt(t, filepath.Join(outside, "SKILL.md"))) != body ||
		string(bytesAt(t, filepath.Join(d.BackupSourcePath, "SKILL.md"))) != body {
		t.Fatalf("独立原件未保留原位：%+v", d)
	}
}

type restoreFault struct {
	p.MagpieCLI
	takeOver  func(string) error
	setAgents func(string, []string) error
}

func (c restoreFault) TakeOver(name string) error { return c.takeOver(name) }
func (c restoreFault) SetAgents(name string, agents []string) error {
	return c.setAgents(name, agents)
}

func TestS11ResumeRestoreAfterRemovingLibraryRecord(t *testing.T) {
	for _, mode := range []string{"TakeOver 失败", "SetAgents 失败", "TakeOver 后外部占位", "部分恢复后外部占位"} {
		t.Run(mode, func(t *testing.T) {
			const name = "restore-removed"
			const body = "---\nname: restore-removed\ndescription: 恢复样本\n---\n正文\n"
			injected := errors.New("官方命令中断")
			var first string
			takeOvers, sets := 0, 0
			x := sample(t, func(cli takeover.MagpieCLI) p.MagpieCLI {
				return restoreFault{
					MagpieCLI: cli,
					takeOver: func(name string) error {
						takeOvers++
						if takeOvers == 1 {
							switch mode {
							case "TakeOver 失败":
								return injected
							case "TakeOver 后外部占位":
								ok(t, os.Rename(first, first+"-staged"))
								testkit.Write(t, filepath.Join(first, "SKILL.md"), body)
								return injected
							}
						}
						return cli.TakeOver(name)
					},
					setAgents: func(name string, agents []string) error {
						sets++
						if sets == 1 && (mode == "SetAgents 失败" || mode == "部分恢复后外部占位") {
							return injected
						}
						return cli.SetAgents(name, agents)
					},
				}
			})
			home := x.Magpie.Locations.Home
			first = filepath.Join(home, ".claude/skills", name)
			second := filepath.Join(home, ".codex/skills", name)
			lib := filepath.Join(filepath.Dir(x.First), name)
			testkit.Write(t, filepath.Join(lib, "SKILL.md"), body)
			for _, path := range []string{first, second} {
				rel, err := filepath.Rel(filepath.Dir(path), lib)
				ok(t, err)
				link(t, rel, path)
			}
			x.manifest(func(rows []map[string]any) []map[string]any {
				return append(rows, map[string]any{"name": name, "agents": []string{"claude", "codex"}})
			})
			s, item := x.preview(name, p.Claude, p.Codex)
			d := x.revoke(x.secure(s, item))
			if !d.WasRemovedFromMagpie {
				t.Fatal("样本未移除原库记录")
			}
			if err := x.Restore(d); !errors.Is(err, injected) {
				t.Fatalf("未报命令中断：%v", err)
			}
			switch mode {
			case "TakeOver 失败":
				absent(t, first)
				absent(t, lib)
			case "TakeOver 后外部占位":
				if string(bytesAt(t, filepath.Join(first, "SKILL.md"))) != body {
					t.Fatal("同摘要的外部占位未保留")
				}
				if err := x.Restore(d); err == nil || takeOvers != 1 || sets != 0 {
					t.Fatalf("占位没有阻断续撤：%v", err)
				}
				return
			case "部分恢复后外部占位":
				testkit.Write(t, filepath.Join(second, "SKILL.md"), body)
				if err := x.Restore(d); err == nil || !strings.Contains(err.Error(), second) || takeOvers != 1 || sets != 1 {
					t.Fatalf("占位没有阻断续撤：%v", err)
				}
				return
			}
			reopened := takeover.New(x.Magpie.Locations, filepath.Dir(x.Journal), x.writer, registry.New(x.Magpie.Locations), nil)
			ok(t, reopened.Restore(d))
			ok(t, reopened.Restore(d))
			for _, path := range []string{first, second, lib} {
				if string(bytesAt(t, filepath.Join(path, "SKILL.md"))) != body {
					t.Fatalf("未核实恢复入口 %s", path)
				}
			}
			list, err := x.CLIAdapter.Library()
			ok(t, err)
			wantTakeOvers, wantSets := 1, 2
			if mode == "TakeOver 失败" {
				wantTakeOvers, wantSets = 2, 1
			}
			if !strings.Contains(list, name+" → claude, codex") || takeOvers != wantTakeOvers || sets != wantSets {
				t.Fatalf("续撤命令或名单不符：take-over=%d agents=%d\n%s", takeOvers, sets, list)
			}
		})
	}
}
