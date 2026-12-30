package projection_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestExitBatchRejectsInterleavedChanges(t *testing.T) {
	for _, tc := range []struct {
		name, executable      string
		host                  p.Host
		firstFails, ruleDrift bool
	}{
		{"Codex 表漂移", "codex", p.Codex, false, false},
		{"Claude Code 表漂移", "claude", p.Claude, false, false},
		{"Pi 表漂移", "pi", p.Pi, false, false},
		{"Antigravity 表漂移", "antigravity", p.Antigravity, false, false},
		{"Antigravity 指引外部编辑", "antigravity", p.Antigravity, false, true},
		{"前项失败保留指引", "antigravity", p.Antigravity, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, testkit.New(t), "", tc.executable)
			ids := f.installIndexed(map[p.Host]p.ExposureLevel{tc.host: p.Indexed}, "one", "two")
			items := levelSet(f, tc.host, p.Disabled, ids...)
			impact, err := f.projector.PreviewExposure(p.SelectionSet{Operation: p.PersonalLevel, Items: items}, f.catalog(), f.records)
			if err != nil || len(impact.Targets) != 2 {
				t.Fatalf("核对失败：%v %+v", err, impact)
			}
			scope := func(target p.InstallTarget) p.ExitScope {
				claim := p.Claim{ID: target.Claim.ID, Host: tc.host, Level: p.Indexed}
				return p.ExitScope{ID: claim.ID, Claims: []p.Claim{claim}, Targets: []p.InstallTarget{target}}
			}
			first, second := impact.Targets[0], impact.Targets[1]
			if tc.host == p.Antigravity && (!first.Work.KeepExitRule || !second.Work.AppendRule) {
				t.Fatalf("指引未分配给批尾目标：%+v", impact.Targets)
			}
			rule := ""
			if tc.host == p.Antigravity {
				rule = read(t, second.RulePath)
			}
			batch := projection.NewExitBatch(f.records, []p.ExitScope{scope(first), scope(second)})
			table := filepath.Join(first.IndexPath, "catalog.tsv")
			if tc.firstFails {
				testkit.Write(t, filepath.Join(first.Path, "用户正文.txt"), "不能撤回的内容")
			}
			w, next := f.projector.WithdrawNext(scope(first), &batch)
			if tc.firstFails {
				if len(w.Failed) == 0 {
					t.Fatal("第一项失败被当作成功")
				}
			} else {
				if len(w.Failed)+len(w.NotRun) != 0 {
					t.Fatalf("第一项应该完成：%+v", w)
				}
				f.commit(registry.FinishExit(scope(first), w))
				next.Records = f.records
				batch = next

				if tc.ruleDrift {
					rule += "\n批内用户编辑\n"
					testkit.Write(t, second.RulePath, rule)
				} else {
					// 保持第二项目标行逐字不变，只在共享表加入一条外部行。
					body := read(t, table)
					testkit.Write(t, table, body+"manual\t外部行\t"+filepath.Join(f.locations.Home, "manual", "SKILL.md")+"\n")
				}
			}
			beforeTable := read(t, table)
			beforeEntry := read(t, filepath.Join(second.Path, "SKILL.md"))
			beforeRegistry := read(t, registryPath(f.locations))
			w, _ = f.projector.WithdrawNext(scope(second), &batch)
			if len(w.Failed) == 0 || len(w.Removed) != 0 {
				t.Fatalf("第二项未拒绝或动了已确认范围：%+v", w)
			}
			if !tc.firstFails && !strings.Contains(w.Failed[0].Reason, "批量撤回期间") {
				t.Fatalf("没有按共享表漂移拒绝：%+v", w.Failed)
			}
			equal(t, table, beforeTable)
			equal(t, filepath.Join(second.Path, "SKILL.md"), beforeEntry)
			equal(t, registryPath(f.locations), beforeRegistry)
			if rule != "" {
				equal(t, second.RulePath, rule)
			}
			if !tc.firstFails {
				if _, err := os.Stat(first.Path); !os.IsNotExist(err) {
					t.Fatalf("第一项应已撤回：%v", err)
				}
			}
		})
	}
}
