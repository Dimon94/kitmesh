package testkit

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// Exposure 是 M06 各票共用的隔离样本。Main 与 Linked 是同一身份的两份已保留工作树。
type Exposure struct {
	Locations    p.Locations
	ID           p.SkillID
	Main, Linked p.Checkout
	// MainDir 与 LinkedDir 是两处同名技能目录。Shared 是共享根中指向同库 shared 技能的入口，
	// 供 Codex、Pi 和 Antigravity 读取。Projection 会阻断已被共享入口提供的同一技能。
	MainDir, LinkedDir, Shared string
	// Helper 是从 cmd/skill-search 编译的查询工具。
	Helper   string
	Sessions []p.SessionObservation
}

// NewExposure 写入两份工作树、共享入口、旧登记和合成会话证据，并将 PATH 限于四个假宿主与 Git。
// 旧登记含 Pi 的停用主张（原为仅手动），Codex 选静态表，Claude Code 选 CLI。
func NewExposure(t testing.TB) Exposure {
	t.Helper()
	l := New(t)
	x := Exposure{Locations: l}
	sources := filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "Sources")
	root := filepath.Join(sources, "6F1C2D3E-4A5B-4C6D-8E7F-901A2B3C4D5E")
	x.MainDir = filepath.Join(root, "demo")
	Write(t, filepath.Join(x.MainDir, "SKILL.md"), "---\nname: demo\ndescription: 演示按需读取资源\n---\n读取 resource.txt。\n")
	Write(t, filepath.Join(x.MainDir, "resource.txt"), "演示资源\n")
	Write(t, filepath.Join(root, "shared", "SKILL.md"), "---\nname: shared\ndescription: 共享根读者样本\n---\n共享。\n")
	Repository(t, root, "https://example.invalid/Demo/Exposure.git")
	linked := filepath.Join(sources, "0A1B2C3D-4E5F-4A6B-9C7D-8E9F0A1B2C3D")
	Git(t, root, "worktree", "add", "-q", "-b", "linked", linked)
	x.LinkedDir = filepath.Join(linked, "demo")
	x.ID = p.SkillID{Source: "example.invalid/Demo/Exposure", RelativeDir: "demo"}
	x.Main = p.Checkout{Source: x.ID.Source, Root: p.CanonicalPath(root)}
	x.Linked = p.Checkout{Source: x.ID.Source, Root: p.CanonicalPath(linked)}
	x.Shared = filepath.Join(l.Home, ".agents", "skills", "shared")
	if err := os.MkdirAll(filepath.Dir(x.Shared), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "shared"), x.Shared); err != nil {
		t.Fatal(err)
	}
	Write(t, filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json"), fmt.Sprintf(
		`{"schemaVersion":3,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{},`+
			`"visibilityClaims":[{"skillSourceKey":%q,"repositoryRelativePath":"demo","host":"pi","exposureLevel":"disabled","previousLevel":"manualOnly"}],`+
			`"managedSkills":[{"skillSourceKey":%q,"repositoryRelativePath":"demo","upstreamCheckoutCanonicalPath":%q,"directorySlug":"demo"}],`+
			`"indexModes":{"codex":"catalog","claude":"cliTop5"}}`, x.ID.Source, x.ID.Source, root))
	x.Helper = SkillSearch(t, filepath.Join(l.Home, "app"))
	x.Sessions = sessions(t, l, x)
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	SourceHosts(t, l, "codex", "claude", "pi", "antigravity")
	t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+filepath.Dir(gitPath))
	return x
}

// SkillSearch 将 #194 的查询工具编译到 dir 并完成首次启动，返回可执行文件路径。
func SkillSearch(t testing.TB, dir string) string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	out := filepath.Join(dir, "kitmesh-skill-search")
	goPath := filepath.Join(runtime.GOROOT(), "bin", "go")
	if runtime.GOOS == "windows" {
		out += ".exe"
		goPath += ".exe"
	}
	if _, err := os.Stat(goPath); os.IsNotExist(err) {
		goPath = "go"
	}
	cmd := exec.Command(goPath, "build", "-o", out, "./cmd/skill-search")
	cmd.Dir = filepath.Join(filepath.Dir(file), "..", "..")
	if text, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("编译 skill-search 失败 %v\n%s", err, text)
	}
	WarmSkillSearch(t, out)
	return out
}

// WarmSkillSearch 在空目录启动一次查询工具或其包装脚本。
// 新写入的程序首次启动可能超过产品的 2 秒查询上限。只接受缺少索引的退出，其余结果都使测试失败。
func WarmSkillSearch(t testing.TB, path string) {
	t.Helper()
	cmd := exec.Command(path, "预热")
	cmd.Dir = t.TempDir()
	text, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || !strings.Contains(string(text), "无法读取或解析当前目录的 index.json") {
		t.Fatalf("预热查询工具失败 %v\n%s", err, text)
	}
}

// sessions 为 Codex 的三个维度各写一份独立会话证据，另附一份命中 Linked 的错目标样本。
func sessions(t testing.TB, l p.Locations, x Exposure) []p.SessionObservation {
	t.Helper()
	at := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	main := p.Location{Root: x.Main.Root, Dir: p.CanonicalPath(x.MainDir)}
	samples := []p.SessionObservation{
		{Dimension: p.FirstTurn, Session: "first-turn", Target: main, Verdict: p.No},
		{Dimension: p.OnDemand, Session: "on-demand", Target: main, Verdict: p.Yes},
		{Dimension: p.Explicit, Session: "explicit", Target: main, Verdict: p.Yes},
		{Dimension: p.OnDemand, Session: "wrong-target", Target: p.Location{Root: x.Linked.Root, Dir: p.CanonicalPath(x.LinkedDir)}, Verdict: p.Yes, Deviation: "读取了另一份同名工作树"},
	}
	for i := range samples {
		s := &samples[i]
		s.Platform, s.HostVersion, s.Runtime, s.Host = runtime.GOOS, "synthetic", "cli", p.Codex
		s.Level, s.Mode, s.At = p.Indexed, p.StaticIndex, at.Add(time.Duration(i)*time.Minute)
		s.Evidence = filepath.Join(l.Home, "sessions", s.Session+".jsonl")
		Write(t, s.Evidence, `{"session":"`+s.Session+`","dimension":"`+string(s.Dimension)+`"}`+"\n")
	}
	return samples
}
