//go:build !windows

package app_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestBatch3S7RetakeoverPreservesOriginalRole(t *testing.T) {
	for _, kind := range []string{"git", "local"} {
		t.Run(kind, func(t *testing.T) {
			l := testkit.New(t)
			repo := filepath.Join(l.Home, "kit")
			alpha, beta, project := filepath.Join(repo, "skills", "alpha"), filepath.Join(repo, "skills", "beta"), filepath.Join(repo, "project")
			for name, dir := range map[string]string{"alpha": alpha, "beta": beta, "project": project} {
				testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill(name))
				testkit.Write(t, filepath.Join(dir, "guide.md"), "原件资源 "+name)
			}
			if kind == "git" {
				testkit.Repository(t, repo, "https://github.com/demo/exit.git")
				sourceHostsWithGit(t, l, "claude", "codex")
			} else {
				testkit.SourceHosts(t, l, "claude", "codex")
			}
			seedRoot := filepath.Join(l.Home, ".claude", "skills")
			if err := os.MkdirAll(seedRoot, 0755); err != nil {
				t.Fatal(err)
			}
			for _, dir := range []string{alpha, beta, project} {
				if err := os.Symlink(dir, filepath.Join(seedRoot, filepath.Base(dir)+"-seed")); err != nil {
					t.Fatal(err)
				}
			}
			a := app.Open(l)
			if err := a.AddProject(project); err != nil {
				t.Fatal(err)
			}
			installLocal := func(dir string, targets map[p.Host]p.ExposureLevel) error {
				t.Helper()
				a.PreviewSource(dir)
				a.ConfirmInstall(review(t, a, targets).ID)
				v := a.Model().Preview
				if v.Err == nil && v.Result == nil {
					t.Fatalf("本机原件安装缺少回执：%+v", v)
				}
				a.CancelPreview()
				return v.Err
			}
			if kind == "local" {
				for _, dir := range []string{alpha, beta} {
					if err := installLocal(dir, map[p.Host]p.ExposureLevel{}); err != nil {
						t.Fatal(err)
					}
				}
			}
			takeover := func(dir string) (p.SkillID, error) {
				t.Helper()
				i := slices.IndexFunc(a.Model().Catalog.Skills, func(s p.Skill) bool {
					return s.Workspace == "" && (s.Dir == p.CanonicalPath(dir) || slices.ContainsFunc(s.Checkouts, func(c p.Checkout) bool {
						return filepath.Join(string(c.Root), filepath.FromSlash(s.ID.RelativeDir)) == dir
					}))
				})
				if i < 0 {
					t.Fatalf("未发现个人技能 %s", dir)
				}
				sk := a.Model().Catalog.Skills[i]
				c := a.PreviewTakeover(string(sk.RowID), sk.RowID)
				if c.Err != nil || !slices.ContainsFunc(c.Candidates, func(c app.TakeoverCandidate) bool {
					return c.Original.Path == p.CanonicalPath(dir)
				}) {
					t.Fatalf("接管预览失败：%+v", c)
				}
				c = a.SelectTakeover(p.CanonicalPath(dir), map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
				if c.Err != nil {
					return sk.ID, c.Err
				}
				if c.ID == 0 {
					t.Fatalf("接管未获凭据：%+v", c)
				}
				return sk.ID, a.ConfirmExposurePlan(c.ID)
			}
			betaID, err := takeover(beta)
			if err != nil {
				t.Fatal(err)
			}
			id, err := takeover(alpha)
			if err != nil {
				t.Fatal(err)
			}
			skillPath := filepath.Join(alpha, "SKILL.md")
			resource := filepath.Join(alpha, "guide.md")
			body, guide := readFile(t, skillPath), readFile(t, resource)
			betaEntry := filepath.Join(l.Home, ".codex", "skills", "beta", "SKILL.md")
			betaBody := readFile(t, betaEntry)
			state := a.Model().Records
			release := func() {
				t.Helper()
				c := a.PreviewExit("alpha", id, app.ExitRelease, "")
				if c.ID == 0 || c.Err != nil || c.Exit.RecordOnly {
					t.Fatalf("正常解除预览失败：%+v", c)
				}
				if err := a.ConfirmExposurePlan(c.ID); err != nil {
					t.Fatal(err)
				}
				a = app.Open(l)
				if !reflect.DeepEqual(state.ProjectRoots, a.Model().Records.ProjectRoots) ||
					!slices.ContainsFunc(a.Model().Records.Originals, func(o p.Original) bool { return o.Path == p.CanonicalPath(alpha) }) ||
					!bytes.Equal(body, readFile(t, skillPath)) || !bytes.Equal(guide, readFile(t, resource)) {
					t.Fatal("解除后原件角色、内容或真实项目根有变化")
				}
			}
			if kind == "git" {
				before := batch1RegistryBytes(t, l)
				a.Rescan()
				if bytes.Contains(before, []byte("releasedGitOriginal")) || !bytes.Equal(before, batch1RegistryBytes(t, l)) {
					t.Fatal("普通读回改写了未加标记的旧登记")
				}
			}
			release()
			// 解除与重新接管都经持久化入口。即使独立入口仍在，角色漂移也会阻断接管提交。
			if got, err := takeover(alpha); err != nil || got != id {
				t.Fatalf("重新接管 %s 失败：%+v %v", alpha, got, err)
			}
			after := a.Model().Records
			if !reflect.DeepEqual(state.ProjectRoots, after.ProjectRoots) ||
				!slices.ContainsFunc(after.Originals, func(o p.Original) bool { return o.Path == p.CanonicalPath(alpha) }) ||
				!slices.ContainsFunc(after.Managed, func(m p.ManagedSkill) bool { return m.ID == id }) ||
				!slices.ContainsFunc(after.Managed, func(m p.ManagedSkill) bool { return m.ID == betaID }) ||
				!bytes.Equal(body, readFile(t, skillPath)) || !bytes.Equal(guide, readFile(t, resource)) ||
				!bytes.Equal(betaBody, readFile(t, betaEntry)) {
				t.Fatalf("原件、项目根或同检出技能有变化：%+v", after)
			}
			beforeProject := batch1RegistryBytes(t, l)
			if kind == "git" {
				_, err = takeover(project)
			} else {
				err = installLocal(project, map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
			}
			if err == nil || !strings.Contains(err.Error(), "项目根") {
				t.Fatalf("项目根应拒绝接管：%v", err)
			}
			if !bytes.Equal(beforeProject, batch1RegistryBytes(t, l)) {
				t.Fatal("拒绝接管项目根时改变了登记")
			}
			release()
			if kind == "git" {
				detached := batch1RegistryBytes(t, l)
				if bytes.Count(detached, []byte(`"releasedGitOriginal"`)) != 1 {
					t.Fatal("第二轮解除应仅登记一个原件身份")
				}
				if err := a.RemoveProject(p.CanonicalPath(alpha)); err == nil || !strings.Contains(err.Error(), "个人原件") {
					t.Fatalf("项目设置应拒绝删除已解除的个人原件：%v", err)
				}
				testkit.Git(t, repo, "remote", "set-url", "origin", "https://github.com/demo/changed.git")
				a.Rescan()
				if _, err := takeover(alpha); err == nil || !strings.Contains(err.Error(), "身份不符") {
					t.Fatalf("Git 原件换来源应拒绝接管：%v", err)
				}
				testkit.Git(t, repo, "remote", "set-url", "origin", "https://github.com/demo/exit.git")
				other := filepath.Join(l.Home, "other-checkout")
				otherAlpha := filepath.Join(other, "skills", "alpha")
				testkit.Write(t, filepath.Join(otherAlpha, "SKILL.md"), string(body))
				testkit.Repository(t, other, "https://github.com/demo/exit.git")
				otherLink := filepath.Join(seedRoot, "other-alpha")
				if err := os.Symlink(otherAlpha, otherLink); err != nil {
					t.Fatal(err)
				}
				a.Rescan()
				if _, err := takeover(otherAlpha); err == nil || !strings.Contains(err.Error(), "原登记位置") {
					t.Fatalf("Git 原件换路径应拒绝接管：%v", err)
				}
				if !bytes.Equal(detached, batch1RegistryBytes(t, l)) {
					t.Fatal("拒绝时改变了登记")
				}
				if err := os.Remove(otherLink); err != nil {
					t.Fatal(err)
				}
				a.Rescan()
				if got, err := takeover(alpha); err != nil || got != id {
					t.Fatalf("第二轮重新接管失败：%+v %v", got, err)
				}
				count := 0
				for _, o := range app.Open(l).Model().Records.Originals {
					if o.Path == p.CanonicalPath(alpha) {
						count++
					}
				}
				if count != 1 || bytes.Contains(batch1RegistryBytes(t, l), []byte(`"releasedGitOriginal"`)) {
					t.Fatal("第二轮重新接管应清除标记并复用唯一根")
				}
				return
			}
			if err := os.Rename(alpha, alpha+"-saved"); err != nil {
				t.Fatal(err)
			}
			testkit.Write(t, skillPath, string(body))
			a.Rescan()
			beforeReplacement := batch1RegistryBytes(t, l)
			if err := installLocal(alpha, map[p.Host]p.ExposureLevel{p.Codex: p.Direct}); err == nil || !strings.Contains(err.Error(), "与登记的原件不符") {
				t.Fatalf("替换本地原件后应拒绝接管：%v", err)
			}
			if !bytes.Equal(beforeReplacement, batch1RegistryBytes(t, l)) {
				t.Fatal("拒绝替换原件时改变了登记")
			}
		})
	}
}
