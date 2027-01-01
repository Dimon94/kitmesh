//go:build unix

package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

var disabledHosts = []struct {
	host          p.Host
	name, command string
	root          string
}{
	{p.Codex, "Codex", "codex", ".codex/skills"},
	{p.Claude, "Claude Code", "claude", ".claude/skills"},
	{p.Pi, "Pi", "pi", ".pi/agent/skills"},
	{p.Antigravity, "Antigravity", "agy", ".gemini/config/skills"},
}

// 停用后不该再出现的安装提示和笼统报错。
var disabledDenied = []string{"检查受阻", "尚未安装", "未安装（", "请检查目录和软链接", "读不到技能位置，", "命令格式", "复制命令"}

// keepCopy 先存一份停用前的内容，返回放回原处的动作，用来合成停用后的残留。
func keepCopy(t *testing.T, path string) func() {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	saved := filepath.Join(t.TempDir(), "saved")
	put := func(from, to string) {
		t.Helper()
		if info.IsDir() {
			if err := os.RemoveAll(to); err != nil {
				t.Fatal(err)
			}
			err = os.CopyFS(to, os.DirFS(from))
		} else {
			var data []byte
			if data, err = os.ReadFile(from); err == nil {
				err = os.WriteFile(to, data, 0o644)
			}
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	put(path, saved)
	return func() { t.Helper(); put(saved, path) }
}

// stopAlpha 经公开的单个停用流程停用，并确认登记档位。
func stopAlpha(t *testing.T, a *app.App, host p.Host) {
	t.Helper()
	a.Rescan()
	managed := a.Model().Records.Managed
	if len(managed) != 1 {
		t.Fatalf("应只有一项受管技能 %+v", managed)
	}
	plan := a.PreviewExit("disabled-inspect", managed[0].ID, app.ExitStopHost, host)
	if plan.ID == 0 || plan.Err != nil {
		t.Fatalf("停用预览失败 %+v", plan)
	}
	if err := a.ConfirmExposurePlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
}

// enableAlpha 经公开的改档流程设为直接启用。
func enableAlpha(t *testing.T, a *app.App, host p.Host) {
	t.Helper()
	m := a.Model()
	row := m.Catalog.Skills[0]
	plan := a.PreviewExposurePlan("disabled-inspect", []p.Selection{{
		Location: p.Location{RowID: row.RowID, Dir: row.Dir, DirectoryID: row.DirectoryID},
		ID:       m.Records.Managed[0].ID, Original: m.Records.Originals[0], Host: host, Level: p.Direct,
	}})
	if plan.ID == 0 || plan.Err != nil {
		t.Fatalf("启用预览失败 %+v", plan)
	}
	if err := a.ConfirmExposurePlan(plan.ID); err != nil {
		t.Fatal(err)
	}
}

// disabledWindow 安装并停用。before 在停用前执行，它返回的动作在停用后布置现场。再从主窗口打开当前 AI 的使用检查。
func disabledWindow(t *testing.T, host p.Host, levels map[p.Host]p.ExposureLevel, before func(l p.Locations) func()) (surfaceWindow, p.Locations) {
	t.Helper()
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude", "pi", "agy")
	a := installAlpha(t, l, levels)
	after := before(l)
	stopAlpha(t, a, host)
	after()
	a.Rescan()
	w := openSurfaceWindow(t, a, l)
	w.sameFiles(l, "打开", func() { w.open("alpha"); w.pick(host) })
	return w, l
}

// sameFiles 比对登记和相关文件的内容。链接比对目标，不可读的目录和文件比对权限。
func (w surfaceWindow) sameFiles(l p.Locations, label string, act func()) {
	w.t.Helper()
	shot := func() map[string]string {
		out := map[string]string{}
		for _, root := range []string{l.Home, l.ConfigDir} {
			err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil && !errors.Is(err, fs.ErrPermission) {
					return err
				}
				info, err := os.Lstat(path)
				if err != nil {
					return err
				}
				out[path] = info.Mode().String()
				var data []byte
				if info.Mode()&fs.ModeSymlink != 0 {
					var to string
					to, err = os.Readlink(path)
					data = []byte(to)
				} else if info.Mode().IsRegular() {
					// 测试故意设为不可读的文件只比对权限。
					if data, err = os.ReadFile(path); errors.Is(err, fs.ErrPermission) {
						err = nil
					}
				}
				out[path] += string(data)
				return err
			})
			if err != nil {
				w.t.Fatal(root, err)
			}
		}
		return out
	}
	before := shot()
	act()
	assertSameDigests(w.t, label, before, shot())
}

func (w surfaceWindow) recheck(l p.Locations) {
	w.t.Helper()
	w.sameFiles(l, "重查", func() { w.click("重查") })
}

func (w surfaceWindow) expect(want, deny []string) string {
	w.t.Helper()
	panel := w.panel()
	for _, text := range want {
		if !strings.Contains(panel, text) {
			w.t.Errorf("缺少「%s」\n%s", text, panel)
		}
	}
	for _, text := range deny {
		if strings.Contains(panel, text) {
			w.t.Errorf("不应出现「%s」\n%s", text, panel)
		}
	}
	return panel
}

// clean 断言彻底停用的默认画面。
func (w surfaceWindow) clean(name string) {
	w.t.Helper()
	w.expect([]string{"KitMesh 的入口已撤回", "重新启用", "已停用（入口已撤回）"},
		append([]string{"残留", "无法确认", "仍可读到", "复制路径"}, disabledDenied...))
	if w.count("已在 "+name+" 停用") != 1 || w.count("已停用") != 1 {
		w.t.Errorf("标题与当前用法应一致\n%s", w.panel())
	}
}

func nothing(p.Locations) func() { return func() {} }

func TestSurfaceDisabledClean(t *testing.T) {
	for _, h := range disabledHosts {
		for _, level := range []p.ExposureLevel{p.Direct, p.Indexed} {
			t.Run(h.command+"-"+string(level), func(t *testing.T) {
				w, l := disabledWindow(t, h.host, map[p.Host]p.ExposureLevel{h.host: level}, nothing)
				w.clean(h.name)
				w.recheck(l)
				w.clean(h.name)
			})
		}
	}
}

// 残留逐类出现，清掉后点「重查」恢复。
func TestSurfaceDisabledResidue(t *testing.T) {
	index := "kitmesh-skill-index"
	for _, tt := range []struct {
		name  string
		host  int
		level p.ExposureLevel
		kept  string
		path  string
		card  string
	}{
		{"入口", 0, p.Direct, ".codex/skills/alpha", ".codex/skills/alpha", "KitMesh 的入口仍在这里"},
		{"索引行", 1, p.Indexed, ".claude/skills/" + index, ".claude/skills/" + index + "/catalog.tsv", "索引里仍有这条记录：第 1 条"},
		{"指引", 3, p.Indexed, ".gemini/GEMINI.md", ".gemini/GEMINI.md", "KitMesh 的短指引仍在这里"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			h := disabledHosts[tt.host]
			var gone string
			w, l := disabledWindow(t, h.host, map[p.Host]p.ExposureLevel{h.host: tt.level}, func(l p.Locations) func() {
				gone = filepath.Join(l.Home, tt.kept)
				return keepCopy(t, gone)
			})
			w.expect([]string{"已在 " + h.name + " 停用，但仍有残留", tt.card, "已停用（仍有残留", "再点「重查」"}, disabledDenied)
			if n := w.count(filepath.Join(l.Home, tt.path)); n != 1 {
				t.Errorf("残留位置应只出一张卡 %d\n%s", n, w.panel())
			}
			if err := os.RemoveAll(gone); err != nil {
				t.Fatal(err)
			}
			w.recheck(l)
			w.clean(h.name)
		})
	}
}

// 停用只撤 KitMesh 的入口，共享目录、原件目录和用户自己的链接仍会被读到。
func TestSurfaceDisabledStillReadable(t *testing.T) {
	link := func(t *testing.T, l p.Locations, rel string) string {
		path := filepath.Join(l.Home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(l.Home, "alpha"), path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, tt := range []struct{ name, rel string }{{"共享目录", ".agents/skills/alpha"}, {"用户链接", ".codex/skills/alpha"}} {
		t.Run(tt.name, func(t *testing.T) {
			var path string
			w, l := disabledWindow(t, p.Codex, map[p.Host]p.ExposureLevel{p.Codex: p.Direct}, func(l p.Locations) func() {
				return func() { path = link(t, l, tt.rel) }
			})
			w.expect([]string{"已在 Codex 停用，但仍可读到这个技能", "Codex 仍会读取这里", "已停用（仍可读到"}, append([]string{"残留", "无法确认", "此位置不是实际目录"}, disabledDenied...))
			if w.count(path) != 1 {
				t.Errorf("可读路径应出现一次\n%s", w.panel())
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
			w.recheck(l)
			w.clean("Codex")
		})
	}
	t.Run("原件目录", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "claude", "codex")
		dir := filepath.Join(l.Home, ".agents/skills/alpha")
		testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: alpha\ndescription: 示例\n---\n")
		a := app.Open(l)
		a.PreviewSource(dir)
		a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Claude: p.Direct})
		a.ConfirmInstall(a.Model().Preview.Review.ID)
		a.CancelPreview()
		a.Rescan()
		enableAlpha(t, a, p.Codex)
		stopAlpha(t, a, p.Codex)
		w := openSurfaceWindow(t, a, l)
		w.sameFiles(l, "打开", func() { w.open("alpha"); w.pick(p.Codex) })
		w.expect([]string{"已在 Codex 停用，但仍可读到这个技能", "这里是技能原件", "已停用（仍可读到"}, append([]string{"残留"}, disabledDenied...))
		if w.count(dir) != 1 {
			t.Errorf("原件路径应出现一次\n%s", w.panel())
		}
	})
}

func TestSurfaceDisabledSameName(t *testing.T) {
	var path string
	w, _ := disabledWindow(t, p.Codex, map[p.Host]p.ExposureLevel{p.Codex: p.Direct}, func(l p.Locations) func() {
		path = filepath.Join(l.Home, ".codex/skills/alpha")
		return func() {
			testkit.Write(t, filepath.Join(path, "SKILL.md"), "---\nname: alpha\ndescription: 用户自己的\n---\n")
		}
	})
	w.expect([]string{"已在 Codex 停用，但仍可读到同名技能", "同名技能"}, append([]string{"仍有残留", "无法确认"}, disabledDenied...))
	if w.count(path) != 1 {
		t.Errorf("同名目录应只出一张卡\n%s", w.panel())
	}
}

// 读不到目录或索引时不能说已完全撤回。
func TestSurfaceDisabledUnreadable(t *testing.T) {
	t.Run("技能目录", func(t *testing.T) {
		var root string
		var restore func()
		w, l := disabledWindow(t, p.Codex, map[p.Host]p.ExposureLevel{p.Codex: p.Direct}, func(l p.Locations) func() {
			root = filepath.Join(l.Home, ".agents/skills")
			return func() { restore = unreadableDir(t, root) }
		})
		w.expect([]string{"已在 Codex 停用，但部分位置无法确认", "已停用（部分位置无法确认", root, "再点「重查」"}, disabledDenied)
		restore()
		w.recheck(l)
		w.clean("Codex")
	})
	t.Run("索引", func(t *testing.T) {
		var file string
		w, l := disabledWindow(t, p.Codex, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}, func(l p.Locations) func() {
			file = filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
			return func() { testkit.Write(t, file, "坏表\n") }
		})
		w.expect([]string{"已在 Codex 停用，但部分位置无法确认", "索引中有无效或重复的行"}, append([]string{"仍有残留"}, disabledDenied...))
		if w.count(file) != 1 {
			t.Errorf("索引路径应出现一次\n%s", w.panel())
		}
		if err := os.RemoveAll(filepath.Dir(file)); err != nil {
			t.Fatal(err)
		}
		w.recheck(l)
		w.clean("Codex")
	})
}

// 表里别人的坏行和别的 AI 的残留都不算到当前 AI。
func TestSurfaceDisabledUnrelated(t *testing.T) {
	t.Run("无关坏行", func(t *testing.T) {
		w, _ := disabledWindow(t, p.Codex, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}, func(l p.Locations) func() {
			file := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			head, _, _ := strings.Cut(string(data), "\n")
			return func() { testkit.Write(t, file, head+"\nother\t别人\t../other/SKILL.md\n") }
		})
		w.clean("Codex")
	})
	t.Run("另一个 AI", func(t *testing.T) {
		l := testkit.New(t)
		testkit.SourceHosts(t, l, "codex", "claude")
		a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Claude: p.Direct})
		restore := keepCopy(t, filepath.Join(l.Home, ".claude/skills/alpha"))
		stopAlpha(t, a, p.Codex)
		stopAlpha(t, a, p.Claude)
		restore()
		testkit.Write(t, filepath.Join(l.Home, ".claude/skills/kitmesh-skill-index/catalog.tsv"), "坏表\n")
		a.Rescan()
		w := openSurfaceWindow(t, a, l)
		w.sameFiles(l, "打开", func() { w.open("alpha"); w.pick(p.Codex) })
		w.clean("Codex")
		w.sameFiles(l, "切换", func() { w.pick(p.Claude) })
		w.expect([]string{"已在 Claude Code 停用，但仍有残留", "已停用（仍有残留、部分位置无法确认）", "索引中有无效或重复的行"}, disabledDenied)
	})
}

func TestSurfaceDisabledBlocked(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "claude")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	entry := filepath.Join(l.Home, ".codex/skills/alpha")
	restore := keepCopy(t, entry)
	stopAlpha(t, a, p.Codex)
	if err := os.Remove(filepath.Join(l.Home, "bin/codex")); err != nil {
		t.Fatal(err)
	}
	w := openSurfaceWindow(t, a, l)
	w.sameFiles(l, "打开", func() { w.open("alpha"); w.pick(p.Codex) })
	w.expect([]string{"已在 Codex 停用", noClaudeApp, "KitMesh 的入口已撤回", "已停用（入口已撤回），Codex 受限"}, disabledDenied)
	// 受限、残留和读不到叠加时逐条保留。
	restore()
	shared := filepath.Join(l.Home, ".agents/skills")
	unreadableDir(t, shared)
	w.recheck(l)
	w.expect([]string{"已在 Codex 停用，但仍有残留", "部分位置无法确认", noClaudeApp, "KitMesh 的入口仍在这里", "Codex 受限"}, disabledDenied)
	if w.count(entry) != 1 || w.count(shared) != 1 {
		t.Errorf("每个位置应各出一张卡\n%s", w.panel())
	}
}

// 启用档位的缺失仍受阻，从未选择的 AI 仍是尚未安装，重新启用后恢复正常。
func TestSurfaceDisabledCounterexamples(t *testing.T) {
	w, l := disabledWindow(t, p.Codex, map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Claude: p.Direct}, func(l p.Locations) func() {
		return func() {
			if err := os.RemoveAll(filepath.Join(l.Home, ".claude/skills/alpha")); err != nil {
				t.Fatal(err)
			}
		}
	})
	w.clean("Codex")
	w.pick(p.Claude)
	w.expect([]string{"检查受阻", "入口未核实"}, []string{"停用"})
	w.pick(p.Pi)
	w.expect([]string{"尚未安装到 Pi"}, []string{"停用", "命令格式", "再按此格式输入", "复制命令"})
	w.pick(p.Codex)
	enableAlpha(t, w.a, p.Codex)
	w.view.Advance(time.Second)
	w.recheck(l)
	w.expect([]string{"在 Codex 中找到入口", "$alpha", "复制命令"}, []string{"停用", "检查受阻", "未核实。"})
}

// 移走入口前要知道还有谁在读。没有其他读者时不提影响。
func TestSurfaceDisabledOtherReaders(t *testing.T) {
	for _, tt := range []struct {
		name, rel string
		host      p.Host
		others    bool
	}{
		{"共享目录", ".agents/skills/alpha", p.Codex, true},
		{"Codex 专属目录", ".codex/skills/alpha", p.Codex, false},
		{"Claude Code 专属目录", ".claude/skills/alpha", p.Claude, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, l := disabledWindow(t, tt.host, map[p.Host]p.ExposureLevel{tt.host: p.Direct}, func(l p.Locations) func() {
				return func() {
					path := filepath.Join(l.Home, tt.rel)
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.Symlink(filepath.Join(l.Home, "alpha"), path); err != nil {
						t.Fatal(err)
					}
				}
			})
			if !tt.others {
				w.expect([]string{"仍会读取这里"}, []string{"也从这里读取", "移走会影响"})
				return
			}
			// 期望名单取自该入口的实际读者。
			var want []string
			for _, e := range w.a.Model().Inspection.Detail.Entries {
				if e.AsFound != filepath.Join(l.Home, tt.rel) {
					continue
				}
				for _, h := range e.Hosts {
					if h != tt.host {
						want = append(want, hostNames([]p.Host{h}))
					}
				}
			}
			if len(want) == 0 {
				t.Fatal("共享目录应有其他读者")
			}
			panel := w.expect([]string{"也从这里读取，移走会影响它们"}, nil)
			_, rest, _ := strings.Cut(panel, "仍会读取这里。")
			names, _, _ := strings.Cut(rest, "也从这里读取")
			for _, name := range want {
				if !strings.Contains(names, name) {
					t.Errorf("缺少读者 %s：%q", name, names)
				}
			}
			if strings.Contains(names, hostNames([]p.Host{tt.host})) {
				t.Errorf("所选 AI 不应列为其他读者：%q", names)
			}
		})
	}
}

// 写法不规范但指向本技能的索引行要列出；目标不存在的不算。
func TestSurfaceDisabledIrregularRow(t *testing.T) {
	for _, tt := range []struct {
		name, target string
		listed       bool
	}{{"指向原件", "alpha", true}, {"目标不存在", ".codex/skills/alpha", false}, {"指向其他技能", "other", false}} {
		t.Run(tt.name, func(t *testing.T) {
			var file, row string
			w, l := disabledWindow(t, p.Codex, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}, func(l p.Locations) func() {
				file = filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
				data, err := os.ReadFile(file)
				if err != nil {
					t.Fatal(err)
				}
				head, _, _ := strings.Cut(string(data), "\n")
				row = filepath.Join(l.Home, tt.target) + "/./SKILL.md"
				testkit.Write(t, filepath.Join(l.Home, "other/SKILL.md"), "其他技能")
				return func() { testkit.Write(t, file, head+"\nalpha\t示例\t"+row+"\n") }
			})
			if !tt.listed {
				w.clean("Codex")
				return
			}
			w.expect([]string{"已在 Codex 停用，但仍有残留", "索引里仍有这条记录", row}, append([]string{"仍会读取", "仍可读"}, disabledDenied...))
			if w.count(file) != 1 {
				t.Errorf("索引路径应出现一次\n%s", w.panel())
			}
			if err := os.RemoveAll(filepath.Dir(file)); err != nil {
				t.Fatal(err)
			}
			w.recheck(l)
			w.clean("Codex")
		})
	}
}

// 标记损坏或读不到时归属不明，不能说已撤回。
func TestSurfaceDisabledMarkerUnclear(t *testing.T) {
	for _, tt := range []struct {
		name  string
		spoil func(path string) error
	}{
		{"损坏", func(path string) error { return os.WriteFile(path, []byte("坏标记"), 0o644) }},
		{"不可读", func(path string) error { return os.Chmod(path, 0) }},
		// 标记本身有效，扫描不报问题，只有残留核对能发现。
		{"归属不符", func(path string) error {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return os.WriteFile(path, bytes.Replace(data, []byte(`"repositoryRelativePath":"`), []byte(`"repositoryRelativePath":"other`), 1), 0o644)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var entry, marker string
			w, l := disabledWindow(t, p.Codex, map[p.Host]p.ExposureLevel{p.Codex: p.Direct}, func(l p.Locations) func() {
				entry = filepath.Join(l.Home, ".codex/skills/alpha")
				marker = filepath.Join(entry, ".kitmesh-managed.json")
				restore := keepCopy(t, entry)
				return func() {
					restore()
					if err := tt.spoil(marker); err != nil {
						t.Fatal(err)
					}
				}
			})
			w.expect([]string{"部分位置无法确认", marker, "再点「重查」"}, append([]string{"入口已撤回"}, disabledDenied...))
			if err := os.RemoveAll(entry); err != nil {
				t.Fatal(err)
			}
			w.recheck(l)
			w.clean("Codex")
		})
	}
}

// 目录只是不可写时位置都读得到，只说明写入受限。
func TestSurfaceDisabledReadOnlyRoot(t *testing.T) {
	for _, tt := range []struct {
		name    string
		residue bool
		want    []string
	}{
		{"无残留", false, []string{"已在 Codex 停用", "已停用（入口已撤回），Codex 受限"}},
		{"有残留", true, []string{"已在 Codex 停用，但仍有残留"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, _ := disabledWindow(t, p.Codex, map[p.Host]p.ExposureLevel{p.Codex: p.Direct}, func(l p.Locations) func() {
				root := filepath.Join(l.Home, ".codex/skills")
				restore := keepCopy(t, filepath.Join(root, "alpha"))
				return func() {
					if tt.residue {
						restore()
					}
					if err := os.MkdirAll(root, 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.Chmod(root, 0o500); err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
				}
			})
			w.expect(append(tt.want, "此目录无法写入"), append([]string{"读不到", "无法读回", "无法确认"}, disabledDenied...))
		})
	}
}

// 使用检查列出不规范的行，不改变停用、解除和修复索引：仍整次拒绝，文件不变。
func TestSurfaceDisabledIrregularRowKeepsExit(t *testing.T) {
	exit := func(action app.ExitAction) func(t *testing.T, a *app.App) error {
		return func(t *testing.T, a *app.App) error {
			plan := a.PreviewExit("disabled-inspect", a.Model().Records.Managed[0].ID, action, p.Codex)
			if plan.ID != 0 {
				t.Errorf("不应签发确认 %+v", plan)
			}
			return plan.Err
		}
	}
	for _, tt := range []struct {
		name    string
		stopped bool
		act     func(t *testing.T, a *app.App) error
	}{
		{"停用", false, exit(app.ExitStopHost)},
		{"解除", false, exit(app.ExitRelease)},
		{"停用后解除", true, exit(app.ExitRelease)},
		{"修复索引", false, func(_ *testing.T, a *app.App) error {
			return a.ConfirmIndexAction(a.PreviewIndexRepair(p.Codex).ID)
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			file := filepath.Join(l.Home, ".codex/skills/kitmesh-skill-index/catalog.tsv")
			data, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			table := string(data)
			if tt.stopped {
				stopAlpha(t, a, p.Codex)
				table, _, _ = strings.Cut(table, "\n")
				table += "\n"
			}
			testkit.Write(t, file, table+"alpha\t示例\t"+l.Home+"/alpha/./SKILL.md\n")
			a.Rescan()
			surfaceWindow{t: t}.sameFiles(l, tt.name, func() {
				if err := tt.act(t, a); err == nil || !strings.Contains(err.Error(), file) || !strings.Contains(err.Error(), "索引中有无效或重复的行") {
					t.Errorf("应因 %s 拒绝：%v", file, err)
				}
			})
		})
	}
}

// twoCheckouts 接管一份检出后再放入同源的另一份，使未受管的排在前面，返回未受管的技能目录。
func twoCheckouts(t *testing.T, level p.ExposureLevel, stop bool) (surfaceWindow, p.Locations, p.CanonicalPath) {
	t.Helper()
	l := testkit.New(t)
	hold := filepath.Join(l.Home, "hold")
	managed := filepath.Join(l.Home, ".codex", "skills", "one")
	for _, root := range []string{managed, hold} {
		testkit.Write(t, filepath.Join(root, "alpha", "SKILL.md"), "---\nname: alpha\ndescription: alpha 技能\n---\n正文\n")
		testkit.Repository(t, root, "https://github.com/Demo/one.git")
	}
	sourceHostsWithGitCmd(t, l, "codex", "claude", "pi")
	a := app.Open(l)
	row := a.Model().Catalog.Skills[0]
	a.PreviewTakeover("disabled-inspect", row.RowID)
	plan := a.SelectTakeover(row.Dir, map[p.Host]p.ExposureLevel{p.Pi: level})
	if plan.ID == 0 || plan.Err != nil {
		t.Fatalf("接管预览失败 %+v", plan)
	}
	if err := a.ConfirmExposurePlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	if stop {
		stopAlpha(t, a, p.Pi)
	}
	first := filepath.Join(l.Home, ".claude", "skills", "one")
	if err := os.MkdirAll(filepath.Dir(first), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(hold, first); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	s := a.Model().Catalog.Skills
	if len(s) != 1 || len(s[0].Checkouts) != 2 || string(s[0].Dir) != filepath.Join(first, "alpha") {
		t.Fatalf("夹具应为两份检出、未受管的在前：%+v", s)
	}
	return openSurfaceWindow(t, a, l), l, row.Dir
}

// 同源另有一份未受管检出排在前面时，主列表与结果行打开的使用检查都按受管的那一份核对。
func TestSurfaceOtherCheckout(t *testing.T) {
	for _, tt := range []struct {
		name  string
		level p.ExposureLevel
		stop  bool
		title string
		usage string
	}{
		{"常驻", p.Direct, false, "在 Pi 中找到入口", "常驻"},
		{"按需", p.Indexed, false, "在 Pi 中找到入口", "按需"},
		{"仅手动", p.ManualOnly, false, "在 Pi 中找到入口", "仅手动"},
		{"停用", p.Direct, true, "已在 Pi 停用", "已停用"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, l, managed := twoCheckouts(t, tt.level, tt.stop)
			id := w.a.Model().Records.Managed[0].ID
			target, scope := resolveInspectTarget(w.a.Model(), id, managed, "", p.Pi, "alpha")
			w.sameFiles(l, "结果行打开", func() { w.a.InspectSkill(target, scope); w.view.Advance(time.Second) })
			result := w.expect([]string{tt.title, tt.usage}, []string{"尚未安装", "检查受阻"})
			w.click("关闭")
			w.sameFiles(l, "主列表打开", func() { w.open("one"); w.pick(p.Pi) })
			if list := w.expect([]string{tt.title, tt.usage}, []string{"尚未安装", "检查受阻"}); list != result {
				t.Errorf("主列表与结果行显示不同\n主列表：%s\n结果行：%s", list, result)
			}
			if got := w.a.Model().Inspection.Detail.Original; got != managed {
				t.Errorf("原件应为受管的那一份 %s，得到 %s", managed, got)
			}
			w.recheck(l)
			if again := w.panel(); again != result {
				t.Errorf("重查后显示不同\n%s", again)
			}
			w.pick(p.Codex)
			w.pick(p.Pi)
			if again := w.panel(); again != result {
				t.Errorf("切走再切回后显示不同\n%s", again)
			}
		})
	}
}

// 受管入口有问题时，主列表与结果行打开都照实说明。
func TestSurfaceOtherCheckoutBroken(t *testing.T) {
	for _, tt := range []struct {
		name string
		stop bool
		want []string
	}{
		{"缺失", false, []string{"检查受阻"}},
		{"损坏", false, []string{"读不到技能位置"}},
		{"停用后残留", true, []string{"已在 Pi 停用，但仍有残留", "KitMesh 的入口仍在这里"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, l, managed := twoCheckouts(t, p.Direct, false)
			m := w.a.Model().Records.Managed[0]
			entry := filepath.Join(l.Home, ".pi/agent/skills", m.DirectorySlug)
			if _, err := os.Stat(filepath.Join(entry, "SKILL.md")); err != nil {
				t.Fatal(err)
			}
			switch {
			case tt.stop:
				restore := keepCopy(t, entry)
				stopAlpha(t, w.a, p.Pi)
				restore()
			case tt.name == "缺失":
				if err := os.RemoveAll(entry); err != nil {
					t.Fatal(err)
				}
			default:
				testkit.Write(t, filepath.Join(entry, ".kitmesh-managed.json"), "{")
			}
			w.a.Rescan()
			deny := []string{"尚未安装"}
			if tt.stop {
				deny = disabledDenied
			}
			w.sameFiles(l, "主列表打开", func() { w.open("one"); w.pick(p.Pi) })
			w.expect(append(tt.want, entry), deny)
			w.click("关闭")
			target, scope := resolveInspectTarget(w.a.Model(), m.ID, managed, "", p.Pi, "alpha")
			w.sameFiles(l, "结果行打开", func() { w.a.InspectSkill(target, scope); w.view.Advance(time.Second) })
			w.expect(append(tt.want, entry), deny)
		})
	}
}

// 原件已失联、列表里没有对应行时，结果行按目录和原名打开。
func TestResultInspectLostOriginal(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	a := installAlpha(t, l, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
	managed := a.Model().Records.Managed[0]
	dir := p.CanonicalPath(filepath.Join(string(managed.CheckoutRoot), filepath.FromSlash(managed.ID.RelativeDir)))
	if err := os.RemoveAll(string(dir)); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	row, scope := resolveInspectTarget(a.Model(), managed.ID, dir, "", p.Codex, "alpha")
	if want := (p.Row{RowID: p.RowID(dir), Dir: dir, Name: "alpha"}); row != want || scope != (p.SurfaceScope{Host: p.Codex}) {
		t.Errorf("应按目录和原名打开：%+v %+v", row, scope)
	}
}

// 停用时所选 AI 不可用只算受限，不算位置读不到。其他 AI 的同类问题仍保留。
func TestSurfaceDisabledUnavailableHosts(t *testing.T) {
	w, l := disabledWindow(t, p.Codex, map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Claude: p.Direct}, func(l p.Locations) func() {
		return func() {
			for _, name := range []string{"codex", "claude"} {
				if err := os.Remove(filepath.Join(l.Home, "bin", name)); err != nil {
					t.Fatal(err)
				}
			}
		}
	})
	w.expect([]string{"已在 Codex 停用", noClaudeApp, "Codex 受限"}, append([]string{"读不到", "无法读回", "无法确认"}, disabledDenied...))
	var paths []string
	for _, issue := range w.a.Model().Inspection.Report.Issues {
		paths = append(paths, issue.Path)
	}
	if slices.Contains(paths, filepath.Join(l.Home, ".codex/skills")) {
		t.Errorf("所选 AI 的目录不应算读不到：%v", paths)
	}
	if !slices.Contains(paths, filepath.Join(l.Home, ".claude/skills")) {
		t.Errorf("其他 AI 的问题应保留：%v", paths)
	}
}

// 受管检出整份消失、只剩未受管的那份时，指出受管原件有问题，不说成没安装，也不说那里仍可读。
func TestSurfaceOtherCheckoutManagedGone(t *testing.T) {
	for _, tt := range []struct {
		name string
		stop bool
		want string
		deny []string
	}{
		{"启用", false, "检查受阻，暂时无法确认是否可用", []string{"停用", "尚未安装", "中找到入口"}},
		{"停用", true, "已在 Pi 停用，但部分位置无法确认", append([]string{"仍可读到", "仍会读取", "这里是技能原件"}, disabledDenied...)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			w, l, managed := twoCheckouts(t, p.Direct, tt.stop)
			if err := os.RemoveAll(filepath.Dir(string(managed))); err != nil {
				t.Fatal(err)
			}
			w.a.Rescan()
			w.view.Advance(time.Second)
			check := func() string {
				if w.count(string(managed)) != 1 {
					t.Errorf("受管原件路径应出现一次\n%s", w.panel())
				}
				return w.expect([]string{tt.want}, tt.deny)
			}
			w.sameFiles(l, "打开", func() { w.open("one"); w.pick(p.Pi) })
			list := check()
			w.recheck(l)
			check()
			w.click("关闭")
			target, scope := resolveInspectTarget(w.a.Model(), w.a.Model().Records.Managed[0].ID, managed, "", p.Pi, "alpha")
			w.sameFiles(l, "结果行打开", func() { w.a.InspectSkill(target, scope); w.view.Advance(time.Second) })
			if result := check(); result != list {
				t.Errorf("结果行与主列表应一致\n%s\n%s", result, list)
			}
		})
	}
}

// 单检出、受管的在前、没有受管记录和项目范围都沿用原来的行。
func TestSurfaceOtherCheckoutUnchanged(t *testing.T) {
	same := func(w surfaceWindow, row p.Row) {
		w.t.Helper()
		if got := inspectRow(w.a.Model(), w.a.Model().Catalog.Skills[0].ID, row); got != row {
			w.t.Errorf("应沿用原来的行 %+v，得到 %+v", row, got)
		}
	}
	for name, move := range map[string]string{"单检出": "", "受管在前": ".codex/skills/two"} {
		t.Run(name, func(t *testing.T) {
			w, l, managed := twoCheckouts(t, p.Direct, false)
			other := filepath.Join(l.Home, ".claude/skills/one")
			if move == "" {
				if err := os.RemoveAll(other); err != nil {
					t.Fatal(err)
				}
			} else if err := os.Rename(other, filepath.Join(l.Home, move)); err != nil {
				t.Fatal(err)
			}
			w.a.Rescan()
			w.view.Advance(time.Second)
			row := w.a.Model().Catalog.Skills[0].Row
			if row.Dir != managed {
				t.Fatalf("夹具应为受管的在前 %+v", row)
			}
			same(w, row)
			w.open("one")
			w.pick(p.Pi)
			w.expect([]string{"在 Pi 中找到入口", "复制命令", "/skill:alpha"}, []string{"检查受阻", "尚未安装"})
		})
	}
	t.Run("没有受管记录", func(t *testing.T) {
		l := testkit.New(t)
		for _, root := range []string{".claude/skills/one", ".codex/skills/one"} {
			testkit.Write(t, filepath.Join(l.Home, root, "alpha/SKILL.md"), "---\nname: alpha\ndescription: alpha 技能\n---\n")
			testkit.Repository(t, filepath.Join(l.Home, root), "https://github.com/Demo/one.git")
		}
		sourceHostsWithGitCmd(t, l, "pi")
		a := app.Open(l)
		w := openSurfaceWindow(t, a, l)
		if len(a.Model().Catalog.Skills) != 1 {
			t.Fatalf("应合成一行 %+v", a.Model().Catalog.Skills)
		}
		same(w, a.Model().Catalog.Skills[0].Row)
		w.open("one")
		w.pick(p.Pi)
		w.expect([]string{"尚未安装到 Pi"}, []string{"检查受阻", "停用"})
	})
	t.Run("个人行切到项目", func(t *testing.T) {
		w, l, _ := twoCheckouts(t, p.Direct, false)
		root := filepath.Join(l.Home, "Atlas")
		testkit.Write(t, filepath.Join(root, ".pi/skills/alpha/SKILL.md"), "---\nname: alpha\ndescription: 项目自己的\n---\n")
		if err := w.a.AddProject(root); err != nil {
			t.Fatal(err)
		}
		m := w.a.Model()
		i := slices.IndexFunc(m.Catalog.Skills, func(s p.Skill) bool { return s.Workspace == "" })
		row, scope := m.Catalog.Skills[i].Row, p.SurfaceScope{Host: p.Pi, Workspace: p.CanonicalPath(root)}
		show := func(row p.Row) string {
			w.a.InspectSkill(row, scope)
			w.view.Advance(time.Second)
			return w.panel()
		}
		if before, after := show(row), show(inspectRow(m, m.Catalog.Skills[i].ID, row)); before != after {
			t.Errorf("项目范围的检查不应随个人受管检出改变\n%s\n%s", before, after)
		}
		w.expect(nil, []string{"在 Pi 中找到入口"})
		if d := w.a.Model().Inspection.Detail; d.Original != "" || len(d.Checkouts) != 0 {
			t.Errorf("项目范围不应带出个人原件与检出 %+v", d)
		}
		for _, r := range m.Catalog.Unattributed {
			if r.Workspace != "" {
				same(w, r)
			}
		}
	})
}
