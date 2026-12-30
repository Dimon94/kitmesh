package testkit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/audit"
	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

type Update struct {
	Checkouts
	Original   p.Original
	CopyRemote string
	History    p.History
	Staged     p.StagedTree
	Helper     string
}

// NewUpdate 在已有接管登记旁准备两份独立检出。副本两版正文相同，脚本和资源不同。
func NewUpdate(t testing.TB) Update {
	t.Helper()
	l := New(t)
	helper := SkillSearch(t, filepath.Join(l.Home, "app"))
	t.Setenv("HOME", l.Home)
	t.Setenv("XDG_CONFIG_HOME", l.ConfigDir)
	x := Update{Checkouts: newCheckouts(t, l, true), Helper: helper, CopyRemote: filepath.Join(l.Home, "copy-upstream")}
	dir := filepath.Join(l.Home, "original", "probe")
	source := filepath.Join(x.CopyRemote, "probe")
	const body = "---\nname: probe\ndescription: 读取资源\n---\n检查资源。\n"
	Write(t, filepath.Join(source, "SKILL.md"), body)
	Write(t, filepath.Join(source, "scripts", "run"), "echo old\n")
	Repository(t, x.CopyRemote, "")
	version := func() p.TreeVersion {
		rev := func(ref string) string { return strings.TrimSpace(Git(t, x.CopyRemote, "rev-parse", ref)) }
		return p.TreeVersion{Commit: rev("HEAD"), Tree: rev("HEAD:probe")}
	}
	base := version()
	if err := os.CopyFS(dir, os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
	Write(t, filepath.Join(source, "scripts", "run"), "echo new\n")
	Write(t, filepath.Join(source, "resource.txt"), "目标资源\n")
	Git(t, x.CopyRemote, "add", "probe")
	Git(t, x.CopyRemote, "commit", "-qm", "更新脚本和资源")
	tip := version()
	x.History = p.History{Repository: "Demo/Tools", Current: map[string]p.TreeVersion{"probe": tip}, Previous: map[string][]p.TreeVersion{"probe": {base}}}
	x.Staged = p.StagedTree{Dir: p.CanonicalPath(filepath.Join(l.Home, "staged")), Version: tip}
	if err := os.CopyFS(string(x.Staged.Dir), os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
	original, err := discovery.OriginalAt(p.CanonicalPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	x.Original = original
	a := original.Anchor
	Write(t, filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "registry.json"), fmt.Sprintf(`{
 "schemaVersion":3,"projectScanRoots":[{"canonicalPath":%[1]q,"asFoundPath":%[1]q,"localSkillDirectory":{"volume":%[2]d,"inode":%[3]d,"created":%[4]g}}],
 "sourceMappings":{},"checkoutObservations":{},"indexModes":{"codex":"catalog","claude":"cliTop5"},
 "visibilityClaims":[{"skillSourceKey":%[1]q,"repositoryRelativePath":"","host":"codex","exposureLevel":"indexed"},
 {"skillSourceKey":%[1]q,"repositoryRelativePath":"","host":"claude","exposureLevel":"indexed"}],
 "managedSkills":[{"skillSourceKey":%[1]q,"repositoryRelativePath":"","upstreamCheckoutCanonicalPath":%[1]q,"directorySlug":"probe",
 "githubUpstream":{"repository":"Demo/Tools","file":"probe/SKILL.md","revision":%[5]q,"historical":true,"matchesContent":true}}]}`, dir, a.Volume, a.Inode, a.Created, base.Commit))
	log := audit.New(l)
	if err := log.RecordCheckRun(p.Summary{Outcome: p.RunComplete, Succeeded: 2}); err != nil {
		t.Fatal(err)
	}
	if err := log.RecordMapping(audit.MappingEvent{Outcome: audit.MappingDeleted, Path: p.CanonicalPath(filepath.Join(l.Home, "old")), Target: p.SkillID{Source: x.First.Source}}); err != nil {
		t.Fatal(err)
	}
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	SourceHosts(t, l, "codex", "claude")
	t.Setenv("PATH", os.Getenv("PATH")+string(os.PathListSeparator)+filepath.Dir(gitPath))
	return x
}
