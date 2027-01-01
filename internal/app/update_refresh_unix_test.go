//go:build !windows

package app

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
	"github.com/Dimon94/kitmesh/internal/updaterun"
)

func TestUpdatesDualIndexS12S14(t *testing.T) {
	for _, fault := range []bool{false, true} {
		name := "双索引"
		if fault {
			name = "静态表拒写"
		}
		t.Run(name, func(t *testing.T) {
			x := updateSample(t)
			file := filepath.Join(x.CopyRemote, "probe", "SKILL.md")
			testkit.Write(t, file, strings.Replace(updateBytes(t, file), "读取资源", "freshneedle", 1))
			testkit.Git(t, x.CopyRemote, "commit", "-qam", "修改检索词")
			reg := registry.New(x.Locations)
			records, err := reg.Load()
			if err != nil {
				t.Fatal(err)
			}
			installUpdateCopy(t, x, records)
			dir := filepath.Join(x.Home, "original", "kept")
			testkit.Write(t, filepath.Join(dir, "SKILL.md"), "---\nname: kept\ndescription: oldneedle\n---\n保留\n")
			original, err := discovery.OriginalAt(p.CanonicalPath(dir))
			if err != nil {
				t.Fatal(err)
			}
			items := []p.Registration{{Original: original, Install: &p.FirstInstall{ID: p.SkillID{Source: p.SourceKey(dir)}, Root: original.Path, Slug: "kept", Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Indexed}}}}
			proj := projection.New(x.Locations, x.Helper)
			impact, err := proj.PreviewInstallation(items, p.Catalog{}, records)
			if err != nil || len(impact.Targets) != 2 {
				t.Fatal(impact, err)
			}
			records, err = reg.Commit(registry.RegisterOriginals(items))
			if err != nil {
				t.Fatal(err)
			}
			stamp := time.Unix(1700000000, 0)
			for _, b := range proj.Install(impact, records) {
				if !Installed(b) {
					t.Fatal(b)
				}
				for _, name := range []string{"SKILL.md", ".kitmesh-managed.json"} {
					path := filepath.Join(b.Target.Path, name)
					if err := os.Chtimes(path, stamp, stamp); err != nil {
						t.Fatal(err)
					}
				}
			}
			a := Open(x.Locations)
			// 测试二进制旁没有随应用打包的查询工具，使用安装时的同一份真实程序。
			a.updates = updaterun.New(x.Locations, a.registry, a.git, proj, a.recordUpdate)
			a.WindowOpened()
			selection := p.UpdateSelection{Roots: []p.CanonicalPath{x.First.Root}, Originals: []p.CanonicalPath{x.Original.Path}}
			a.ReviewUpdates(selection)
			review := a.Model().Updates.Review
			if review.ID == "" || len(review.Roots) != 1 || len(review.Originals) != 1 || len(review.Originals[0].Impact.Targets) != 2 {
				t.Fatal(review, a.Model().Updates.Err)
			}
			static := filepath.Join(x.Home, ".codex", "skills", "kitmesh-skill-index")
			table := filepath.Join(static, "catalog.tsv")
			before := updateBytes(t, table)
			if fault {
				if err := os.Chmod(static, 0500); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(static, 0700)
			}
			counts := map[p.CanonicalPath]int{}
			inspect := a.inspectCheckout
			a.inspectCheckout = func(ctx context.Context, c p.Checkout) (p.Facts, error) { counts[c.Root]++; return inspect(ctx, c) }
			a.ConfirmUpdates(review.ID)
			m := a.Model()
			got := m.Updates.Results
			if m.Updates.Phase != UpdateReported || m.Updates.ScanErr != nil || m.Updates.Err != nil || len(counts) != 2 || counts[x.First.Root] != 1 || counts[x.Second.Root] != 1 {
				t.Fatal(counts, m.Updates)
			}
			if len(got) != 3 || got[0].Outcome != p.UpdateSuccess || got[0].Path != x.First.Root || got[1].Stage != p.UpdateReplace || got[1].Outcome != p.UpdateSuccess || got[2].Stage != p.UpdateRefresh || len(got[2].Readbacks) != 2 || updateBytes(t, filepath.Join(string(x.Original.Path), "SKILL.md")) != updateBytes(t, file) {
				t.Fatal(got)
			}
			if (!fault && got[2].Outcome != p.UpdateSuccess) || (fault && got[2].Outcome != p.UpdateFailed) {
				t.Fatal(got[2])
			}
			hosts := map[p.Host]bool{}
			for _, b := range got[2].Readbacks {
				h := b.Target.Claim.Host
				hosts[h] = true
				if b.Entry != p.Verified || !strings.Contains(updateBytes(t, filepath.Join(b.Target.Path, "SKILL.md")), "freshneedle") {
					t.Fatal(b)
				}
				if fault && h == p.Codex {
					if b.Index != p.VerificationFailed || len(b.Issues) == 0 || updateBytes(t, table) != before {
						t.Fatal(b)
					}
				} else if b.Index != p.Verified {
					t.Fatal(b)
				}
			}
			if !hosts[p.Codex] || !hosts[p.Claude] {
				t.Fatal(hosts)
			}
			cli := filepath.Join(x.Home, ".claude", "skills", "kitmesh-skill-index")
			for term, slug := range map[string]string{"freshneedle": "probe", "oldneedle": "kept"} {
				cmd := exec.Command("./search", term)
				cmd.Dir = cli
				out, err := cmd.CombinedOutput()
				if err != nil || string(out) != filepath.Join(filepath.Dir(cli), slug, "SKILL.md")+"\n" {
					t.Fatal(term, string(out), err)
				}
			}
			if fault {
				if err := os.Chmod(static, 0700); err != nil {
					t.Fatal(err)
				}
				if health := proj.SyncIndex(p.Codex, m.Records); health.State != p.IndexHealthy {
					t.Fatal(health)
				}
				recheckUpdated(t, a, x, selection)
			}
			want := strings.Replace(before, "读取资源", "freshneedle", 1)
			if want == before || !strings.Contains(want, "oldneedle") || updateBytes(t, table) != want {
				t.Fatal(updateBytes(t, table))
			}
			for _, target := range impact.Targets {
				for _, name := range []string{"SKILL.md", ".kitmesh-managed.json"} {
					info, err := os.Stat(filepath.Join(target.Path, name))
					if err != nil || !info.ModTime().Equal(stamp) {
						t.Fatal(target.Path, name, info, err)
					}
				}
			}
		})
	}
}

func recheckUpdated(t *testing.T, a *App, x testkit.Update, selection p.UpdateSelection) {
	t.Helper()
	a.CheckNow()
	a.ReviewUpdates(selection)
	v := a.Model().Updates
	for _, r := range v.Review.Excluded {
		if r.Outcome != p.UpdateSkipped {
			t.Fatal(r)
		}
	}
	if v.Phase != UpdateReported || v.Err != nil || v.Review.ID != "" || len(v.Review.Excluded) != len(selection.Roots)+len(selection.Originals) || strings.Count(updateBytes(t, filepath.Join(x.Home, "commands")), " merge --ff-only ") != 1 {
		t.Fatal(v)
	}
}

func TestUpdatesScanFailureS14(t *testing.T) {
	x := updateSample(t)
	script, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	// 逐项复核通过后才让个人扫描根变成普通文件。
	if err := os.MkdirAll(filepath.Join(x.Home, ".pi", "agent"), 0755); err != nil {
		t.Fatal(err)
	}
	hook := "case \"$*\" in *'merge --ff-only '*) : > \"$HOME/.pi/agent/skills\";; esac\n"
	testkit.Write(t, script, strings.Replace(updateBytes(t, script), "#!/bin/sh\n", "#!/bin/sh\n"+hook, 1))
	a := Open(x.Locations)
	a.WindowOpened()
	selection := p.UpdateSelection{Roots: []p.CanonicalPath{x.First.Root}}
	a.ReviewUpdates(selection)
	a.ConfirmUpdates(a.Model().Updates.Review.ID)
	m := a.Model()
	if m.Updates.Phase != UpdateReported || m.Updates.ScanErr == nil || m.Outcome == p.Complete || len(m.Updates.Results) != 1 || m.Updates.Results[0].Outcome != p.UpdateSuccess || testkit.Git(t, string(x.First.Root), "rev-parse", "HEAD") != testkit.Git(t, x.Remote, "rev-parse", "HEAD") {
		t.Fatal(m.Updates.Phase, m.Updates.ScanErr, m.Outcome, m.Issues, m.Updates.Results)
	}
	if err := os.Remove(filepath.Join(x.Home, ".pi", "agent", "skills")); err != nil {
		t.Fatal(err)
	}
	a.Rescan()
	if m := a.Model(); m.Outcome != p.Complete || m.CheckBlocked != "" {
		t.Fatal(m.Issues, m.CheckBlocked)
	}
	recheckUpdated(t, a, x, selection)
}
