//go:build !windows

package app_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestBatch3SharedIndexExitDisclosesFinalGuidance(t *testing.T) {
	for _, third := range []bool{false, true} {
		name := "最后消费者"
		if third {
			name = "保留未选消费者"
		}
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "claude", "pi", "antigravity")
			levels := map[p.Host]p.ExposureLevel{
				p.Codex: p.Indexed, p.Claude: p.Indexed, p.Pi: p.Indexed, p.Antigravity: p.Indexed,
			}
			if third {
				batch1InstallPersonal(t, l, "three", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
			}
			_, one, originalOne := batch1InstallPersonal(t, l, "one", levels)
			a, two, originalTwo := batch1InstallPersonal(t, l, "two", levels)
			items := []p.Selection{batch2Selection(t, a, one.ID, originalOne.Path, p.Codex, p.Disabled)}
			for _, host := range []p.Host{p.Antigravity, p.Pi, p.Claude, p.Codex} {
				items = append(items, batch2Selection(t, a, two.ID, originalTwo.Path, host, p.Disabled))
			}
			for _, host := range []p.Host{p.Antigravity, p.Pi, p.Claude} {
				items = append(items, batch2Selection(t, a, one.ID, originalOne.Path, host, p.Disabled))
			}
			rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
			beforeRule := readFile(t, rule)
			plan := a.PreviewExposurePlan("both", items)
			if plan.Err != nil || plan.ID == 0 || len(plan.Impact.Targets) != len(items) || len(plan.FirstGuidance) != 0 {
				t.Fatalf("批量停用预览不完整：%+v", plan)
			}
			if third && len(plan.ExitGuidance) != 0 || !third &&
				(len(plan.ExitGuidance) != 1 || plan.ExitGuidance[0].RulePath != rule || plan.ExitGuidance[0].Claim.ID != two.ID) {
				t.Fatalf("撤回指引披露不符：%+v", plan.ExitGuidance)
			}
			if err := a.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			for _, c := range a.Model().Records.Claims {
				if (c.ID == one.ID || c.ID == two.ID) && c.Level != p.Disabled {
					t.Fatalf("已选主张仍启用：%+v", c)
				}
			}
			if third {
				if !bytes.Equal(beforeRule, readFile(t, rule)) ||
					!slices.ContainsFunc(a.Model().Records.Claims, func(c p.Claim) bool {
						return c.Level == p.Indexed && c.Host == p.Antigravity
					}) {
					t.Fatal("未选消费者或共用指引被改动")
				}
			} else if _, err := os.Stat(rule); !os.IsNotExist(err) {
				t.Fatalf("最后消费者撤回后仍有指引：%v", err)
			}
			for _, root := range []string{".codex/skills", ".claude/skills", ".pi/agent/skills", ".gemini/config/skills"} {
				path := filepath.Join(l.Home, root, "kitmesh-skill-index", "catalog.tsv")
				data := string(readFile(t, path))
				if strings.Contains(data, "/one/") || strings.Contains(data, "/two/") ||
					third && root == ".gemini/config/skills" && !strings.Contains(data, "/three/") {
					t.Fatalf("索引与所选范围不符：%s %q", path, data)
				}
			}
		})
	}
}

func TestBatch3SharedIndexExitRejectsExternalRegistryBytes(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	levels := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
	_, one, left := batch1InstallPersonal(t, l, "one", levels)
	a, two, right := batch1InstallPersonal(t, l, "two", levels)
	plan := a.PreviewExposurePlan("both", []p.Selection{
		batch2Selection(t, a, one.ID, left.Path, p.Codex, p.Disabled),
		batch2Selection(t, a, two.ID, right.Path, p.Codex, p.Disabled),
	})
	if plan.Err != nil || plan.ID == 0 {
		t.Fatalf("批量停用预览失败：%+v", plan)
	}
	root := filepath.Join(l.Home, ".codex", "skills")
	table := filepath.Join(root, "kitmesh-skill-index", "catalog.tsv")
	beforeTable := readFile(t, table)
	reg := filepath.Join(support(l), "registry.json")
	beforeReg := string(readFile(t, reg))
	edited := `{"externalExtension":{"keep":true},` + strings.TrimPrefix(beforeReg, "{")
	testkit.Write(t, reg, edited)
	if err := a.ConfirmExposurePlan(plan.ID); err == nil {
		t.Fatal("登记在确认后被外部编辑，批次仍执行")
	}
	if !bytes.Equal(beforeTable, readFile(t, table)) || string(readFile(t, reg)) != edited {
		t.Fatal("拒绝时改动了索引或外部登记")
	}
	for _, target := range plan.Impact.Targets {
		readFile(t, filepath.Join(target.Path, "SKILL.md"))
	}
}
