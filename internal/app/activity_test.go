package app

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func activityFile(l p.Locations, name string) string {
	return filepath.Join(l.ConfigDir, "com.dimon.kitmesh", name)
}

func readActivityFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestActivityS4S6S12(t *testing.T) {
	f := testkit.NewCheckouts(t)
	other := filepath.Join(f.Home, ".agents/skills/other")
	testkit.Write(t, filepath.Join(other, "SKILL.md"), "---\nname: demo\ndescription: 同名\n---\n")
	testkit.Repository(t, other, "")
	install := filepath.Join(f.Home, ".codex/skills/local")
	testkit.Write(t, filepath.Join(install, "SKILL.md"), "---\nname: local\ndescription: 本地\n---\n")
	marker := piMarker(f.Locations)
	testkit.Write(t, marker, piSource)
	a := Open(f.Locations)
	tr := testkit.NewTransport(f.Remote)
	a.fetch = tr.Fetch
	wait := desktop(t, a)
	_, release := tr.Pause(f.Second.Root)
	a.WindowOpened()
	wait(func(m SkillReadModel) bool { return m.Progress != nil && m.Progress.Completed == 1 })
	a.ToggleResidue()
	a.UninstallLegacyPi()
	if readActivityFile(t, marker) != piSource {
		t.Fatal("检查中卸载")
	}
	a.ToggleResidue()
	release()
	wait(finished)
	target := p.SkillID{Source: f.Second.Source}
	for _, save := range []func(p.CanonicalPath, p.SkillID) error{a.CreateMapping, a.RemoveMapping} {
		if err := save(p.CanonicalPath(install), target); err != nil {
			t.Fatal(err)
		}
		wait(func(m SkillReadModel) bool { return !m.Loading })
	}
	history := activityFile(f.Locations, "audit-history.json")
	before := readActivityFile(t, history)
	a = Open(f.Locations)
	a.fetch = tr.Fetch
	a.OpenHistory()
	items := a.Model().Activity.Items
	if len(items) != 3 || items[0].Outcome != "deleted" || items[1].Outcome != "created" || items[1].Target != target || string(items[1].Path) != install || items[2].Scope == nil || items[2].Scope.Succeeded != 2 {
		t.Fatal(items)
	}
	t.Log("实际检查和映射", before)
	a.LocateSkill(items[0].ID)
	if a.Model().Activity == nil || a.Model().Activity.Message == "" {
		t.Fatal("多检出误定位")
	}
	a.CloseHistory()
	root := string(f.Second.Root)
	testkit.Write(t, filepath.Join(root, "README"), "本地修改")
	update := fmt.Sprintf(`{"schemaVersion":1,"records":[{"id":"u","recordedAt":"2026-08-25T00:00:00Z","action":"update-run","updateRunID":"r","updateRunPhase":"terminal","outcome":"failed","updateFailureReason":"tip-changed","updateRunTarget":{"skillIdentity":{"skillSourceKey":%q,"repositoryRelativePath":""},"checkoutCanonicalPath":%q,"branchName":"main","upstreamRefName":"origin/main"}}]}`, target.Source, root)
	testkit.Write(t, history, update)
	a.Rescan()
	a.Search("同名")
	old := a.Model()
	a.OpenHistory()
	a.CloseHistory()
	if !reflect.DeepEqual(old, a.Model()) {
		t.Fatal("关闭历史丢失浏览状态")
	}
	a.OpenHistory()
	a.LocateSkill("u")
	m := a.Model()
	if m.Activity != nil || m.Located == nil || m.Located.Root != f.Second.Root || !m.ByRoot[m.Located.Root].Facts.Dirty || !reflect.DeepEqual(old.Candidates(), m.Candidates()) {
		t.Fatal(m.Located, m.Activity)
	}
	if err := os.Rename(root, filepath.Join(f.Home, "moved")); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	a.OpenHistory()
	a.LocateSkill("u")
	if a.Model().Activity == nil || a.Model().Activity.Message == "" || a.Model().Located != nil || len(tr.Events()) != 4 || readActivityFile(t, history) != update {
		t.Fatal("原检出消失后错绑、取回或补记")
	}
}

func TestActivityS7S8(t *testing.T) {
	l := testkit.New(t)
	path := activityFile(l, "audit-history.json")
	a := Open(l)
	a.OpenHistory()
	if h := a.Model().Activity; h.Err != nil || len(h.Items) != 0 {
		t.Fatal(h)
	}
	a.CloseHistory()
	testkit.Write(t, path, "{")
	a.OpenHistory()
	if a.Model().Activity.Err == nil {
		t.Fatal("损坏误报空记录")
	}
	a.CloseHistory()
	if err := a.audit.RecordCheckRun(p.Summary{Outcome: p.RunComplete}); err != nil {
		t.Fatal(err)
	}
	before := readActivityFile(t, path)
	a.OpenHistory()
	a.ClearHistory(true)
	a.RequestClear()
	a.ClearHistory(false)
	if readActivityFile(t, path) != before {
		t.Fatal("未确认清空")
	}
	if runtime.GOOS != "windows" {
		dir := filepath.Dir(path)
		if err := os.Chmod(dir, 0500); err != nil {
			t.Fatal(err)
		}
		a.RequestClear()
		a.ClearHistory(true)
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if h := a.Model().Activity; h.Message == "" || len(h.Items) != 1 || readActivityFile(t, path) != before {
			t.Fatal(h)
		}
	}
	a.RequestClear()
	a.ClearHistory(true)
	a = Open(l)
	a.OpenHistory()
	if h := a.Model().Activity; h.Err != nil || len(h.Items) != 0 || !strings.Contains(readActivityFile(t, path), `"records":[]`) {
		t.Fatal(h)
	}
}

const piSource = `const REEFWARD_PI_EXTENSION_VERSION = "1";`

func piMarker(l p.Locations) string {
	return filepath.Join(l.Home, ".pi/agent/extensions/reefward-visibility/index.ts")
}

func TestActivityS1S2S9S10S11(t *testing.T) {
	l := testkit.New(t)
	marker, config := piMarker(l), filepath.Join(l.Home, ".pi/agent/reefward/visibility.json")
	shared := filepath.Join(l.Home, ".claude/settings.json")
	testkit.Write(t, marker, piSource)
	testkit.Write(t, shared, "{")
	a := Open(l)
	a.UninstallLegacyPi()
	a.ToggleResidue()
	a.ToggleResidue()
	a.UninstallLegacyPi()
	if readActivityFile(t, marker) != piSource || len(a.Model().Residue.Issues) != 1 {
		t.Fatal(a.Model().Residue)
	}
	a.ToggleResidue()
	testkit.Write(t, config, "new")
	a.UninstallLegacyPi()
	if a.Model().Residue.Failure == nil || readActivityFile(t, config) != "new" {
		t.Fatal("越界删除")
	}
	a.RecheckResidue()
	if readActivityFile(t, marker) != piSource || len(a.Model().Residue.VerifiedPiArtifacts) != 2 {
		t.Fatal("重查续删")
	}
	a.UninstallLegacyPi()
	if r := a.Model().Residue; !r.Open || len(r.VerifiedPiArtifacts) != 0 || len(r.Issues) != 1 || readActivityFile(t, shared) != "{" {
		t.Fatal(r)
	}
	testkit.Write(t, shared, "{}")
	a.RecheckResidue()
	if !a.Model().Residue.Empty() || a.Model().Residue.Open {
		t.Fatal(a.Model().Residue)
	}
}

func TestActivityS16S17S18S19(t *testing.T) {
	for _, input := range []string{"{", `{"schemaVersion":99}`} {
		l := testkit.New(t)
		path := activityFile(l, "registry.json")
		testkit.Write(t, path, input)
		testkit.Write(t, piMarker(l), piSource)
		testkit.Write(t, filepath.Join(l.Home, ".agents/skills/demo/SKILL.md"), "---\nname: demo\ndescription: 样本\n---\n")
		a := Open(l)
		a.ToggleResidue()
		a.UninstallLegacyPi()
		a.ResetRegistry(true)
		a.RequestReset()
		a.Rescan()
		a.ResetRegistry(true)
		a.RequestReset()
		a.ResetRegistry(false)
		if a.Model().Blocked == nil || a.Model().ConfirmReset || readActivityFile(t, path) != input || readActivityFile(t, piMarker(l)) != piSource {
			t.Fatal("受限越权")
		}
		a.RequestReset()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		a.ResetRegistry(true)
		if m := a.Model(); m.ResetError == nil || m.Blocked == nil || m.Library.Count != 0 || m.Preserved != "" {
			t.Fatal(m)
		}
		testkit.Write(t, path, input)
		a.Rescan()
		if runtime.GOOS != "windows" {
			if err := os.Chmod(filepath.Dir(path), 0500); err != nil {
				t.Fatal(err)
			}
			a.RequestReset()
			a.ResetRegistry(true)
			if err := os.Chmod(filepath.Dir(path), 0700); err != nil {
				t.Fatal(err)
			}
			if m := a.Model(); m.ResetError == nil || !strings.Contains(m.ResetError.Error(), path) || m.Blocked == nil || m.Preserved != "" || m.Library.Count != 0 {
				t.Fatal(m)
			}
			a.Rescan()
		}
		a.RequestReset()
		a.ResetRegistry(true)
		if m := a.Model(); m.Blocked != nil || m.ResetError != nil || readActivityFile(t, m.Preserved) != input || m.Library.Count != 1 || Open(l).Model().Records.SchemaVersion != 3 {
			t.Fatal(m)
		}
	}
}

func TestActivityUninstallAfterRegistryDrift(t *testing.T) {
	l := testkit.New(t)
	marker := piMarker(l)
	testkit.Write(t, marker, piSource)
	a := Open(l)
	a.ToggleResidue()
	if !a.Model().CanUninstall() {
		t.Fatal("有效登记无法卸载已披露的旧扩展")
	}
	path := activityFile(l, "registry.json")
	testkit.Write(t, path, "{")
	if err := a.AddProject(t.TempDir()); err == nil || !strings.Contains(err.Error(), "外部更改") {
		t.Fatal(err)
	}
	a.UninstallLegacyPi()
	a.RecheckResidue()
	m := a.Model()
	if m.CanUninstall() || !m.Residue.NeedsReload() || readActivityFile(t, marker) != piSource || readActivityFile(t, path) != "{" {
		t.Fatal("登记拒写后仍可卸载或未提示重读")
	}
	testkit.Write(t, path, `{"schemaVersion":1,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{}}`)
	a.Rescan()
	a.ToggleResidue()
	if !a.Model().CanUninstall() {
		t.Fatal("重新读取有效登记后未恢复卸载入口")
	}
}
