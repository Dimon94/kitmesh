package registry

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestFirstInstallS9S10WriteFailures(t *testing.T) {
	const old = `{"schemaVersion":1,"projectScanRoots":[{"canonicalPath":"/project","asFoundPath":"/project"}],"sourceMappings":{},"checkoutObservations":{}}`
	const current = `{"schemaVersion":3,"projectScanRoots":[{"canonicalPath":"/project","asFoundPath":"/project"}],"sourceMappings":{},"checkoutObservations":{},"managedSkills":[],"visibilityClaims":[]}`
	for _, tc := range []struct {
		name, input string
		reason      Reason
	}{
		{"留存失败", old, WriteFailed},
		{"替换前写入失败", old, WriteFailed},
		{"留存后外部修改", old, ExternallyModified},
		{"替换后待核实", old, DurabilityUnconfirmed},
		{"保留检出后重选", current, WriteFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			r := New(l)
			support := filepath.Dir(r.path)
			root := filepath.Join(support, "Sources", "97FC440B-5760-45BC-B13D-EC43B70090B3")
			skillPath := filepath.Join(root, "demo", "SKILL.md")
			const markdown = "---\nname: demo\ndescription: retained original\n---\n# Demo\n"
			const source = "github.com/Owner/repo"
			testkit.Write(t, r.path, tc.input)
			testkit.Write(t, skillPath, markdown)
			resource := filepath.Join(root, "asset")
			testkit.Write(t, resource, "完整检出内的未选资源")
			testkit.Repository(t, root, "https://"+source+".git")
			selectOriginal := func() Change {
				t.Helper()
				o, err := discovery.OriginalAt(p.CanonicalPath(filepath.Dir(skillPath)))
				if err != nil {
					t.Fatal(err)
				}
				return RegisterOriginals([]p.Registration{{Original: o, Install: &p.FirstInstall{
					ID: p.SkillID{Source: source, RelativeDir: "demo"}, Root: p.CanonicalPath(root), Slug: "demo",
					Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed},
				}}})
			}
			read := func(path, want string) {
				t.Helper()
				if raw, err := os.ReadFile(path); err != nil || string(raw) != want {
					t.Fatalf("%s 保存的字节为 %q，错误 %v", path, raw, err)
				}
			}
			previous, err := r.Load()
			if err != nil {
				t.Fatal(err)
			}
			checkCopies := func(want int) {
				t.Helper()
				files, err := filepath.Glob(filepath.Join(support, "registry.v*.pre-migration-*.json"))
				if err != nil || len(files) != want {
					t.Fatalf("应留存 %d 份原字节，得到 %v %v", want, files, err)
				}
				for _, file := range files {
					read(file, old)
				}
			}
			const external = `{"schemaVersion":1,"projectScanRoots":[{"canonicalPath":"/external","asFoundPath":"/external"}],"sourceMappings":{},"checkoutObservations":{}}`
			calls, copies := 0, 1
			expectedDisk := tc.input
			r.replace = func(from, to string) (bool, error) {
				calls++
				checkCopies(copies)
				if tc.reason == DurabilityUnconfirmed {
					replaced, err := replaceFile(from, to)
					if err != nil {
						t.Fatal(err)
					}
					return replaced, errors.New("目录同步失败")
				}
				return false, os.ErrPermission
			}
			switch tc.name {
			case "留存失败":
				copies = 0
				blocked := filepath.Join(support, fmt.Sprintf("registry.v1.pre-migration-%x.json", sha256.Sum256([]byte(old))))
				testkit.Write(t, blocked, "其他文件")
				t.Cleanup(func() { read(blocked, "其他文件") })
			case "留存后外部修改":
				if _, err := r.preserveMigration(1); err != nil {
					t.Fatal(err)
				}
				testkit.Write(t, r.path, external)
				expectedDisk = external
			case "保留检出后重选":
				copies = 0
			}

			got, err := r.Commit(selectOriginal())
			var failure *CommitError
			if !errors.As(err, &failure) || failure.Reason != tc.reason || !reflect.DeepEqual(got, p.Records{}) {
				t.Fatalf("期望 %s 和空结果，得到 %+v %v", tc.reason, got, err)
			}
			t.Logf("%s %v", tc.reason, err)
			if tc.name == "留存失败" || tc.reason == ExternallyModified {
				if calls != 0 {
					t.Fatalf("不应替换登记，实际 %d 次", calls)
				}
			} else if calls != 1 {
				t.Fatalf("登记替换尝试 %d 次", calls)
			}
			read(skillPath, markdown)
			read(resource, "完整检出内的未选资源")
			if tc.reason != DurabilityUnconfirmed {
				read(r.path, expectedDisk)
			}

			switch tc.reason {
			case ExternallyModified, DurabilityUnconfirmed:
				if got, err := r.Commit(selectOriginal()); err == nil || !strings.Contains(err.Error(), "重新读取") || !reflect.DeepEqual(got, p.Records{}) {
					t.Fatalf("未重读时发布记录 %+v %v", got, err)
				}
				reopened, err := r.Load()
				if err != nil {
					t.Fatal(err)
				}
				if tc.reason == ExternallyModified {
					if reopened.SchemaVersion != 1 || len(reopened.ProjectRoots) != 1 || reopened.ProjectRoots[0].Path != "/external" || len(reopened.Originals) != 0 {
						t.Fatalf("重读外部旧档不符 %+v", reopened)
					}
				} else if reopened.SchemaVersion != 3 || len(reopened.Originals) != 1 || len(reopened.Claims) != 1 {
					t.Fatalf("重读替换后的新档不符 %+v", reopened)
				}
			case WriteFailed:
				if tc.input == old {
					if got, err := r.Commit(selectOriginal()); err == nil || !strings.Contains(err.Error(), "重新读取") || !reflect.DeepEqual(got, p.Records{}) {
						t.Fatalf("迁移失败后未重读就发布记录 %+v %v", got, err)
					}
				}
				if tc.name == "留存失败" {
					return
				}
				if before, err := r.Load(); err != nil || !reflect.DeepEqual(before, previous) {
					t.Fatalf("写入失败后发布了拟议记录 %+v %v", before, err)
				}
				calls = 0
				r.replace = func(from, to string) (bool, error) {
					calls++
					checkCopies(copies)
					return replaceFile(from, to)
				}
				got, err := r.Commit(selectOriginal())
				reopened, readErr := New(l).Load()
				if err != nil || readErr != nil || calls != 1 || !reflect.DeepEqual(got, reopened) || got.SchemaVersion != 3 ||
					len(got.Originals) != 1 || len(got.Managed) != 1 || len(got.Claims) != 1 || !reflect.DeepEqual(got.ProjectRoots, previous.ProjectRoots) {
					t.Fatalf("重选提交未保全本批和既有项目 %+v，替换 %d 次，错误 %v %v", got, calls, err, readErr)
				}
				t.Logf("重选后替换 %d 次，重开得到一份原件、一条受管记录和一个主张", calls)
			}
			checkCopies(copies)
		})
	}
}
