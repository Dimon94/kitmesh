package hostprofile_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestAvailableS1S4S5S11(t *testing.T) {
	loc, source := testkit.NewSource(t)
	testkit.SourceHosts(t, loc)
	if err := os.MkdirAll(filepath.Join(loc.Home, ".pi/agent/skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := hostprofile.Available(loc); len(got) != 0 {
		t.Fatalf("空目录不能证明已安装：%+v", got)
	}
	testkit.SourceHosts(t, loc, "codex")
	root := filepath.Join(loc.Home, ".codex/skills")
	got := hostprofile.Available(loc)
	if len(got) != 1 || got[0].Host != p.Codex || got[0].Root != root || got[0].Levels[0] != p.Indexed {
		t.Fatalf("应只有 Codex，默认按需搜索：%+v", got)
	}
	if _, err := os.Lstat(filepath.Dir(root)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("查询不应创建专属目录：%v", err)
	}

	testkit.SourceHosts(t, loc, "claude")
	both := hostprofile.Available(loc)
	if len(both) != 2 || both[0].Host == both[1].Host {
		t.Fatalf("应有两个不同目标：%+v", both)
	}
	for _, profile := range both {
		if profile.Host != p.Codex && profile.Host != p.Claude {
			t.Fatalf("多出目标：%+v", profile)
		}
	}
	command, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(command); err != nil {
		t.Fatal(err)
	}
	if left := hostprofile.Available(loc); len(left) != 1 || left[0].Host != p.Claude {
		t.Fatalf("移走 Codex 后仍沿用旧选择：%+v", left)
	}
	data, err := os.ReadFile(filepath.Join(string(source.Root), "alpha", "resource.txt"))
	if err != nil || string(data) != "alpha 资源\n" {
		t.Fatalf("原件变化：%q，%v", data, err)
	}
	t.Logf("空目录 → Codex 按需搜索 %s → Codex 和 Claude Code → 仅 Claude Code，原件资源未变", root)
}

func TestAvailableS8S12S13(t *testing.T) {
	loc := testkit.New(t)
	testkit.SourceHosts(t, loc, "codex", "claude", "pi", "agy")
	testkit.Write(t, filepath.Join(loc.Home, "project/.agents/skills/demo/SKILL.md"), "项目")
	shared := filepath.Join(loc.Home, ".agents/skills")
	testkit.Write(t, filepath.Join(shared, "demo/SKILL.md"), "共享")
	rule := filepath.Join(loc.Home, ".gemini/GEMINI.md")
	testkit.Write(t, rule, "个人正文")
	roots := map[p.Host]string{
		p.Claude: ".claude/skills", p.Codex: ".codex/skills",
		p.Pi: ".pi/agent/skills", p.Antigravity: ".gemini/config/skills",
	}
	readers := []p.Host{p.Codex, p.Pi, p.Antigravity}
	for _, profile := range hostprofile.Available(loc) {
		host := profile.Host
		want, ok := roots[host]
		if !ok || profile.Root != filepath.Join(loc.Home, want) {
			t.Fatalf("专属根错误或重复：%+v", profile)
		}
		delete(roots, host)
		if !slices.Equal(profile.Levels, []p.ExposureLevel{p.Indexed, p.Direct, p.ManualOnly}) {
			t.Fatalf("%s 的默认档位或启用范围错误：%v", host, profile.Levels)
		}
		if host == p.Claude {
			if len(profile.SharedRoots) != 0 {
				t.Fatalf("Claude Code 不读共享入口：%+v", profile)
			}
		} else if r := profile.SharedRoots; len(r) != 1 || r[0].Path != shared || !slices.Equal(r[0].Hosts, readers) {
			t.Fatalf("%s 的共享读者错误：%+v", host, r)
		}
		if host == p.Antigravity && profile.RulePath != rule || host != p.Antigravity && profile.RulePath != "" {
			t.Fatalf("个人规则位置错误：%+v", profile)
		}
		t.Logf("%s %s %v，共享读者 %v，规则 %q", host, profile.Root, profile.Levels, profile.SharedRoots, profile.RulePath)
	}
	if len(roots) != 0 {
		t.Fatalf("缺少可用宿主：%v", roots)
	}
	if data, err := os.ReadFile(rule); err != nil || string(data) != "个人正文" {
		t.Fatalf("规则正文变化：%q，%v", data, err)
	}
	if files, err := os.ReadDir(loc.ConfigDir); err != nil || len(files) != 0 {
		t.Fatalf("查询不应产生登记或偏好：%v，%v", files, err)
	}
}

func TestAvailableS10S15(t *testing.T) {
	loc := testkit.New(t)
	testkit.SourceHosts(t, loc, "codex", "pi", "antigravity")
	piBlock := filepath.Join(loc.Home, ".pi/agent")
	codexBlock := filepath.Join(loc.Home, ".codex")
	testkit.Write(t, piBlock, "已有文件")
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		if err := os.Mkdir(codexBlock, 0o555); err != nil {
			t.Fatal(err)
		}
	} else {
		codexBlock = filepath.Join(codexBlock, "skills")
		testkit.Write(t, codexBlock, "已有文件")
	}
	got, blocked := hostprofile.InstallOptions(loc)
	if len(got) != 1 || got[0].Host != p.Antigravity {
		t.Fatalf("专属根不可创建时应只剩 Antigravity：%+v", got)
	}
	for host, path := range map[p.Host]string{p.Codex: codexBlock, p.Pi: piBlock} {
		if !slices.ContainsFunc(blocked, func(issue p.BlockedHost) bool {
			return issue.Host == host && issue.Path == path && issue.Reason != ""
		}) {
			t.Fatalf("%s 应说明专属根阻断位置 %s，得到 %+v", host, path, blocked)
		}
	}
	if len(blocked) != 2 {
		t.Fatal(blocked)
	}
	t.Logf("%s：仅 %s 可选，阻断为 %+v", runtime.GOOS, got[0].Host, blocked)
}
