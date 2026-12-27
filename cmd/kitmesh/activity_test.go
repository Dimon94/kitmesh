package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/egoist/mygo/ui"
)

func TestSpecRetainedGitAndCopy(t *testing.T) {
	l := testkit.New(t)
	original := filepath.Join(l.Home, ".config/magpie/library/skills/launch")
	shared := filepath.Join(l.Home, ".agents/skills")
	support := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	dir := filepath.Join(support, "Sources/97FC440B-5760-45BC-B13D-EC43B70090B3/launch")
	const skill = "---\nname: launch\ndescription: 示例\n---\n"
	testkit.Write(t, filepath.Join(original, "SKILL.md"), skill+"原入口")
	testkit.Repository(t, filepath.Dir(original), "https://github.com/Shared/skills.git")
	if err := os.MkdirAll(shared, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(original, filepath.Join(shared, "launch")); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill+"副本")
	testkit.Write(t, filepath.Join(support, "registry.json"), fmt.Sprintf(`{
		"schemaVersion":3,"projectScanRoots":[{"canonicalPath":%[1]q,"asFoundPath":%[1]q}],
		"sourceMappings":{},"checkoutObservations":{},"visibilityClaims":[],
		"managedSkills":[{"skillSourceKey":%[1]q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%[1]q,
		"directorySlug":"launch","githubUpstream":{"repository":"Owner/Repo","file":"launch/SKILL.md",
		"revision":"1111111111111111111111111111111111111111","historical":false,"matchesContent":true}}]}`, dir))
	testkit.Write(t, filepath.Join(support, "magpie-takeover-journal.json"), fmt.Sprintf(`{"skills":[{"phase":"completed",
		"originalSourcePath":%[1]q,"relocatedSourcePath":%[2]q,"managedSourceKey":%[2]q}]}`, original, dir))
	file := filepath.Join(support, "audit-history.json")
	record := fmt.Sprintf(`{"schemaVersion":1,"records":[{"id":"copy","recordedAt":"2026-08-25T00:00:00Z",
		"action":"update-run","updateRunID":"u","updateRunPhase":"terminal","outcome":"failed","updateFailureReason":"tip-changed",
		"updateRunPlan":{"skillIdentity":{"skillSourceKey":%[1]q,"repositoryRelativePath":""},"checkoutCanonicalPath":%[1]q,
		"branchName":"Owner/Repo","upstreamRefName":"launch/SKILL.md","currentHeadSHA":"1111111111111111111111111111111111111111",
		"targetSHA":"2222222222222222222222222222222222222222","behindCount":3,
		"affectedSkills":[{"skillSourceKey":%[1]q,"repositoryRelativePath":""}]}}]}`, dir)
	testkit.Write(t, file, record)

	a := app.Open(l)
	m := a.Model()
	if m.Blocked != nil || len(m.Catalog.Skills) != 1 || len(m.Records.Managed) != 1 {
		t.Fatal(m.Blocked, m.Catalog)
	}
	s := m.Catalog.Skills[0]
	t.Logf("副本 %s，保留的检出 %+v", s.Dir, s.Checkouts)
	if s.ID != (p.SkillID{Source: p.SourceKey(dir)}) || string(s.Dir) != dir || len(s.Checkouts) != 1 || s.Checkouts[0].Source == s.ID.Source {
		t.Fatal(s)
	}
	a.OpenHistory()
	h := a.Model().Activity
	if h.Err != nil || h.Detail() == nil || h.Detail().Target != s.ID || string(h.Detail().Update.Checkout) != dir {
		t.Fatal(h)
	}
	a.LocateSkill("copy")
	m = a.Model()
	if m.Activity != nil || m.Located == nil || string(m.Located.Root) != dir {
		t.Fatal(m.Activity, m.Located)
	}
	view := ui.NewTester(func() { currentSkill(a) }, 940, 720)
	defer view.Close()
	texts := view.Texts()
	t.Log("当前状态", texts)
	if !slices.Contains(texts, dir) || strings.Contains(strings.Join(texts, "\n"), "查看分支和版本") {
		t.Fatal("未显示副本目录或展示了旧来源的 Git 状态", texts)
	}
	if after, err := os.ReadFile(file); err != nil || string(after) != record {
		t.Fatal("历史被改写", err)
	}
}
