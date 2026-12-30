package git_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/git"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func planFor(t *testing.T, g *git.Git, c p.Checkout) p.CheckoutPlan {
	t.Helper()
	item := target(t, g, c)
	if err := g.Fetch(t.Context(), item); err != nil {
		t.Fatal(err)
	}
	f := inspect(t, g, c)
	return p.CheckoutPlan{Candidate: p.Candidate{Target: item, Head: f.Head, Tip: f.TrackingSHA, Skills: []p.SkillID{{Source: c.Source}}}, Behind: f.Position.Behind}
}

func wantFailure(t *testing.T, err error, want p.UpdateFailure) {
	t.Helper()
	var failure *git.UpdateError
	if !errors.As(err, &failure) || failure.FailureReason != want || failure.Recovery == "" {
		t.Fatalf("期望 %s，得到 %v", want, err)
	}
	t.Log(want, err)
}

func TestFastForwardS4S12(t *testing.T) {
	x := testkit.NewUpdate(t)
	g := git.New(x.Locations)
	root := string(x.First.Root)
	sibling := filepath.Join(x.Home, "sibling")
	testkit.Git(t, root, "worktree", "add", "-qb", "other", sibling)
	localTransport(t, "https://example.invalid/Demo/Repo.git", x.Remote)
	plan := planFor(t, g, x.First)
	plan.Candidate.Skills = append(plan.Candidate.Skills, p.SkillID{Source: x.First.Source, RelativeDir: "extra"})
	marker := filepath.Join(x.Home, "hook")
	script(t, filepath.Join(root, ".git", "hooks"), "post-merge", `touch "`+marker+`"`)
	untouched := func() string {
		return testkit.Git(t, string(x.Second.Root), "show-ref") + read(t, filepath.Join(string(x.Second.Root), "README")) + testkit.Git(t, sibling, "rev-parse", "HEAD") + read(t, filepath.Join(sibling, "SKILL.md")) + read(t, filepath.Join(root, ".git", "config"))
	}
	before := untouched()
	f, err := g.FastForward(t.Context(), plan)
	if err != nil || f.Head != plan.Candidate.Tip || f.TrackingSHA != f.Head || f.Dirty || f.Identity != plan.Candidate.Target.Identity || f.Upstream != plan.Candidate.Target.Upstream || f.SiblingConflict || read(t, filepath.Join(root, "README")) != "第三版\n" || before != untouched() {
		t.Fatal(f, err)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("执行了钩子", err)
	}
	if err := os.Rename(x.Remote, x.Remote+"-off"); err != nil {
		t.Fatal(err)
	}
	if again, err := g.FastForward(t.Context(), plan); !errors.Is(err, git.ErrUpToDate) || again.Head != f.Head {
		t.Fatal(again, err)
	}
	t.Log(plan.Candidate.Head, f.Head)
}

func TestFastForwardS5(t *testing.T) {
	x := testkit.NewCheckouts(t)
	t.Setenv("HOME", x.Home)
	g := git.New(x.Locations)
	for i := range 6 {
		c := x.First
		c.Root += p.CanonicalPath(string(rune('a' + i)))
		root := string(c.Root)
		testkit.Git(t, x.Home, "clone", "-q", string(x.First.Root), root)
		testkit.Git(t, root, "remote", "set-url", "origin", "https://example.invalid/Demo/Repo.git")
		remote := filepath.Join(x.Home, "upstream"+filepath.Base(root))
		testkit.Git(t, x.Home, "clone", "-q", x.Remote, remote)
		t.Run(filepath.Base(root), func(t *testing.T) {
			localTransport(t, "https://example.invalid/Demo/Repo.git", remote)
			plan := planFor(t, g, c)
			head := plan.Candidate.Head
			var want p.UpdateFailure
			switch i {
			case 1:
				testkit.Write(t, filepath.Join(root, "SKILL.md"), "手改")
				want = p.PreconditionChanged
			case 2:
				testkit.Git(t, root, "commit", "--allow-empty", "-qm", "分叉")
				head = strings.TrimSpace(testkit.Git(t, root, "rev-parse", "HEAD"))
				want = p.PreconditionChanged
			case 3:
				testkit.Git(t, remote, "commit", "--allow-empty", "-qm", "新版")
				want = p.TipChanged
			case 4:
				testkit.Write(t, filepath.Join(root, ".git", "index.lock"), "锁")
				want = p.LockBusy
			default:
				head = plan.Candidate.Tip
			}
			f, err := g.FastForward(t.Context(), plan)
			if want != "" {
				wantFailure(t, err, want)
			} else if err != nil {
				t.Fatal(err)
			}
			if f.Head != head || inspect(t, g, c).Head != head || i == 1 && read(t, filepath.Join(root, "SKILL.md")) != "手改" || i == 2 && !strings.Contains(err.Error(), "分叉") || i == 3 && f.TrackingSHA == plan.Candidate.Tip || i == 4 && read(t, filepath.Join(root, ".git", "index.lock")) != "锁" {
				t.Fatal(f, err)
			}
		})
	}
}

func intercept(t *testing.T, body string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	script(t, dir, "git", `set -e
real="`+real+`"
`+body+`
exec "$real" "$@"`)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func TestFastForwardS6S7(t *testing.T) {
	for _, name := range []string{"move", "replace", "redirect", "during-fetch", "branch", "upstream", "head", "tracking", "fetch", "reject", "command", "verify"} {
		t.Run(name, func(t *testing.T) {
			x := testkit.NewCheckouts(t)
			t.Setenv("HOME", x.Home)
			g := git.New(x.Locations)
			root := string(x.First.Root)
			localTransport(t, "https://example.invalid/Demo/Repo.git", x.Remote)
			plan := planFor(t, g, x.First)
			want := p.PreconditionChanged
			head := plan.Candidate.Head
			marker := filepath.Join(x.Home, "merge")
			action := "exit 99"
			switch name {
			case "move", "replace", "redirect":
				want = p.IdentityChanged
				if err := os.Rename(root, root+"-old"); err != nil {
					t.Fatal(err)
				}
				if name == "replace" {
					testkit.Git(t, x.Home, "clone", "-q", x.Remote, root)
				}
				if name == "redirect" {
					if err := os.Symlink(string(x.Second.Root), root); err != nil {
						t.Fatal(err)
					}
				}
			case "during-fetch":
				want = p.IdentityChanged
				intercept(t, `case " $* " in *" fetch "*) "$real" "$@"; mv "`+root+`" "`+root+`-old"; ln -s "`+string(x.Second.Root)+`" "`+root+`"; exit 0;; esac`)
			case "branch":
				testkit.Git(t, root, "switch", "-qc", "other")
			case "upstream":
				testkit.Git(t, root, "branch", "--unset-upstream")
			case "head":
				testkit.Git(t, root, "merge", "--ff-only", plan.Candidate.Tip+"~")
				head = strings.TrimSpace(testkit.Git(t, root, "rev-parse", "HEAD"))
			case "tracking":
				testkit.Git(t, root, "update-ref", "refs/remotes/origin/main", head)
				want = p.TipChanged
			case "fetch":
				if err := os.Rename(x.Remote, x.Remote+"-off"); err != nil {
					t.Fatal(err)
				}
				want = p.FetchFailure
			case "reject":
				testkit.Git(t, root, "branch", "fork")
				testkit.Git(t, root, "switch", "-q", "fork")
				testkit.Git(t, root, "commit", "--allow-empty", "-qm", "分叉")
				head = strings.TrimSpace(testkit.Git(t, root, "rev-parse", "HEAD"))
				testkit.Git(t, root, "switch", "-q", "main")
				action = `"$real" update-ref HEAD ` + head
				want = p.FFRejected
			case "command":
				want = p.CommandFailure
			case "verify":
				action = `"$real" "$@"; echo changed > SKILL.md; exit 0`
				head = plan.Candidate.Tip
				want = p.UpdateVerificationFailed
			}
			intercept(t, `case " $* " in *" merge "*) echo "$*" >> "`+marker+`"; `+action+`;; esac`)
			f, err := g.FastForward(t.Context(), plan)
			wantFailure(t, err, want)
			if want != p.IdentityChanged && (f.Head != head || inspect(t, g, x.First).Head != head) {
				t.Fatal(f)
			}
			if want == p.IdentityChanged {
				if strings.TrimSpace(testkit.Git(t, root+"-old", "rev-parse", "HEAD")) != head {
					t.Fatal("原检出被改写")
				}
				if name == "redirect" || name == "during-fetch" {
					if read(t, filepath.Join(string(x.Second.Root), "README")) != "第二版\n" {
						t.Fatal("改写了重定向目标")
					}
				}
			}
			if name == "verify" && (!f.Dirty || read(t, filepath.Join(root, "SKILL.md")) != "changed\n") {
				t.Fatal(f)
			}
			if name == "tracking" && f.TrackingSHA != head {
				t.Fatal(f)
			}
			if name == "reject" || name == "verify" || name == "command" {
				calls := read(t, marker)
				if strings.Count(calls, "\n") != 1 || !strings.Contains(calls, "merge --ff-only "+plan.Candidate.Tip) {
					t.Fatal(calls)
				}
			} else if _, err := os.Stat(marker); !os.IsNotExist(err) {
				t.Fatal("意外合并")
			}
		})
	}
}

func TestFastForwardMissingMemberS9(t *testing.T) {
	x := testkit.NewUpdate(t)
	g := git.New(x.Locations)
	testkit.Git(t, x.Remote, "rm", "-qr", "extra")
	testkit.Git(t, x.Remote, "commit", "-qm", "删除成员")
	localTransport(t, "https://example.invalid/Demo/Repo.git", x.Remote)
	plan := planFor(t, g, x.First)
	plan.Candidate.Skills = append(plan.Candidate.Skills, p.SkillID{Source: x.First.Source, RelativeDir: "extra"})
	wantFailure(t, g.CheckMembers(t.Context(), plan.Candidate), p.PreconditionChanged)
	f, err := g.FastForward(t.Context(), plan)
	wantFailure(t, err, p.PreconditionChanged)
	if !strings.Contains(err.Error(), "extra") || f.Head != plan.Candidate.Head || read(t, filepath.Join(string(x.First.Root), "extra", "SKILL.md")) == "" {
		t.Fatal(f, err)
	}
}
