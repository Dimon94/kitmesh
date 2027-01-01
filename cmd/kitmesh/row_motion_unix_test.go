//go:build !windows

package main

import (
	"fmt"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	"github.com/egoist/mygo/ui"
)

func TestInitialSkillListFade(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, reduce := range []bool{false, true} {
			t.Run(fmt.Sprintf("dark=%t/reduce=%t", dark, reduce), func(t *testing.T) {
				loc := testkit.New(t)
				for _, name := range []string{"alpha", "beta"} {
					testkit.Write(t, filepath.Join(loc.Home, ".agents", "skills", name, "SKILL.md"), "---\nname: "+name+"\ndescription: 示例\n---\n正文")
				}
				posted := make(chan func(), 8)
				a := app.OpenWithPost(loc, func(fn func()) { posted <- fn })
				defer a.TerminateInFlight()
				v := ui.NewTesterWith(func() {
					setTheme()
					windowContent(a, loc, newWindowState(a), ui.NewSignal(false))
				}, 860, 640,
					ui.TesterOptions{Dark: dark, Preferences: ui.Preferences{ReduceMotion: reduce}})
				defer v.Close()
				const skeleton = "正在读取技能…"
				if _, ok := v.AccessByRole(ui.RoleStatus, skeleton); ok {
					t.Fatal("等待刚开始就显示骨架")
				}
				blank := v.Image()
				v.Advance(uimotion.DelayShow)
				placeholder := sampleFrame(v)
				placeholderTime := v.Now()
				skeletonBounds := placeholder.rect(t, skeleton)
				v.Advance(uimotion.MinDwell / 2)
				if reduce && cropDiff(placeholder.img, v.Image(), skeletonBounds) != 0 {
					t.Error("减少动态效果时骨架仍在起伏")
				}
				select {
				case publish := <-posted:
					publish()
				case <-time.After(10 * time.Second):
					t.Fatal("未收到首次扫描结果")
				}
				v.Frame()
				if _, ok := v.AccessByRole(ui.RoleStatus, skeleton); !ok {
					t.Fatal("骨架在达到最短停留时间前撤下")
				}
				for {
					v.Frame()
					if _, ok := v.AccessByRole(ui.RoleStatus, skeleton); !ok {
						break
					}
					if _, ok := v.AccessNamed("alpha　示例"); ok {
						t.Fatal("骨架停留期间已显示列表")
					}
					if v.Now().Sub(placeholderTime) > uimotion.MinDwell {
						t.Fatal("扫描完成后骨架未撤下")
					}
				}
				start := v.Now()
				frames := []motionFrame{sampleFrame(v)}
				for v.Now().Sub(start) < 160*time.Millisecond {
					v.Frame()
					frames = append(frames, sampleFrame(v))
				}
				v.Advance(160 * time.Millisecond)
				last := sampleFrame(v)
				for _, label := range []string{"alpha　示例", "beta　示例"} {
					row := last.rect(t, label)
					blankDiff := cropDistance(blank, last.img, row)
					if blankDiff == 0 || cropDiff(frames[0].img, last.img, row) < 0.02 {
						t.Fatalf("%s 缺少从首帧到稳定画面的淡入", label)
					}
					for i, frame := range frames {
						if frame.rect(t, label) != row {
							t.Errorf("第 %d 帧 %s 位置变化", i, label)
						}
						if ratio := cropDistance(frame.img, last.img, row) / blankDiff; ratio >= 0.8 {
							t.Errorf("第 %d 帧 %s 接近空白，差值达到空底的 %.1f%%", i, label, 100*ratio)
						}
					}
					t.Logf("%s 首帧与最终画面的像素差为空底的 %.1f%%", label, 100*cropDistance(frames[0].img, last.img, row)/blankDiff)
					if reduce && (cropDiff(frames[3].img, last.img, row) < 0.02 || cropDiff(frames[7].img, last.img, row) > 0.01) {
						t.Errorf("%s 应在 48 ms 帧仍在淡入，在 112 ms 帧完成 100 ms 淡入", label)
					}
					if cropDiff(frames[len(frames)-1].img, last.img, row) > 0.01 {
						t.Errorf("%s 在 160 ms 后仍未稳定", label)
					}
				}
			})
		}
	}
}

func TestSkillListSearchFilterAndScopeShowRowsImmediately(t *testing.T) {
	for _, reduce := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduce=%t", reduce), func(t *testing.T) {
			loc := testkit.New(t)
			testkit.SourceHosts(t, loc, "codex", "claude")
			write := func(root, name string) {
				testkit.Write(t, filepath.Join(root, "skills", name, "SKILL.md"), "---\nname: "+name+"\ndescription: 示例\n---\n正文")
			}
			write(filepath.Join(loc.Home, ".agents"), "alpha")
			write(filepath.Join(loc.Home, ".claude"), "beta")
			project := filepath.Join(loc.Home, "Atlas")
			for i := range 5 {
				write(filepath.Join(project, ".agents"), fmt.Sprintf("project-%d", i))
			}
			a := app.Open(loc)
			defer a.TerminateInFlight()
			if err := a.AddProject(project); err != nil {
				t.Fatal(err)
			}
			v := ui.NewTesterWith(func() {
				setTheme()
				windowContent(a, loc, newWindowState(a), ui.NewSignal(false))
			}, 860, 640, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: reduce}})
			defer v.Close()
			click := func(label string) {
				t.Helper()
				if err := v.Click(label); err != nil {
					t.Fatal(err, v.Texts())
				}
			}
			check := func(label, absent string) {
				t.Helper()
				first := sampleFrame(v)
				row := first.rect(t, label)
				// 只比较行标题所在区域，排除右侧筛选菜单和按钮。
				title := ui.Rect{X: row.X, Y: row.Y, W: min(row.W, 180), H: row.H}
				for range 11 {
					frame := sampleFrame(v)
					if frame.rect(t, label) != row || cropDiff(first.img, frame.img, title) > 0.01 {
						t.Fatalf("%s 未在首帧完整原位显示", label)
					}
					if _, ok := frame.rects[absent]; ok {
						t.Fatalf("仍显示 %s", absent)
					}
					v.Frame()
				}
			}
			click("搜索 7 个技能")
			v.Type("alpha")
			check("alpha　示例", "beta　示例")
			v.Key(ui.Cmd, ui.KeyA)
			v.Key(0, ui.KeyBackspace)
			clickAll(t, v, "筛选", "宿主")
			click("Codex")
			check("alpha　示例", "beta　示例")
			v.Key(0, ui.KeyEscape)
			clickAll(t, v, "清除筛选", "范围：个人")
			click("全部项目 · 5 个技能")
			// 最后一行处于范围菜单下方，像素检查不受菜单退场影响。
			check("project-4　示例", "alpha　示例")
		})
	}
}

func cropDistance(a, b *image.RGBA, r ui.Rect) float64 {
	scale := float32(a.Bounds().Dx()) / 860
	var total float64
	for y := int(r.Y * scale); y < int((r.Y+r.H)*scale); y++ {
		for x := int(r.X * scale); x < int((r.X+r.W)*scale); x++ {
			pa, pb := a.RGBAAt(x, y), b.RGBAAt(x, y)
			total += math.Abs(float64(pa.R)-float64(pb.R)) + math.Abs(float64(pa.G)-float64(pb.G)) + math.Abs(float64(pa.B)-float64(pb.B))
		}
	}
	return total
}

// rowMotionWindow 装入同一 kit 下已接管的 alpha 与 beta，展开卡片后返回窗口。
func rowMotionWindow(t *testing.T) (*app.App, *ui.Tester) {
	t.Helper()
	l := testkit.New(t)
	repo := filepath.Join(l.Home, "kit")
	alphaDir := filepath.Join(repo, "skills", "alpha")
	betaDir := filepath.Join(repo, "skills", "beta")
	testkit.Write(t, filepath.Join(alphaDir, "SKILL.md"), "---\nname: alpha\ndescription: 目标技能\n---\n# alpha\n")
	testkit.Write(t, filepath.Join(betaDir, "SKILL.md"), "---\nname: beta\ndescription: 邻近技能\n---\n# beta\n")
	testkit.Repository(t, repo, "https://github.com/demo/kit.git")
	sourceHostsWithGitCmd(t, l, "codex", "pi", "antigravity")
	seeds := filepath.Join(l.Home, ".claude", "skills")
	if err := os.MkdirAll(seeds, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{"alpha-seed": alphaDir, "beta-seed": betaDir} {
		if err := os.Symlink(dir, filepath.Join(seeds, name)); err != nil {
			t.Fatal(err)
		}
	}
	a := app.Open(l)
	for _, sk := range a.Model().Catalog.Skills {
		if sk.Dir != p.CanonicalPath(alphaDir) && sk.Dir != p.CanonicalPath(betaDir) {
			continue
		}
		c := a.PreviewTakeover(sk.Name, sk.RowID)
		if c.Err != nil || len(c.Candidates) == 0 {
			t.Fatalf("接管预览 %s 失败：%+v", sk.Name, c)
		}
		c = a.SelectTakeover(c.Candidates[0].Original.Path, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.Indexed, p.Antigravity: p.Indexed})
		if err := a.ConfirmExposurePlan(c.ID); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"alpha-seed", "beta-seed"} {
		_ = os.Remove(filepath.Join(seeds, name))
	}
	a.Rescan()
	state := newWindowState(a)
	v := ui.NewTester(func() { mainWindow(a, l, state) }, 860, 720)
	t.Cleanup(v.Close)
	clickAll(t, v, "展开 kit")
	return a, v
}

// #258：停用、解除管理的结果插入或确认卡收起时，beta 行不得滑过 alpha 结果和卡片页脚，alpha 首帧即可见。
func TestRowMotionStopAllAndReleaseKeepNeighborsInPlace(t *testing.T) {
	for _, mode := range []struct {
		name   string
		reduce bool
	}{{"常规动效", false}, {"减少动态效果", true}} {
		t.Run(mode.name, func(t *testing.T) {
			_, v := rowMotionWindow(t)
			v.SetReduceMotion(mode.reduce)

			clickAll(t, v, "更多 alpha", "全部停用")
			stop := confirmAndSample(t, v, "确认停用")
			for i, f := range stop {
				beta := f.rect(t, "beta　邻近技能")
				footer := f.rect(t, "2 个技能来自 kit")
				for name, r := range f.rects {
					if strings.HasPrefix(name, "alpha · ") && strings.Contains(name, "已停用") || strings.HasPrefix(name, "使用位置　alpha") {
						if intersects(beta, r) {
							t.Errorf("停用后第 %d 帧 beta 行 %s 压住 %q %s", i, fmtRect(beta), name, fmtRect(r))
						}
					}
				}
				if beta.Y+beta.H > footer.Y {
					t.Errorf("停用后第 %d 帧 beta 行 %s 越过页脚 %s", i, fmtRect(beta), fmtRect(footer))
				}
			}

			v.Advance(time.Second)
			clickAll(t, v, "更多 alpha", "移除")
			release := confirmAndSample(t, v, "确认解除管理")
			settled := release[len(release)-1]
			for i, f := range release {
				beta := f.rect(t, "beta　邻近技能")
				footer := f.rect(t, "2 个技能来自 kit")
				if beta.Y+beta.H > footer.Y {
					t.Errorf("解除后第 %d 帧 beta 行 %s 越过页脚「2 个技能来自 kit」%s", i, fmtRect(beta), fmtRect(footer))
				}
			}
			alpha := settled.rect(t, "alpha　目标技能")
			if d := cropDiff(release[0].img, settled.img, alpha); d > 0.1 {
				t.Errorf("解除后首帧 alpha 行与稳定后不一致（最大像素差 %.3f），首帧未完整显示", d)
			}
		})
	}
}

type motionFrame struct {
	rects map[string]ui.Rect
	img   *image.RGBA
}

func (f motionFrame) rect(t *testing.T, name string) ui.Rect {
	t.Helper()
	r, ok := f.rects[name]
	if !ok {
		t.Fatalf("帧内缺少 %q", name)
	}
	return r
}

// confirmAndSample 点击确认后逐帧采样 400ms，覆盖 Row 的进入与退出时长。Click 已推进一帧，首个样本就是点击当帧。
func confirmAndSample(t *testing.T, v *ui.Tester, label string) []motionFrame {
	t.Helper()
	if err := v.Click(label); err != nil {
		t.Fatalf("点击 %q 失败：%v", label, err)
	}
	frames := []motionFrame{sampleFrame(v)}
	for range 25 {
		v.Frame()
		frames = append(frames, sampleFrame(v))
	}
	return frames
}

func sampleFrame(v *ui.Tester) motionFrame {
	f := motionFrame{rects: map[string]ui.Rect{}, img: v.Image()}
	for _, n := range v.AccessAll() {
		if n.Bounds.H > 0 {
			f.rects[n.Name] = n.Bounds
		}
	}
	return f
}

func intersects(a, b ui.Rect) bool {
	return a.X < b.X+b.W && b.X < a.X+a.W && a.Y < b.Y+b.H && b.Y < a.Y+a.H
}

// cropDiff 返回两帧在窗口坐标 r 内的最大通道差（0–1）。淡入中的文字与稳定帧差异远超抗锯齿误差。
func cropDiff(a, b *image.RGBA, r ui.Rect) float64 {
	scale := float32(a.Bounds().Dx()) / 860
	x0, y0 := int(r.X*scale), int(r.Y*scale)
	x1, y1 := int((r.X+r.W)*scale), int((r.Y+r.H)*scale)
	var most float64
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			pa, pb := a.RGBAAt(x, y), b.RGBAAt(x, y)
			most = max(most, math.Abs(float64(pa.R)-float64(pb.R)), math.Abs(float64(pa.G)-float64(pb.G)), math.Abs(float64(pa.B)-float64(pb.B)))
		}
	}
	return most / 255
}

func fmtRect(r ui.Rect) string { return fmt.Sprintf("x=%.1f y=%.1f w=%.1f h=%.1f", r.X, r.Y, r.W, r.H) }
