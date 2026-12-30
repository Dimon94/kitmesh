//go:build !windows

package app_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func exposureClaim(t *testing.T, a *app.App, item p.Selection, level p.ExposureLevel) {
	t.Helper()
	if !slices.ContainsFunc(a.Model().Records.Claims, func(c p.Claim) bool {
		return c.ID == item.ID && c.Host == item.Host && c.Level == level
	}) {
		t.Fatalf("%s 登记未保持在 %s", item.Host, level)
	}
}

func chmodPath(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func indexModeFixture(t *testing.T, mode p.IndexMode, host p.Host, initial p.ExposureLevel) (p.Locations, *app.App, p.Skill, p.Original, string) {
	t.Helper()
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "antigravity", "codex")
	table := "catalog.tsv"
	if mode == p.CLIIndex {
		exe, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		helper := filepath.Join(filepath.Dir(exe), "kitmesh-skill-search")
		f, err := os.OpenFile(helper, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0755)
		switch {
		case err == nil:
			if err := f.Close(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(helper) })
		case !os.IsExist(err):
			t.Fatal(err)
		}
		reg := registry.New(l)
		if _, err := reg.Load(); err != nil {
			t.Fatal(err)
		}
		if _, err := reg.Commit(registry.SetIndexMode(host, mode)); err != nil {
			t.Fatal(err)
		}
		table = "index.json"
	}
	a, one, original := batch1InstallPersonal(t, l, "one", map[p.Host]p.ExposureLevel{host: initial})
	root := ".gemini/config/skills"
	if host == p.Codex {
		root = ".codex/skills"
	}
	return l, a, one, original, filepath.Join(l.Home, root, "kitmesh-skill-index", table)
}

func TestS6IndexWithdrawalRejectsEditedSelectedRow(t *testing.T) {
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		t.Run(string(mode), func(t *testing.T) {
			l, _, one, o, table := indexModeFixture(t, mode, p.Antigravity, p.Indexed)
			a, two, q := batch1InstallPersonal(t, l, "two", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			items := []p.Selection{
				batch2Selection(t, a, one.ID, o.Path, p.Antigravity, p.Direct),
				batch2Selection(t, a, two.ID, q.Path, p.Codex, p.Disabled),
			}
			plan := planScopedIndex(t, a, items, 2)
			chmodPath(t, filepath.Dir(table), 0500)
			first := a.ConfirmExposurePlan(plan.ID)
			chmodPath(t, filepath.Dir(table), 0755)
			if first == nil {
				t.Fatal("应报告撤回失败")
			}
			old := readFile(t, table)
			custom := bytes.Replace(old, []byte("说明 one"), []byte("HAND EDITED"), 1)
			if bytes.Equal(old, custom) {
				t.Fatal("缺少测试行")
			}
			testkit.Write(t, table, string(custom))
			retry := planScopedIndex(t, a, items, 1)
			if err := a.ConfirmExposurePlan(retry.ID); err == nil || !strings.Contains(err.Error(), table) {
				t.Errorf("应定位待撤的手写行：%v", err)
			}
			if got, err := os.ReadFile(table); err != nil || !bytes.Equal(got, custom) {
				t.Fatalf("手写行受损：%s %v", got, err)
			}
			exposureClaim(t, a, items[0], p.Indexed)
			exposureClaim(t, a, items[1], p.Disabled)
		})
	}
}

func TestS6IndexWithdrawalBindsDirectory(t *testing.T) {
	for _, mode := range []p.IndexMode{p.StaticIndex, p.CLIIndex} {
		t.Run(string(mode), func(t *testing.T) {
			for _, change := range []string{"出现", "链接", "替换", "外改", "无关改档"} {
				t.Run(change, func(t *testing.T) {
					l, a, one, o, table := indexModeFixture(t, mode, p.Antigravity, p.Indexed)
					dir := filepath.Dir(table)
					item := batch2Selection(t, a, one.ID, o.Path, p.Antigravity, p.Direct)
					if change == "出现" || change == "无关改档" {
						if err := os.Remove(table); err != nil {
							t.Fatal(err)
						}
					}
					if change == "无关改档" {
						var two p.Skill
						var q p.Original
						a, two, q = batch1InstallPersonal(t, l, "two", map[p.Host]p.ExposureLevel{p.Antigravity: p.Direct})
						item = batch2Selection(t, a, two.ID, q.Path, p.Antigravity, p.ManualOnly)
					}
					move := func() {
						t.Helper()
						if err := os.Rename(dir, dir+".away"); err != nil {
							t.Fatal(err)
						}
					}
					if change == "出现" {
						move()
					}
					if change == "无关改档" {
						reg := registry.New(l)
						if _, err := reg.Load(); err != nil {
							t.Fatal(err)
						}
						if _, err := reg.Commit(registry.SetExposure([]p.Claim{{ID: one.ID, Host: p.Antigravity, Level: p.Direct}})); err != nil {
							t.Fatal(err)
						}
						a.Rescan()
					}
					plan := planScopedIndex(t, a, []p.Selection{item}, 1)
					raw := batch1RegistryBytes(t, l)
					switch change {
					case "出现":
						if err := os.Rename(dir+".away", dir); err != nil {
							t.Fatal(err)
						}
					case "链接":
						move()
						if err := os.Symlink(dir+".away", dir); err != nil {
							t.Fatal(err)
						}
					case "替换":
						move()
						if err := os.Mkdir(dir, 0755); err != nil {
							t.Fatal(err)
						}
						entries, err := os.ReadDir(dir + ".away")
						if err != nil {
							t.Fatal(err)
						}
						for _, entry := range entries {
							src, dst := filepath.Join(dir+".away", entry.Name()), filepath.Join(dir, entry.Name())
							if entry.Type()&os.ModeSymlink != 0 {
								link, err := os.Readlink(src)
								if err != nil {
									t.Fatal(err)
								}
								if err := os.Symlink(link, dst); err != nil {
									t.Fatal(err)
								}
							} else {
								testkit.Write(t, dst, string(readFile(t, src)))
							}
						}
					case "外改":
						marker := filepath.Join(dir, ".kitmesh-managed.json")
						testkit.Write(t, marker, string(readFile(t, marker))+"\n")
					}
					err := a.ConfirmExposurePlan(plan.ID)
					if change == "无关改档" {
						if err != nil {
							t.Fatal(err)
						}
					} else if err == nil || !bytes.Equal(batch1RegistryBytes(t, l), raw) {
						t.Errorf("目录变化仍提交登记：%v", err)
					}
					if _, err := os.Lstat(dir); err != nil {
						t.Fatalf("目录或链接被撤回：%v", err)
					}
				})
			}
		})
	}
}

func TestS6IndexWithdrawalRetriesTwoSlotsAndMissingTable(t *testing.T) {
	t.Run("同宿主两项", func(t *testing.T) {
		f := newScopedIndexFixture(t)
		items := f.choose(t, p.Antigravity, p.ManualOnly, p.Direct)
		plan := planScopedIndex(t, f.app, items, 2)
		dir := filepath.Dir(f.table)
		chmodPath(t, dir, 0500)
		err := f.app.ConfirmExposurePlan(plan.ID)
		chmodPath(t, dir, 0755)
		if err == nil {
			t.Fatal("撤行应失败")
		}
		plan = planScopedIndex(t, f.app, items, 2)
		if err := f.app.ConfirmExposurePlan(plan.ID); err != nil {
			t.Fatal(err)
		}
		exposureClaim(t, f.app, items[0], p.ManualOnly)
		exposureClaim(t, f.app, items[1], p.Direct)
	})
	t.Run("缺表末位", func(t *testing.T) {
		l, a, one, o, table := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.Indexed)
		if err := os.Remove(table); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(filepath.Dir(table), "user.txt")
		testkit.Write(t, path, "用户文件")
		item := batch2Selection(t, a, one.ID, o.Path, p.Antigravity, p.Direct)
		plan := planScopedIndex(t, a, []p.Selection{item}, 1)
		if err := a.ConfirmExposurePlan(plan.ID); err == nil {
			t.Fatal("用户文件应阻断")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		plan = planScopedIndex(t, a, []p.Selection{item}, 1)
		rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
		if len(plan.ExitGuidance) != 1 || plan.ExitGuidance[0].RulePath != rule {
			t.Fatal("重选遗漏末位指引")
		}
		if err := a.ConfirmExposurePlan(plan.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(rule); !os.IsNotExist(err) {
			t.Fatalf("指引残留：%v", err)
		}
	})
}

func TestS6IndexWithdrawalCommitFailureRetries(t *testing.T) {
	f := newScopedIndexFixture(t)
	item := f.choose(t, p.Codex, p.Disabled, p.Direct)[1:]
	plan := planScopedIndex(t, f.app, item, 1)
	root := support(f.loc)
	chmodPath(t, root, 0500)
	first := f.app.ConfirmExposurePlan(plan.ID)
	chmodPath(t, root, 0700)
	if first == nil {
		t.Fatal("应报告提交失败")
	}
	if table := readFile(t, f.table); bytes.Contains(table, []byte("/two/SKILL.md")) || !bytes.Contains(table, []byte("/one/SKILL.md")) {
		t.Fatalf("提交失败前未按范围撤行：%s", table)
	}
	exposureClaim(t, f.app, item[0], p.Indexed)
	plan = planScopedIndex(t, f.app, item, 1)
	if err := f.app.ConfirmExposurePlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	exposureClaim(t, f.app, item[0], p.Direct)
}

func TestS6IndexWithdrawalRejectsUnownedLegacyRow(t *testing.T) {
	l, a, one, original, table := indexModeFixture(t, p.StaticIndex, p.Antigravity, p.Indexed)
	reg := registry.New(l)
	if _, err := reg.Load(); err != nil {
		t.Fatal(err)
	}
	if _, err := reg.Commit(registry.SetExposure([]p.Claim{{ID: one.ID, Host: p.Antigravity, Level: p.Direct}})); err != nil {
		t.Fatal(err)
	}
	a = app.Open(l)
	selected := batch2Selection(t, a, one.ID, original.Path, p.Antigravity, p.Direct)
	before := readFile(t, table)
	plan := planScopedIndex(t, a, []p.Selection{selected}, 1)
	if err := a.ConfirmExposurePlan(plan.ID); err == nil || !strings.Contains(err.Error(), "/one/SKILL.md") || !bytes.Equal(before, readFile(t, table)) {
		t.Fatalf("旧登记的不一致行被改动或未定位：%v", err)
	}
}

func TestS6ScopedChangeKeepsManualIndexRows(t *testing.T) {
	for _, bulk := range []bool{false, true} {
		name := "单项"
		if bulk {
			name = "批量"
		}
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "antigravity")
			_, one, o := batch1InstallPersonal(t, l, "one", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			table := filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index", "catalog.tsv")
			a, two, q := batch1InstallPersonal(t, l, "two", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			items := []p.Selection{batch2Selection(t, a, two.ID, q.Path, p.Codex, p.Indexed)}
			if bulk {
				items = append(items, batch2Selection(t, a, one.ID, o.Path, p.Antigravity, p.ManualOnly))
			}
			custom := bytes.Replace(readFile(t, table), []byte("说明 one"), []byte("CUSTOM ONE"), 1)
			testkit.Write(t, table, string(custom))
			plan := a.PreviewExposurePlan("S6", items)
			if plan.ID == 0 || plan.Err != nil || len(plan.Impact.Targets) != len(items) {
				t.Fatalf("选择范围不符：%+v", plan)
			}
			if err := a.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			if got := readFile(t, table); !bytes.HasPrefix(got, custom) || !bytes.Contains(got, []byte("/two/SKILL.md")) {
				t.Fatalf("范围外行变化：%s", got)
			}
		})
	}
}

func assertTransitionGap(t *testing.T, a *app.App, item p.Selection, registered p.ExposureLevel, mismatch string) {
	t.Helper()
	exposureClaim(t, a, item, registered)
	a.InspectSurface(p.SurfaceScope{Host: item.Host})
	paths := a.Model().Inspection.Report.Paths
	i := slices.IndexFunc(paths, func(path readmodel.SurfacePath) bool { return path.Location.Dir == item.Original.Path })
	if i >= 0 && slices.ContainsFunc(paths[i].Hosts, func(host readmodel.SurfaceHost) bool {
		return host.Expected == registered && host.Readback != nil &&
			slices.ContainsFunc(host.Readback.Issues, func(issue p.Issue) bool { return strings.HasPrefix(issue.Path, mismatch) })
	}) {
		return
	}
	t.Fatalf("重开后未按登记档位揭示实物位置 %s", mismatch)
}

func TestS6IndexWithdrawalReopensInterruptedStages(t *testing.T) {
	for _, stage := range []string{"撤回后", "提交后"} {
		t.Run(stage, func(t *testing.T) {
			f := newScopedIndexFixture(t)
			items := f.choose(t, p.Codex, p.Disabled, p.Direct)[1:]
			planned := planScopedIndex(t, f.app, items, 1)
			target := planned.Impact.Targets[0]
			batch := projection.NewExitBatch(f.app.Model().Records, nil)
			batch.WatchIndex(planned.Impact.Targets)
			result := projection.New(f.loc, "").WithdrawIndexChange(context.Background(), target, &batch)
			if result.Index != p.Verified || len(result.Issues) != 0 {
				t.Fatalf("未到达真实撤回边界：%+v", result)
			}
			level, mismatch := p.Indexed, f.table
			if stage == "提交后" {
				reg := registry.New(f.loc)
				if _, err := reg.Load(); err != nil {
					t.Fatal(err)
				}
				if _, err := reg.Commit(registry.SetExposure([]p.Claim{target.Claim})); err != nil {
					t.Fatal(err)
				}
				level, mismatch = p.Direct, target.Path
			}
			if _, err := os.Stat(filepath.Join(target.Path, "agents", "openai.yaml")); err != nil {
				t.Fatal(err)
			}
			otherRows := readFile(t, f.table)
			reopened := app.Open(f.loc)
			assertTransitionGap(t, reopened, items[0], level, mismatch)
			plan := planScopedIndex(t, reopened, items, 1)
			if err := reopened.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			exposureClaim(t, reopened, items[0], p.Direct)
			if !bytes.Equal(otherRows, readFile(t, f.table)) {
				t.Fatal("重选改写了未选行")
			}
		})
	}
}

func TestS6IndexWithdrawalPublicationFailureKeepsOldEntry(t *testing.T) {
	f := newScopedIndexFixture(t)
	items := f.choose(t, p.Codex, p.Disabled, p.Direct)[1:]
	planned := planScopedIndex(t, f.app, items, 1)
	entry := planned.Impact.Targets[0].Path
	old := readFile(t, filepath.Join(entry, "SKILL.md"))
	chmodPath(t, entry, 0500)
	err := f.app.ConfirmExposurePlan(planned.ID)
	chmodPath(t, entry, 0755)
	if err == nil {
		t.Fatal("发布失败却报成功")
	}
	outcome := f.app.Model().ExposureReport.Outcomes[0]
	if !outcome.ClaimSaved || outcome.Readback.Entry != p.VerificationFailed || outcome.Readback.Index != p.Verified ||
		!strings.Contains(err.Error(), entry) || !bytes.Equal(old, readFile(t, filepath.Join(entry, "SKILL.md"))) {
		t.Fatalf("没有报告已登记、未生效及已撤索引：%+v", outcome)
	}
	reopened := app.Open(f.loc)
	assertTransitionGap(t, reopened, items[0], p.Direct, entry)
	retry := planScopedIndex(t, reopened, items, 1)
	if err := reopened.ConfirmExposurePlan(retry.ID); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(entry, "SKILL.md")); bytes.Equal(old, got) {
		t.Fatal("重选未生效")
	}
}
