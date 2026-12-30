package projection

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

func TestS6PublicationDoesNotWriteAfterReadbackFailure(t *testing.T) {
	for _, replacement := range []bool{false, true} {
		name := "移走"
		if replacement {
			name = "替换"
		}
		t.Run(name, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, "slot")
			if err := os.Mkdir(dir, 0755); err != nil {
				t.Fatal(err)
			}
			body, policy := filepath.Join(dir, "SKILL.md"), filepath.Join(dir, "openai.yaml")
			old := artifact{path: body, data: []byte("旧正文")}
			isolated := artifact{path: policy, data: []byte(isolationPolicy)}
			for _, file := range []artifact{old, isolated} {
				if err := writeArtifact(file); err != nil {
					t.Fatal(err)
				}
			}
			newBody := []byte("新正文")
			id, err := entryDirectory(dir)
			if err != nil {
				t.Fatal(err)
			}
			plan := entryPlan{directory: id, before: map[string]artifact{body: old, policy: isolated}, write: []artifact{{path: body, data: newBody}}, remove: []string{policy}}
			var result p.Readback
			err = publishEntry(context.Background(), p.InstallTarget{Path: dir}, plan, &result, func() error {
				if err := os.Rename(dir, dir+".moved"); err != nil {
					t.Fatal(err)
				}
				if replacement {
					if err := os.Mkdir(dir, 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(body, newBody, 0644); err != nil {
						t.Fatal(err)
					}
				}
				return errors.New("读回中断")
			})
			if err == nil || !strings.Contains(err.Error(), dir) {
				t.Fatal("读回失败未报告")
			}
			if _, err := os.Stat(policy); !os.IsNotExist(err) {
				t.Fatalf("向原路径写回隔离：%v", err)
			}
			if replacement {
				got, err := os.ReadFile(body)
				if err != nil || string(got) != string(newBody) {
					t.Fatalf("向替换目录写回正文：%s %v", got, err)
				}
			} else if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Fatalf("重建了移走的目录：%v", err)
			}
		})
	}
}

func TestS6PublicationStagesOutsideEntryBeforeRename(t *testing.T) {
	const key = "KITMESH_TEST_INTERRUPTED_ENTRY"
	if dir := os.Getenv(key); dir != "" {
		file := artifact{path: filepath.Join(dir, "SKILL.md"), data: []byte("new body")}
		_ = publishEntryStep(filepath.Dir(dir), entryStep{file.path, &file}, false, func() error {
			os.Exit(19)
			return nil
		})
		t.Fatal("未到达暂存后、改名前的中断边界")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "slot")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestS6PublicationStagesOutsideEntryBeforeRename$")
	cmd.Env = append(os.Environ(), key+"="+dir)
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 19 {
		t.Fatalf("未在改名前中断：%v %s", err, output)
	}
	children, err := os.ReadDir(dir)
	if err != nil || len(children) != 0 {
		t.Fatalf("中断写入了实际入口：%v %v", children, err)
	}
	paths, err := filepath.Glob(filepath.Join(root, ".kitmesh-*"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("未保留唯一暂存：%v %v", paths, err)
	}
	info, err := os.Lstat(paths[0])
	if err != nil || !info.Mode().IsRegular() || strings.HasSuffix(paths[0], ".md") {
		t.Fatalf("暂存不是指定形态：%v %v", info, err)
	}
	if got, err := os.ReadFile(paths[0]); err != nil || string(got) != "new body" {
		t.Fatalf("暂存内容不符：%q %v", got, err)
	}
}

type publicationCheckpoint struct {
	context.Context
	checks int
	at     int
	change func()
}

func (c *publicationCheckpoint) Err() error {
	c.checks++
	if c.checks == c.at {
		c.change()
	}
	return c.Context.Err()
}

func TestS6PublicationStopsOnDirectoryDriftBeforeNextWrite(t *testing.T) {
	for _, replacement := range []string{"移走", "替换", "链接"} {
		t.Run(replacement, func(t *testing.T) {
			root, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			dir := filepath.Join(root, "slot")
			if err := os.Mkdir(dir, 0755); err != nil {
				t.Fatal(err)
			}
			body, marker := filepath.Join(dir, "SKILL.md"), filepath.Join(dir, markerName)
			oldBody := artifact{path: body, data: []byte("old body")}
			oldMarker := artifact{path: marker, data: []byte("old marker")}
			for _, file := range []artifact{oldBody, oldMarker} {
				if err := writeArtifact(file); err != nil {
					t.Fatal(err)
				}
			}
			id, err := entryDirectory(dir)
			if err != nil {
				t.Fatal(err)
			}
			plan := entryPlan{directory: id, before: map[string]artifact{body: oldBody, marker: oldMarker},
				write: []artifact{{path: body, data: []byte("new body")}, {path: marker, data: []byte("new marker")}}}
			ctx := &publicationCheckpoint{Context: context.Background(), at: 3, change: func() {
				if err := os.Rename(dir, dir+".moved"); err != nil {
					t.Fatal(err)
				}
				switch replacement {
				case "替换":
					if err := os.Mkdir(dir, 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(marker, []byte("old marker"), 0644); err != nil {
						t.Fatal(err)
					}
				case "链接":
					if err := os.Symlink(dir+".moved", dir); err != nil {
						t.Fatal(err)
					}
				}
			}}
			var result p.Readback
			err = publishEntry(ctx, p.InstallTarget{Path: dir}, plan, &result, func() error { t.Fatal("目录变化后仍读回"); return nil })
			if err == nil || !strings.Contains(err.Error(), dir) || len(result.EntryCompleted) != 1 ||
				result.EntryCompleted[0] != body || len(result.EntryPending) != 1 || result.EntryPending[0] != marker {
				t.Fatalf("未在实际中断位置停止：%+v %v", result, err)
			}
			if replacement != "移走" {
				if got, err := os.ReadFile(marker); err != nil || string(got) != "old marker" {
					t.Fatalf("外部目录受损：%s %v", got, err)
				}
			} else if _, err := os.Lstat(dir); !os.IsNotExist(err) {
				t.Fatalf("目录被重建：%v", err)
			}
		})
	}
}

func TestS6PublicationStopsOnAgentsDriftBeforePolicyRemoval(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "slot")
	agents := filepath.Join(dir, "agents")
	if err := os.MkdirAll(agents, 0755); err != nil {
		t.Fatal(err)
	}
	body := artifact{path: filepath.Join(dir, "SKILL.md"), data: []byte("旧正文")}
	policy := artifact{path: filepath.Join(agents, "openai.yaml"), data: []byte(isolationPolicy)}
	for _, file := range []artifact{body, policy} {
		if err := writeArtifact(file); err != nil {
			t.Fatal(err)
		}
	}
	plan, err := entryDirectories(dir)
	if err != nil {
		t.Fatal(err)
	}
	plan.before = map[string]artifact{body.path: body, policy.path: policy}
	plan.write = []artifact{{path: body.path, data: []byte("新正文")}}
	plan.remove = []string{policy.path}
	ctx := &publicationCheckpoint{Context: context.Background(), at: 3, change: func() {
		if err := os.Rename(agents, agents+".original"); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(agents, 0755); err != nil {
			t.Fatal(err)
		}
		if err := writeArtifact(policy); err != nil {
			t.Fatal(err)
		}
	}}
	var result p.Readback
	err = publishEntry(ctx, p.InstallTarget{Path: dir}, plan, &result, func() error {
		t.Error("策略目录变化后仍读回")
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), agents) ||
		!slices.Equal(result.EntryCompleted, []string{body.path}) || !slices.Equal(result.EntryPending, []string{policy.path}) {
		t.Errorf("策略目录变化后未保留中断位置：%+v %v", result, err)
	}
	if missing, err := policy.missing(); err != nil || missing {
		t.Fatalf("外部策略被撤：%v", err)
	}
}

func TestS6PersonalPublicationFailureSeparatesHostStatus(t *testing.T) {
	const path = "/synthetic/skills/one/agents/openai.yaml"
	indexDigest := "confirmed-table"
	for _, tc := range []struct {
		name, reason string
	}{
		{"无句末标点", "permission denied"},
		{"保留末尾空白", "permission denied  \t\n"},
		{"已有句末标点", "文件字节已变化。"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := p.InstallTarget{Work: p.InstallWork{IndexDigest: &indexDigest}}
			got := issue("", publicationFailure(target, blocked(path, tc.reason)))
			want := p.Issue{Path: path, Reason: tc.reason + "（宿主实际读取档位未确认）"}
			if got != want {
				t.Fatalf("发布错误详情为 %q %q，预期 %q %q", got.Path, got.Reason, want.Path, want.Reason)
			}
		})
	}
}

func TestS6OtherPublicationFailureRetainsItsDetail(t *testing.T) {
	const path = "/synthetic/skills/one/SKILL.md"
	const reason = "permission denied"
	got := issue("", publicationFailure(p.InstallTarget{}, blocked(path, reason)))
	want := p.Issue{Path: path, Reason: reason + "宿主实际读取档位未确认。"}
	if got != want {
		t.Fatalf("其他发布详情变化：%q %q", got.Path, got.Reason)
	}
}
