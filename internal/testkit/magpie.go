package testkit

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

type Magpie struct {
	Locations                             p.Locations
	CLI, Calls, Manifest, Journal         string
	First, Second, Shared, Target, Cursor string
}

var _ p.MagpieCLI = Magpie{}

func (x Magpie) command(args ...string) error {
	cmd := exec.Command(x.CLI, append([]string{"library", "skill"}, args...)...)
	cmd.Dir = x.Locations.Home
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("magpie %v: %w: %s", args, err, out)
	}
	return nil
}

func (x Magpie) SetAgents(name string, agents []string) error {
	arg := strings.Join(agents, ",")
	if len(agents) == 0 {
		arg = "none"
	}
	return x.command("agents", name, arg)
}
func (x Magpie) Remove(name string) error   { return x.command("rm", name) }
func (x Magpie) TakeOver(name string) error { return x.command("take-over", name) }

const manualBody = "---\nname: manual\ndescription: 仅手动\ndisable-model-invocation: true\n---\n手动调用。\n"

// NewMagpie 创建两份不同仓库的同名技能。共享读者、旧专属链接与 Cursor 入口各自可查。
func NewMagpie(t testing.TB) Magpie {
	t.Helper()
	l := New(t)
	l.ConfigDir = filepath.Join(l.Home, ".config")
	support := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	root := filepath.Join(l.ConfigDir, "magpie")
	skills := filepath.Join(root, "library", "skills")
	x := Magpie{Locations: l, CLI: filepath.Join(l.Home, "bin", "magpie"), Calls: filepath.Join(l.Home, "magpie.calls"), Manifest: filepath.Join(root, "library.json"), Journal: filepath.Join(support, "magpie-takeover-journal.json"), First: filepath.Join(skills, "sample"), Second: filepath.Join(skills, "sample-other")}
	if runtime.GOOS == "windows" {
		x.CLI += ".exe"
	}
	_, file, _, _ := runtime.Caller(0)
	cmd := exec.Command("go", "build", "-o", x.CLI, filepath.Join(filepath.Dir(file), "testdata", "magpie.go"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("编译替身 %v %s", err, out)
	}
	for key, value := range map[string]string{"HOME": l.Home, "USERPROFILE": l.Home, "XDG_CONFIG_HOME": l.ConfigDir, "APPDATA": l.ConfigDir, "LOCALAPPDATA": l.ConfigDir, "KITMESH_MAGPIE_CLI": x.CLI, "CODEX_HOME": filepath.Join(l.Home, ".codex"), "CLAUDE_CONFIG_DIR": filepath.Join(l.Home, ".claude")} {
		t.Setenv(key, value)
	}
	for dir, owner := range map[string]string{x.First: "first", x.Second: "second"} {
		repo := filepath.Join(l.Home, "repos", owner)
		source := filepath.Join(repo, "sample")
		Write(t, filepath.Join(source, "SKILL.md"), "---\nname: sample\ndescription: "+owner+"\n---\n"+owner+"\n")
		Write(t, filepath.Join(source, "resource.txt"), owner)
		Repository(t, repo, "https://github.com/"+owner+"/tools.git")
		if err := os.CopyFS(filepath.Join(support, "Originals", owner, "sample"), os.DirFS(source)); err != nil {
			t.Fatal(err)
		}
		if err := os.CopyFS(dir, os.DirFS(source)); err != nil {
			t.Fatal(err)
		}
	}
	Write(t, filepath.Join(skills, "off", "SKILL.md"), "---\nname: off\ndescription: 本机关闭\n---\n")
	manual := filepath.Join(skills, "manual")
	Write(t, filepath.Join(manual, "SKILL.md"), manualBody)
	link := func(agent, dir string) string {
		parent := filepath.Join(l.Home, "."+agent, "skills")
		if err := os.MkdirAll(parent, 0755); err != nil {
			t.Fatal(err)
		}
		rel, err := filepath.Rel(parent, dir)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(parent, filepath.Base(dir))
		if err = os.Symlink(rel, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	x.Shared = link("agents", x.First)
	x.Target = link("codex", x.First)
	x.Cursor = link("cursor", x.First)
	link("claude", x.Second)
	link("claude", manual)
	link("cursor", manual)
	x.inventory(t, false, false)
	SourceHosts(t, l, "claude", "codex", "cursor")
	return x
}

func (x Magpie) inventory(t testing.TB, revoked, undoing bool) {
	t.Helper()
	agents := `["claude","cursor"]`
	if revoked {
		agents = `["cursor"]`
	}
	Write(t, x.Manifest, `{"skills":[
{"name":"sample","agents":["codex","cursor"],"source":{"kind":"github","repo":"first/tools","path":"sample"}},
{"name":"sample-other","agents":["claude"],"source":{"kind":"github","repo":"second/tools","path":"sample"}},
{"name":"off","agents":["codex"],"offHere":true},
{"name":"manual","agents":`+agents+`}]}`)
	originals := filepath.Join(filepath.Dir(x.Journal), "Originals")
	anchor := func(dir string) string {
		original, err := discovery.OriginalAt(p.CanonicalPath(dir))
		if err != nil {
			t.Fatal(err)
		}
		a := original.Anchor
		return fmt.Sprintf(`{"volume":%d,"inode":%d,"created":%g}`, a.Volume, a.Inode, a.Created)
	}
	root := func(dir string) string {
		return fmt.Sprintf(`{"canonicalPath":%[1]q,"asFoundPath":%[1]q,"localSkillDirectory":%[2]s}`, dir, anchor(dir))
	}
	active := filepath.Join(originals, "first", "sample")
	other := filepath.Join(originals, "second", "sample")
	roots := root(active) + "," + root(other)
	var managed, claims string
	if undoing {
		dir := filepath.Join(originals, "manual")
		roots += "," + root(dir)
		managed = fmt.Sprintf(`,{"skillSourceKey":%[1]q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%[1]q,"directorySlug":"manual"}`, dir)
		claims = fmt.Sprintf(`,{"skillSourceKey":%q,"repositoryRelativePath":"","host":"claude","exposureLevel":"manualOnly"}`, dir)
	}
	Write(t, filepath.Join(filepath.Dir(x.Journal), "registry.json"), fmt.Sprintf(`{"schemaVersion":3,"projectScanRoots":[%[1]s],"sourceMappings":{},"checkoutObservations":{},
"visibilityClaims":[{"skillSourceKey":%[2]q,"repositoryRelativePath":"","host":"codex","exposureLevel":"disabled","previousLevel":"manualOnly"}%[3]s],
"managedSkills":[{"skillSourceKey":%[2]q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%[2]q,"directorySlug":"sample","magpieOptions":[
{"name":"sample","path":%[2]q,"repository":"first/tools","file":"sample/SKILL.md","directory":%[4]s},
{"name":"sample-other","path":%[5]q,"repository":"second/tools","file":"sample/SKILL.md","directory":%[6]s}]}%[7]s]}`, roots, active, claims, anchor(active), other, anchor(other), managed))
}

// Checkpoint 在新样本中装入一个旧检查点。completed 表示已保存 undoing，尚未暂存。
func (x Magpie) Checkpoint(t testing.TB, phase p.DistributionPhase) {
	t.Helper()
	support := filepath.Dir(x.Journal)
	backup := filepath.Join(support, "Backups", "legacy")
	original := filepath.Join(filepath.Dir(x.First), "manual")
	copyDir := filepath.Join(support, "Originals", "manual")
	entry := filepath.Join(x.Locations.Home, ".claude", "skills", "manual")
	status := "interrupted"
	fields := ""
	if phase != p.PhasePlanned {
		saved := filepath.Join(backup, "manual")
		for _, dir := range []string{saved, copyDir} {
			Write(t, filepath.Join(dir, "SKILL.md"), manualBody)
		}
		digest := sha256.Sum256([]byte("SKILL.md\x00F" + manualBody + "\x00"))
		fields = fmt.Sprintf(`,"backupSourcePath":%q,"relocatedSourcePath":%q,"originalContentSHA256":"%x"`, saved, copyDir, digest)
	}
	switch phase {
	case p.PhasePlanned, p.PhaseOriginalSecured:
	case p.PhaseLegacyRevoked, p.PhaseProjectionInstalled, p.PhaseCompleted:
		if err := os.Remove(entry); err != nil {
			t.Fatal(err)
		}
		x.inventory(t, true, phase == p.PhaseCompleted)
	default:
		t.Fatalf("不支持的旧检查点 %s", phase)
	}
	if phase == p.PhaseProjectionInstalled || phase == p.PhaseCompleted {
		fields += fmt.Sprintf(`,"managedSourceKey":%q,"managedRelativePath":""`, copyDir)
		Write(t, filepath.Join(entry, "SKILL.md"), manualBody)
		Write(t, filepath.Join(entry, "agents", "openai.yaml"), "policy:\n  allow_implicit_invocation: false\n")
		Write(t, filepath.Join(entry, ".kitmesh-managed.json"), fmt.Sprintf(`{"schemaVersion":1,"kind":"skill-projection","host":"claude","skillSourceKey":%[1]q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%[1]q,"generatedBodySHA256":"%[2]x"}`, copyDir, sha256.Sum256([]byte(manualBody))))
		if phase == p.PhaseCompleted {
			status = "undoing"
		}
	}
	Write(t, x.Journal, fmt.Sprintf(`{"batchID":"legacy","toolName":"Magpie","createdAt":"2026-12-20T01:00:00Z","updatedAt":"2026-12-20T01:01:00Z","backupDirectory":%q,"status":%q,
"skills":[{"skillName":"manual","phase":%q,"originalSourcePath":%q,"originalAgents":["claude","cursor"],"revokedAgentNames":["claude"],"revokedHosts":["claude"],"remainingAgents":["cursor"],"wasRemovedFromMagpie":false,"defaultLevel":"manualOnly"%s}]}`, backup, status, phase, original, fields))
}
