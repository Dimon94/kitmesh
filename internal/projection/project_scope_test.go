package projection_test

import (
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestApplyProjectCodexKeepsUnselectedDiskOverride(t *testing.T) {
	f := newProjectFixture(t)
	beta := f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"beta": p.Disabled})
	records := f.commit(t, beta)
	cfg := filepath.Join(f.l.Home, ".codex", "config.toml")
	before := "# 保留首行\nmodel = 'gpt-5'\n\n[[skills.config]]\npath = " +
		strconv.Quote(filepath.Join(f.skill(f.a, "beta"), "SKILL.md")) +
		"\nenabled = true # 用户重新启用\n\n[mcp_servers.docs]\ncommand = 'docs'\n"
	testkit.Write(t, cfg, before)

	alpha := f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"alpha": p.Disabled})
	allVerified(t, f.proj.ApplyProject(alpha, records), 1)
	want := before + "\n[[skills.config]] # kitmesh-project-skills\npath = " +
		strconv.Quote(filepath.Join(f.skill(f.a, "alpha"), "SKILL.md")) + "\nenabled = false\n"
	if got := read(t, cfg); got != want {
		t.Fatalf("只应新增 alpha 的停用段。实际配置：\n%s\n期望：\n%s", got, want)
	}
	updated := f.commit(t, alpha)
	if len(updated.ProjectClaims) != 2 || !slices.Contains(updated.ProjectClaims, records.ProjectClaims[0]) {
		t.Fatalf("beta 登记被顺带变更：%+v", updated.ProjectClaims)
	}
	restore := f.impact(f.a, p.Codex, map[string]p.ExposureLevel{"alpha": p.Direct})
	allVerified(t, f.proj.ApplyProject(restore, updated), 1)
	if got := read(t, cfg); got != before {
		t.Fatalf("恢复 alpha 后应逐字节还原配置：\n%s", got)
	}
	if current := f.commit(t, restore); !slices.Equal(current.ProjectClaims, records.ProjectClaims) {
		t.Fatalf("恢复 alpha 改了 beta 的登记：%+v", current.ProjectClaims)
	}

	broken := before + "\n[破损"
	testkit.Write(t, cfg, broken)
	if got := f.proj.ApplyProject(alpha, records); len(got) != 1 || got[0].Entry != p.VerificationFailed {
		t.Fatalf("配置无法读回时应拒写：%+v", got)
	}
	if got := read(t, cfg); got != broken {
		t.Fatalf("拒绝后改动了配置：\n%s", got)
	}
}
