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
	"github.com/egoist/mygo/ui"
)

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
			clickAll(t, v, "更多 alpha", "解除管理")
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
