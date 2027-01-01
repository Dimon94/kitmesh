//go:build !windows

package main

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

const (
	willWrite    = "待写入入口或资源　"
	willDelete   = "待删除入口或资源　"
	willWithdraw = "待撤下入口或资源　"
	cutTable     = "索引表　"
	cutRow       = "待撤下索引行　"
	cutFile      = "待删除索引文件　"
	tableStays   = "索引表保留，只撤下以上技能行。"
	tableGoes    = "没有其他技能再使用这份索引，以下索引文件将一并删除。"
	savedNotLive = "确认后会保存登记，但处理冲突前不会生效。"
	brokenRule   = "<!-- kitmesh:skill-discovery:broken -->\n"
)

// disclosureWindow 用真实主窗口核对确认卡写明的文件。
type disclosureWindow struct {
	*ui.Tester
	t *testing.T
	l p.Locations
	a *app.App
}

func openDisclosure(t *testing.T, l p.Locations, a *app.App, height float32) disclosureWindow {
	t.Helper()
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, height)
	t.Cleanup(v.Close)
	return disclosureWindow{v, t, l, a}
}

func (w disclosureWindow) shown() string { return strings.Join(w.Texts(), "\n") }

func (w disclosureWindow) listed(prefixes ...string) []string {
	var out []string
	for _, text := range w.Texts() {
		for _, prefix := range prefixes {
			if path, ok := strings.CutPrefix(text, prefix); ok {
				out = append(out, path)
			}
		}
	}
	slices.Sort(out)
	return out
}

func (w disclosureWindow) same(label string, got, want []string) {
	w.t.Helper()
	slices.Sort(want)
	if !slices.Equal(got, want) {
		w.t.Fatalf("%s不一致：\n画面=%v\n应为=%v\n全文=%v", label, got, want, w.Texts())
	}
}

func (w disclosureWindow) skills() string { return filepath.Join(w.l.Home, ".codex", "skills") }

func (w disclosureWindow) table(mode p.IndexMode) string {
	name := "catalog.tsv"
	if mode == p.CLIIndex {
		name = "index.json"
	}
	return filepath.Join(w.skills(), "kitmesh-skill-index", name)
}

// confirmMatchesDisk 确认后逐文件核对磁盘变化与确认卡清单。
func (w disclosureWindow) confirmMatchesDisk(button, table string, retired bool) {
	w.t.Helper()
	written := w.listed(willWrite)
	removed := w.listed(willDelete, willWithdraw, cutFile)
	// 停用清单也列出随入口删除的目录；目录单独核对是否消失。
	var dirs []string
	removed = slices.DeleteFunc(removed, func(path string) bool {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return false
		}
		dirs = append(dirs, path)
		return true
	})
	before := treeDigests(w.t, w.skills())
	clickAll(w.t, w.Tester, button)
	for _, dir := range dirs {
		if _, err := os.Lstat(dir); !os.IsNotExist(err) {
			w.t.Fatalf("清单写明删除的目录仍在：%s %v", dir, err)
		}
	}
	after := treeDigests(w.t, w.skills())
	var gone, changed []string
	for path := range before {
		if _, ok := after[path]; !ok {
			gone = append(gone, path)
		}
	}
	for path, sum := range after {
		if before[path] != sum {
			changed = append(changed, path)
		}
	}
	w.same("待删除清单与磁盘", removed, gone)
	if !retired {
		written = append(written, table)
		slices.Sort(written)
	}
	w.same("待写入清单与磁盘", written, changed)
}

// homeDigests 汇总 HOME 下所有文件；共享入口是指向目录的软链接，只核对链接目标。
func homeDigests(t *testing.T, home string) map[string]string {
	t.Helper()
	out := make(map[string]string)
	children, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	for _, child := range children {
		if child.Name() != ".agents" {
			maps.Copy(out, treeDigests(t, filepath.Join(home, child.Name())))
		}
	}
	links, _ := filepath.Glob(filepath.Join(home, ".agents", "skills", "*"))
	for _, link := range links {
		if out[link], err = os.Readlink(link); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func useCodexIndex(t *testing.T, l p.Locations, mode p.IndexMode) {
	t.Helper()
	if mode != p.CLIIndex {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	helper := filepath.Join(filepath.Dir(exe), "kitmesh-skill-search")
	if f, err := os.OpenFile(helper, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755); err == nil {
		_ = f.Close()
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

func shareEntry(t *testing.T, l p.Locations, target, name string) {
	t.Helper()
	entry := filepath.Join(l.Home, ".agents", "skills", name)
	if err := os.MkdirAll(filepath.Dir(entry), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, entry); err != nil {
		t.Fatal(err)
	}
}

// 弹窗与就地卡：写明撤下哪张索引表的哪一行，整表退场时列出待删文件；确认后磁盘变化与清单一致。
func TestDisclosureIndexExit(t *testing.T) {
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		for _, to := range []string{"常驻自动", "仅手动"} {
			for _, last := range []bool{true, false} {
				for _, shared := range []bool{false, true} {
					name := string(mode) + "_" + to
					if last {
						name += "_末个技能"
					} else {
						name += "_仍有其他技能"
					}
					button := "确认更改"
					if shared {
						name += "_就地卡"
						button = "确认（仅改专属）"
					} else {
						name += "_弹窗"
					}
					t.Run(name, func(t *testing.T) {
						l := testkit.New(t)
						testkit.SourceHosts(t, l, "codex")
						useCodexIndex(t, l, mode)
						dir := filepath.Join(l.Home, "kit", "alpha")
						if !last {
							installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
						}
						a := installSingleSkill(t, l, dir, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
						if shared {
							shareEntry(t, l, dir, "alpha")
							a.Rescan()
						}
						w := openDisclosure(t, l, a, 640)
						table := w.table(mode)
						row := filepath.Join(w.skills(), "alpha", "SKILL.md")
						before := homeDigests(t, l.Home)
						open := []string{"alpha · Codex 档位 按需搜索", to}
						clickAll(t, w.Tester, append([]string{"展开 alpha"}, open...)...)

						w.same("索引表", w.listed(cutTable), []string{table})
						w.same("撤下的技能行", w.listed(cutRow), []string{row})
						shown := w.shown()
						if strings.Contains(shown, tableGoes) != last || strings.Contains(shown, tableStays) == last {
							t.Fatalf("索引去留说明不对：%v", w.Texts())
						}
						if last != slices.Contains(w.listed(cutFile), table) {
							t.Fatalf("待删除索引文件不对：%v", w.Texts())
						}

						clickAll(t, w.Tester, "取消")
						assertSameDigests(t, "取消确认卡", before, homeDigests(t, l.Home))
						clickAll(t, w.Tester, open...)
						w.confirmMatchesDisk(button, table, last)
					})
				}
			}
		}
	}
}

// 常驻改仅手动不涉及索引，不显示索引撤下，仍列出待写入文件。
func TestDisclosureNoIndexChange(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	w := openDisclosure(t, l, a, 640)
	clickAll(t, w.Tester, "展开 alpha", "alpha · Codex 档位 常驻自动", "仅手动")
	if shown := w.shown(); strings.Contains(shown, "撤下按需索引行") || len(w.listed(cutTable, cutRow, cutFile)) != 0 {
		t.Fatalf("没有索引变更时不应写撤下索引：%v", w.Texts())
	}
	if len(w.listed(willWrite)) == 0 {
		t.Fatalf("缺少待写入清单：%v", w.Texts())
	}
	w.confirmMatchesDisk("确认更改", "", true)
}

// 批量：同一张表按整批只列一次；同批改档与停用也按整批判断索引去留。
func TestDisclosureBatchIndexExit(t *testing.T) {
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		for _, stopAlpha := range []bool{false, true} {
			for _, last := range []bool{true, false} {
				name := string(mode)
				if stopAlpha {
					name += "_停用加改档"
				} else {
					name += "_两个改档"
				}
				if last {
					name += "_整表退场"
				} else {
					name += "_仍有其他技能"
				}
				t.Run(name, func(t *testing.T) {
					l := testkit.New(t)
					testkit.SourceHosts(t, l, "codex")
					useCodexIndex(t, l, mode)
					if !last {
						installSingleSkill(t, l, filepath.Join(l.Home, "kit", "gamma"), "gamma", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
					}
					installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
					a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
					w := openDisclosure(t, l, a, 640)
					pick := func(key ui.Key) {
						w.Key(0, key)
						w.Key(0, ui.KeyEnter)
						w.Frame()
					}
					clickAll(t, w.Tester, "批量调整")
					if !last {
						clickAll(t, w.Tester, "gamma")
					}
					clickAll(t, w.Tester, "Codex", "Codex 默认目标")
					pick(ui.KeyDown)
					if stopAlpha {
						clickAll(t, w.Tester, "单独覆盖 alpha", "alpha · Codex 覆盖用法")
						pick(ui.KeyEnd)
					}
					clickAll(t, w.Tester, "预览本次批量调整", "展开全部路径详情")

					table := w.table(mode)
					w.same("索引表", w.listed(cutTable), []string{table})
					w.same("撤下的技能行", w.listed(cutRow), []string{
						filepath.Join(w.skills(), "alpha", "SKILL.md"), filepath.Join(w.skills(), "beta", "SKILL.md"),
					})
					shown := w.shown()
					if strings.Contains(shown, tableGoes) != last || strings.Contains(shown, tableStays) == last {
						t.Fatalf("索引去留说明不对：%v", w.Texts())
					}
					w.confirmMatchesDisk("确认批量调整（2 个技能，2 处改动）", table, last)
				})
			}
		}
	}
}

// 规则标记冲突：后果和原因排在影响清单前，首屏可见，只完整出现一次；确认后写明未生效且不碰规则文件。
func TestDisclosureConflictFirst(t *testing.T) {
	for _, shared := range []bool{false, true} {
		name, button := "弹窗", "确认更改"
		if shared {
			name, button = "就地卡", "确认（仅改专属）"
		}
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "antigravity")
			dir := filepath.Join(l.Home, "kit", "alpha")
			a := installSingleSkill(t, l, dir, "alpha", map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
			rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
			testkit.Write(t, rule, brokenRule)
			if shared {
				shareEntry(t, l, dir, "alpha")
			}
			a.Rescan()
			w := openDisclosure(t, l, a, 594)
			clickAll(t, w.Tester, "展开 alpha", "alpha · Antigravity 档位 常驻自动", "按需搜索")
			iss := a.Model().ExposurePreview.Impact.Targets[0].Work.RuleIssue
			if iss == nil {
				t.Fatal("夹具应产生规则冲突")
			}
			shown := w.shown()
			list := strings.Index(shown, willWrite)
			confirm, ok := w.Find(button)
			if !ok || list < 0 {
				t.Fatalf("缺少确认按钮或待写入清单：%v", w.Texts())
			}
			for _, text := range []string{"Antigravity 有冲突", iss.Path + "：" + iss.Detail(), savedNotLive} {
				if n := strings.Count(shown, text); n != 1 {
					t.Fatalf("%q 应出现一次，实际 %d：%v", text, n, w.Texts())
				}
				if strings.Index(shown, text) > list {
					t.Fatalf("%q 应排在影响清单之前：%v", text, w.Texts())
				}
				if r, ok := w.Find(text); !ok || r.Y < 0 || r.Y+r.H > confirm.Y {
					t.Fatalf("%q 不在 860×594 可见区域：%+v，确认按钮 %+v", text, r, confirm)
				}
			}
			clickAll(t, w.Tester, button)
			if !strings.Contains(w.shown(), "已登记、未生效") {
				t.Fatalf("冲突时确认后应写明已登记、未生效：%v", w.Texts())
			}
			if data, err := os.ReadFile(rule); err != nil || string(data) != brokenRule {
				t.Fatalf("规则文件被改动：%q %v", data, err)
			}
		})
	}
}

// 批量有多个 AI 时，顶部只点名有冲突的 AI；明细留在行内且只出现一次。
func TestDisclosureBatchConflictCount(t *testing.T) {
	for _, broken := range []bool{true, false} {
		name := "正常"
		if broken {
			name = "规则标记损坏"
		}
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "antigravity")
			installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Antigravity: p.Direct})
			rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
			if broken {
				testkit.Write(t, rule, brokenRule)
			}
			a.Rescan()
			w := openDisclosure(t, l, a, 594)
			clickAll(t, w.Tester, "批量调整", "beta", "Codex", "Antigravity", "预览本次批量调整")
			shown := w.shown()
			if !broken {
				if strings.Contains(shown, "有冲突") || strings.Contains(shown, savedNotLive) {
					t.Fatalf("没有冲突时不应出现冲突提示：%v", w.Texts())
				}
				return
			}
			top := "1 处改动有冲突 · 涉及 Antigravity。原因和后果见下方对应条目。"
			if !strings.Contains(shown, top) || strings.Index(shown, top) > strings.Index(shown, "启用与改档 · ") {
				t.Fatalf("批量顶部应写明冲突数和涉及的 AI：%v", w.Texts())
			}
			button := "确认批量调整（1 个技能，2 处改动）"
			confirm, ok := w.Find(button)
			if r, found := w.Find(top); !ok || !found || r.Y < 0 || r.Y+r.H > confirm.Y {
				t.Fatalf("批量冲突提示不在首屏：%+v", r)
			}
			if strings.Count(shown, savedNotLive) != 1 {
				t.Fatalf("冲突明细应只出现一次：%v", w.Texts())
			}
			clickAll(t, w.Tester, button)
			if !strings.Contains(w.shown(), "已登记、未生效") {
				t.Fatalf("冲突时确认后应写明已登记、未生效：%v", w.Texts())
			}
			if data, err := os.ReadFile(rule); err != nil || string(data) != brokenRule {
				t.Fatalf("规则文件被改动：%q %v", data, err)
			}
		})
	}
}

// 会改动的安装位置和索引不得列在「本次均不改动」组里。
func TestDisclosureUnchangedGroup(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	dir := filepath.Join(l.Home, "kit", "alpha")
	a := installSingleSkill(t, l, dir, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	shareEntry(t, l, dir, "alpha")
	a.Rescan()
	w := openDisclosure(t, l, a, 640)
	clickAll(t, w.Tester, "展开 alpha", "alpha · Codex 档位 常驻自动", "按需搜索")
	changes, unchanged, ok := strings.Cut(w.shown(), "关联的共享入口与项目入口（本次均不改动）")
	if !ok {
		t.Fatalf("缺少不改动分组：%v", w.Texts())
	}
	for _, text := range []string{"安装位置　" + filepath.Join(w.skills(), "alpha"), "按需索引　" + w.table(p.StaticIndex)} {
		if strings.Contains(unchanged, text) || !strings.Contains(changes, text) {
			t.Fatalf("%q 应列在本次改动里，不在「本次均不改动」组：%v", text, w.Texts())
		}
	}
}

// 索引表损坏时只写原因和路径，不称将撤下索引行。
func TestDisclosureIndexIssue(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	w := openDisclosure(t, l, a, 640)
	table := w.table(p.StaticIndex)
	testkit.Write(t, table, "坏表\n")
	a.Rescan()
	w.Frame()
	clickAll(t, w.Tester, "展开 alpha", "alpha · Codex 档位 按需搜索", "常驻自动")
	iss := a.Model().ExposurePreview.Impact.Targets[0].Work.IndexIssue
	if iss == nil {
		t.Fatal("夹具应产生索引问题")
	}
	if shown := w.shown(); strings.Count(shown, iss.Path+"："+iss.Detail()) != 1 || strings.Contains(shown, "撤下按需索引行") {
		t.Fatalf("应只写索引问题，不称将撤下：%v", w.Texts())
	}
	if got := w.listed(cutTable, cutRow, cutFile); len(got) != 0 {
		t.Fatalf("不应列出待撤下的索引：%v", got)
	}
}

// 同批停用两个按需技能：指引标记损坏使末位一项不会执行，只列出会执行的那一行。
func TestDisclosureBlockedStop(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "antigravity")
	installSingleSkill(t, l, filepath.Join(l.Home, "kit", "alpha"), "alpha", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
	a := installSingleSkill(t, l, filepath.Join(l.Home, "kit", "beta"), "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
	testkit.Write(t, filepath.Join(l.Home, ".gemini", "GEMINI.md"), brokenRule)
	a.Rescan()
	w := openDisclosure(t, l, a, 640)
	clickAll(t, w.Tester, "批量调整", "Antigravity", "Antigravity 默认目标")
	w.Key(0, ui.KeyEnd)
	w.Key(0, ui.KeyEnter)
	w.Frame()
	clickAll(t, w.Tester, "预览本次批量调整", "展开全部路径详情")
	var runs, blocked []string
	for _, target := range a.Model().ExposurePreview.Impact.Targets {
		if len(target.Work.IndexFiles) == 0 {
			t.Fatalf("夹具中每项停用都应带索引清单：%+v", target.Work)
		}
		row := filepath.Join(target.Path, "SKILL.md")
		if classifyTargetConflict(target) == targetBlockedBeforeCommit {
			blocked = append(blocked, row)
		} else {
			runs = append(runs, row)
		}
	}
	if len(runs) != 1 || len(blocked) != 1 {
		t.Fatalf("夹具应为一项执行、一项不执行：%v %v", runs, blocked)
	}
	w.same("撤下的技能行", w.listed(cutRow), runs)
}
