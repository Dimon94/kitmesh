package testkit_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func magpieBytes(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestMagpieInventory(t *testing.T) {
	x := testkit.NewMagpie(t)
	records, err := registry.New(x.Locations).Load()
	if err != nil || len(records.Claims) != 1 || records.Claims[0].Level != p.Disabled || records.Claims[0].PreviousLevel != p.ManualOnly || records.Claims[0].Host != p.Codex {
		t.Fatalf("旧主张 %+v %v", records.Claims, err)
	}
	var old struct {
		ManagedSkills []struct {
			SkillSourceKey p.CanonicalPath
			MagpieOptions  []p.MagpieOption
		}
	}
	if err := json.Unmarshal([]byte(magpieBytes(t, filepath.Join(filepath.Dir(x.Journal), "registry.json"))), &old); err != nil {
		t.Fatal(err)
	}
	opts := old.ManagedSkills[0].MagpieOptions
	if len(opts) != 2 || opts[0].Name != "sample" || opts[1].Name != "sample-other" || old.ManagedSkills[0].SkillSourceKey != opts[0].Path || opts[0].Path == opts[1].Path || opts[0].Directory == nil || opts[1].Directory == nil || *opts[0].Directory == *opts[1].Directory {
		t.Fatalf("旧候选与活跃来源 %+v", old)
	}
	for i, o := range opts {
		actual, err := discovery.OriginalAt(o.Path)
		if err != nil || actual.Anchor == nil || *actual.Anchor != *o.Directory || string(o.Path) == []string{x.First, x.Second}[i] {
			t.Fatalf("副本身份 %+v %v", actual, err)
		}
	}
	var manifest struct {
		Skills []struct {
			Name    string
			Agents  []string
			OffHere bool
		}
	}
	if err := json.Unmarshal([]byte(magpieBytes(t, x.Manifest)), &manifest); err != nil {
		t.Fatal(err)
	}
	if len(manifest.Skills) != 4 || manifest.Skills[0].Name != "sample" || !slices.Equal(manifest.Skills[0].Agents, []string{"codex", "cursor"}) || manifest.Skills[1].Name != "sample-other" || !slices.Equal(manifest.Skills[1].Agents, []string{"claude"}) || !manifest.Skills[2].OffHere {
		t.Fatalf("原名单 %+v", manifest)
	}
	scan := discovery.Scan(discovery.Roots(x.Locations.Home), records.Originals)
	var readers []p.Host
	dirs := map[p.CanonicalPath]string{}
	for _, e := range scan.Entries {
		if e.Name != "sample" || e.Original {
			continue
		}
		dirs[e.Dir] = magpieBytes(t, filepath.Join(string(e.Dir), "resource.txt"))
		if e.AsFound == x.Shared {
			for _, profile := range hostprofile.Routes(x.Locations.Home) {
				for _, r := range hostprofile.Readers(profile, p.Installation{Root: e.Root, AsFound: e.AsFound, Hosts: e.Hosts}) {
					if r.Kind == p.ReachReader {
						readers = append(readers, r.Host)
					}
				}
			}
		}
	}
	if len(dirs) != 2 || dirs[p.CanonicalPath(x.First)] != "first" || dirs[p.CanonicalPath(x.Second)] != "second" || !slices.Contains(readers, p.Codex) || !slices.Contains(readers, p.Pi) {
		t.Fatalf("同名目录 %v 共享读者 %v 扫描 %v", dirs, readers, scan.Issues)
	}
}

func TestMagpieCLI(t *testing.T) {
	x := testkit.NewMagpie(t)
	var cli p.MagpieCLI = x
	before := magpieBytes(t, x.Manifest)
	denied := exec.Command(x.CLI, "library", "skill", "rm", "sample")
	denied.Env = []string{"HOME=" + t.TempDir(), "XDG_CONFIG_HOME=" + x.Locations.ConfigDir}
	if denied.Run() == nil || magpieBytes(t, x.Manifest) != before {
		t.Fatal("替身接受了其他 Home")
	}
	out, err := exec.Command("magpie", "library").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "sample → codex, cursor") || magpieBytes(t, x.Manifest) != before {
		t.Fatalf("清单 %s %v", out, err)
	}
	for _, args := range [][]string{{"library", "skill", "agents", "sample"}, {"library", "skill", "rm", "../sample"}, {"library", "skill", "take-over", "missing"}, {"library", "skill", "list"}} {
		if exec.Command(x.CLI, args...).Run() == nil || magpieBytes(t, x.Manifest) != before {
			t.Fatalf("错误命令被接受 %v", args)
		}
	}
	if err := cli.SetAgents("sample", []string{"cursor"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(x.Target); !os.IsNotExist(err) {
		t.Fatalf("旧链仍在 %v", err)
	}
	for _, link := range []string{x.Shared, x.Cursor} {
		if dir, err := filepath.EvalSymlinks(link); err != nil || dir != x.First {
			t.Fatalf("保留入口 %s %v", dir, err)
		}
	}
	if !strings.Contains(magpieBytes(t, x.Manifest), `"agents":["cursor"]`) || magpieBytes(t, filepath.Join(x.First, "resource.txt")) != "first" {
		t.Fatal("余下名单或原件错误")
	}
	if err := cli.SetAgents("sample-other", nil); err != nil {
		t.Fatal(err)
	}
	if err := cli.Remove("sample-other"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(x.Second); !os.IsNotExist(err) || strings.Contains(magpieBytes(t, x.Manifest), "sample-other") {
		t.Fatal("未移除库项")
	}
	anchor := filepath.Join(x.Locations.Home, ".claude/skills/sample-other")
	testkit.Write(t, filepath.Join(anchor, "SKILL.md"), "恢复正文")
	if err := cli.TakeOver("sample-other"); err != nil {
		t.Fatal(err)
	}
	if dir, err := filepath.EvalSymlinks(anchor); err != nil || dir != x.Second || magpieBytes(t, filepath.Join(dir, "SKILL.md")) != "恢复正文" {
		t.Fatalf("未交回 %s %v", dir, err)
	}
	if got := magpieBytes(t, x.Calls); got != "library skill agents sample cursor\nlibrary skill agents sample-other none\nlibrary skill rm sample-other\nlibrary skill take-over sample-other\n" {
		t.Fatalf("命令 %q", got)
	}
}

func TestMagpieCheckpoints(t *testing.T) {
	for _, phase := range []p.DistributionPhase{p.PhasePlanned, p.PhaseOriginalSecured, p.PhaseLegacyRevoked, p.PhaseProjectionInstalled, p.PhaseCompleted} {
		t.Run(string(phase), func(t *testing.T) {
			x := testkit.NewMagpie(t)
			x.Checkpoint(t, phase)
			var b p.Batch
			if err := json.Unmarshal([]byte(magpieBytes(t, x.Journal)), &b); err != nil {
				t.Fatal(err)
			}
			if b.BatchID != "legacy" || b.CreatedAt.IsZero() || len(b.Skills) != 1 || b.Status != p.BatchInterrupted && phase != p.PhaseCompleted {
				t.Fatalf("批次 %+v", b)
			}
			r := b.Skills[0]
			if r.SkillName != "manual" || r.Phase != phase || !slices.Equal(r.RevokedHosts, []p.Host{p.Claude}) || !slices.Equal(r.RemainingAgents, []string{"cursor"}) || r.DefaultLevel != p.ManualOnly {
				t.Fatalf("进度 %+v", r)
			}
			if phase != p.PhasePlanned && (len(r.OriginalContentSHA256) != 64 || magpieBytes(t, filepath.Join(r.BackupSourcePath, "SKILL.md")) != magpieBytes(t, filepath.Join(string(r.RelocatedSourcePath), "SKILL.md"))) {
				t.Fatal("保全内容不符")
			}
			entry := filepath.Join(x.Locations.Home, ".claude/skills/manual")
			switch phase {
			case p.PhasePlanned, p.PhaseOriginalSecured:
				if dest, err := filepath.EvalSymlinks(entry); err != nil || dest != string(r.OriginalSourcePath) {
					t.Fatalf("旧入口 %s %v", dest, err)
				}
			case p.PhaseLegacyRevoked:
				if _, err := os.Lstat(entry); !os.IsNotExist(err) {
					t.Fatal("停发后入口应为空")
				}
			case p.PhaseProjectionInstalled, p.PhaseCompleted:
				if r.ManagedRelativePath == nil || *r.ManagedRelativePath != "" || !strings.Contains(magpieBytes(t, filepath.Join(entry, ".kitmesh-managed.json")), string(r.ManagedSourceKey)) {
					t.Fatal("旧投影缺少归属")
				}
				records, err := registry.New(x.Locations).Load()
				if err != nil || phase == p.PhaseProjectionInstalled && len(records.Claims) != 1 || phase == p.PhaseCompleted && (b.Status != p.BatchUndoing || len(records.Claims) != 2) {
					t.Fatalf("登记与进度不符 %+v %v", records, err)
				}
			}
		})
	}
}
