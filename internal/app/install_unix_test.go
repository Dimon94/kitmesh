//go:build !windows

package app

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestSelectInstallExitGit(t *testing.T) {
	l := publicInstall(t, "codex")
	posted := make(chan func(), 1)
	a := OpenWithPost(l, func(f func()) { posted <- f })
	t.Cleanup(a.TerminateInFlight)
	awaitProjectPost(t, posted)()
	a.PreviewSource("Demo/Repo")
	awaitProjectPost(t, posted)()
	v := a.Model().Preview
	if v.Err != nil || len(v.Candidates) == 0 {
		t.Fatal(v)
	}

	// 只拦截选择后的复核。孙进程启动后再报告 PID，确保能区分只杀组长和整组回收。
	path := filepath.Join(l.Home, "review-pids")
	testkit.Script(t, filepath.Join(l.Home, "git"), fmt.Sprintf("sleep 3 &\necho $$ $! > %q\nwait\n", path))
	t.Setenv("PATH", l.Home+":"+os.Getenv("PATH"))
	a.SelectInstall([]p.SkillID{v.Candidates[0].ID}, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
	var leader, child int
	for end := time.Now().Add(5 * time.Second); ; {
		data, _ := os.ReadFile(path)
		if _, err := fmt.Sscan(string(data), &leader, &child); err == nil {
			break
		}
		if time.Now().After(end) {
			t.Fatal("复核未启动 Git", a.Model().Preview)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if group, err := syscall.Getpgid(child); err != nil || group != leader {
		t.Fatal("子进程未加入 Git 进程组", leader, child, group, err)
	}
	start := time.Now()
	a.TerminateInFlight()
	elapsed := time.Since(start)
	for _, id := range []int{leader, child, -leader} {
		if err := syscall.Kill(id, 0); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("退出后仍可见 PID 或进程组 %d，%v", id, err)
		}
	}
	t.Logf("Git PID=%d 子进程=%d PGID=%d 退出耗时=%s", leader, child, leader, elapsed)
	if elapsed > 2*time.Second {
		t.Fatal("退出未及时回收复核进程")
	}
}

func publicInstall(t *testing.T, hosts ...string) p.Locations {
	t.Helper()
	l, source := testkit.NewSource(t)
	root := string(source.Root)
	testkit.Write(t, filepath.Join(root, "third/SKILL.md"), "---\nname: third\ndescription: 未选原件\n---\nthird\n")
	testkit.Git(t, root, "add", "third")
	testkit.Git(t, root, "commit", "-qm", "third")
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	testkit.SourceHosts(t, l, hosts...)
	file := filepath.Join(l.Home, "bin/git")
	testkit.Script(t, file, `export GIT_ALLOW_PROTOCOL=file
case " $* " in *" clone "*) echo clone >> "`+l.Home+`/clones";; esac
exec "`+git+`" -c "url.file://`+root+`.insteadOf=https://github.com/Demo/Repo.git" "$@"
`)
	t.Setenv("PATH", os.Getenv("PATH")+":/usr/bin:/bin")
	return l
}

func TestInstallPublicS1S4S9S11(t *testing.T) {
	for n, name := range []string{"alpha", "library", "batch"} {
		t.Run(name, func(t *testing.T) {
			n++
			l := publicInstall(t, "codex", "claude", "pi")
			if n == 2 {
				for _, host := range []string{"codex", "claude", "pi"} {
					if err := os.Remove(filepath.Join(l.Home, "bin", host)); err != nil {
						t.Fatal(err)
					}
				}
			}
			a := Open(l)
			a.WindowOpened()
			wait := desktop(t, a)
			a.PreviewSource("Demo/Repo")
			wait(func(m SkillReadModel) bool { return !m.Preview.Reading })
			v := a.Model().Preview
			if len(v.Candidates) != 3 || n == 2 && len(v.Profiles) != 0 {
				t.Fatal(v)
			}
			var ids []p.SkillID
			for _, c := range v.Candidates[:n] {
				ids = append(ids, c.ID)
			}
			targets := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
			if n == 2 {
				targets = map[p.Host]p.ExposureLevel{}
			}
			if n == 3 {
				targets[p.Claude] = p.Indexed
			}
			a.SelectInstall(ids, targets)
			wait(func(m SkillReadModel) bool { return !m.Preview.Reviewing })
			plan := a.Model().Preview.Review
			if plan == nil || len(plan.Impact.Targets) != n*len(targets) {
				t.Fatal(a.Model().Preview)
			}
			a.ConfirmInstall(plan.ID)
			a.CheckNow()
			a.ConfirmInstall(plan.ID)
			a.CancelPreview()
			if m := a.Model(); m.Progress != nil || !m.Preview.Saving {
				t.Fatal(m.Preview)
			}
			wait(func(m SkillReadModel) bool { return !m.Loading && !m.Preview.Saving })
			result := a.Model().Preview.Result
			if result == nil || len(result.Readbacks) != n*len(targets) {
				t.Fatal(a.Model().Preview)
			}
			for _, r := range result.Readbacks {
				if !Installed(r) || r.Target.Root != v.Destination {
					t.Fatal(r)
				}
				data, err := os.ReadFile(filepath.Join(r.Target.IndexPath, "catalog.tsv"))
				if err != nil || strings.Count(string(data), "SKILL.md") != n || !strings.Contains(string(data), r.Target.Path) {
					t.Fatal(err, string(data))
				}
				t.Log("逐目标读回", r.Target.Path, r.Target.Original.Path, r.Entry, r.Index, r.Rule)
			}
			root := string(v.Destination)
			if _, err := os.Stat(filepath.Join(root, "third/SKILL.md")); err != nil {
				t.Fatal(err)
			}
			a = Open(l)
			m := a.Model()
			if len(m.Records.Originals) != n || len(m.Records.Claims) != n*len(targets) || len(m.Catalog.Skills) != n {
				t.Fatal(m.Records, m.Catalog.Skills)
			}
			a.Search("阅读 alpha")
			if a.Model().Library.Count != 1 {
				t.Fatal(a.Model().Library)
			}
			row := a.Model().Library.Groups[0].Rows[0]
			a.Read(row.RowID, "")
			if r := a.Model().Reader; r.Err != nil || !strings.Contains(r.Text, "阅读 alpha") || len(r.Installations) != len(targets) {
				t.Fatal(r)
			}
			a.CloseReader()
			if n == 2 {
				if _, err := os.Stat(filepath.Join(l.ConfigDir, "com.dimon.kitmesh/remembered-source-hosts.json")); !os.IsNotExist(err) {
					t.Fatal(err)
				}
				testkit.SourceHosts(t, l, "codex")
				a.PreviewRetained(row.RowID, row.Dir)
				a.SelectInstall(ids[:1], map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
				if a.Model().Preview.Review == nil {
					t.Fatal(a.Model().Preview)
				}
				a.ConfirmInstall(a.Model().Preview.Review.ID)
				m = a.Model()
				if m.Preview.Result == nil || !Installed(m.Preview.Result.Readbacks[0]) || len(m.Records.Originals) != 2 || len(m.Records.Managed) != 1 {
					t.Fatal(m.Preview, m.Records)
				}
				link, err := filepath.EvalSymlinks(filepath.Join(l.Home, ".codex/skills/alpha/resource.txt"))
				if err != nil || link != filepath.Join(root, "alpha/resource.txt") {
					t.Fatal(link, err)
				}
				t.Log("实际入库后重开、搜索、阅读、原行首装", row.Dir, link)
			}
			if n == 3 {
				if err := os.Remove(filepath.Join(l.Home, "bin/claude")); err != nil {
					t.Fatal(err)
				}
				a.PreviewRetained(row.RowID, row.Dir)
				if v := a.Model().Preview; len(v.Targets) != 1 || v.Targets[p.Codex] != p.Indexed || v.Review != nil {
					t.Fatal(v)
				}
			}
			if clones, err := os.ReadFile(filepath.Join(l.Home, "clones")); err != nil || string(clones) != "clone\n" {
				t.Fatal(string(clones), err)
			}
		})
	}
}

func TestInstallPublicChangesS7S9(t *testing.T) {
	for _, change := range []string{"root", "head", "content", "destination", "commit"} {
		t.Run(change, func(t *testing.T) {
			l := publicInstall(t, "codex")
			a := Open(l)
			a.PreviewSource("Demo/Repo")
			v := a.Model().Preview
			if v.Err != nil {
				t.Fatal(v.Err)
			}
			c := v.Candidates[0]
			root := string(c.Checkout.Root)
			selectOne := func() PreviewID {
				a.SelectInstall([]p.SkillID{c.ID}, map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
				if a.Model().Preview.Review == nil {
					t.Fatal(a.Model().Preview)
				}
				return a.Model().Preview.Review.ID
			}
			id := selectOne()
			dst := string(v.Destination)
			switch change {
			case "root":
				if err := os.Rename(root, root+".old"); err != nil {
					t.Fatal(err)
				}
				testkit.Git(t, l.Home, "clone", "-q", root+".old", root)
				testkit.Git(t, root, "remote", "set-url", "origin", "https://github.com/Demo/Repo.git")
			case "head":
				testkit.Git(t, root, "commit", "--allow-empty", "-qm", "change")
			case "content":
				testkit.Write(t, filepath.Join(root, "alpha/resource.txt"), "edited")
			case "destination":
				testkit.Write(t, filepath.Join(dst, "keep"), "occupied")
			case "commit":
				if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
					t.Fatal(err)
				}
				if err := os.Chmod(filepath.Dir(filepath.Dir(dst)), 0555); err != nil {
					t.Fatal(err)
				}
			}
			a.ConfirmInstall(id)
			a.ConfirmInstall(id)
			current := a.Model().Preview
			if current == nil || current.Err == nil || current.Result != nil || current.Review != nil {
				t.Fatal(current)
			}
			if _, err := os.Stat(filepath.Join(l.Home, ".codex")); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if change == "commit" {
				if err := os.Chmod(filepath.Dir(filepath.Dir(dst)), 0755); err != nil {
					t.Fatal(err)
				}
				if !strings.Contains(current.Err.Error(), dst) {
					t.Fatal(current.Err)
				}
				a.ConfirmInstall(selectOne())
				if m := a.Model(); m.Preview.Result == nil || !Installed(m.Preview.Result.Readbacks[0]) || len(m.Records.Originals) != 1 {
					t.Fatal(m.Preview)
				}
			} else if change == "destination" {
				if b, err := os.ReadFile(filepath.Join(dst, "keep")); err != nil || string(b) != "occupied" {
					t.Fatal(err)
				}
			} else if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Fatal(err)
			}
		})
	}
}
