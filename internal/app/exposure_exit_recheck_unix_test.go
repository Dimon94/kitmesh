//go:build !windows

package app_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestExitRecheckIssuesNewConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		action     app.ExitAction
		host       p.Host
		recordOnly bool
		keepEdit   bool
	}{
		{name: "单停", action: app.ExitStopHost, host: p.Codex},
		{name: "全停", action: app.ExitStopAll},
		{name: "解除", action: app.ExitRelease},
		{name: "仅移除记录", action: app.ExitRelease, recordOnly: true},
		{name: "按修改后正文重新披露", action: app.ExitRelease, keepEdit: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "claude")
			_, sk, original := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Claude: p.Direct})
			a := app.Open(l)
			registry := filepath.Join(support(l), "registry.json")
			history := usageHistoryPath(l)
			source := filepath.Join(string(original.Path), "SKILL.md")
			entry := filepath.Join(l.Home, ".codex", "skills", "alpha")
			watched := []string{registry, history}
			if tc.recordOnly {
				stop := a.PreviewExit("alpha", sk.ID, app.ExitStopAll, "")
				if stop.ID == 0 {
					t.Fatalf("全停准备失败：%+v", stop)
				}
				if err := a.ConfirmExposurePlan(stop.ID); err != nil {
					t.Fatal(err)
				}
				if err := os.RemoveAll(string(original.Path)); err != nil {
					t.Fatal(err)
				}
			} else {
				watched = append(watched, source, filepath.Join(entry, "SKILL.md"),
					filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index", "catalog.tsv"),
					filepath.Join(l.Home, ".claude", "skills", "alpha", "SKILL.md"))
			}
			first := a.PreviewExit("alpha", sk.ID, tc.action, tc.host)
			if first.ID == 0 || first.Err != nil || first.Exit == nil || first.Exit.RecordOnly != tc.recordOnly {
				t.Fatalf("退出预览不可确认：%+v", first)
			}
			if tc.recordOnly {
				residue := filepath.Join(entry, "SKILL.md")
				testkit.Write(t, residue, skill("alpha"))
				assertExitConfirmationStale(t, a, first.ID, append(watched, residue))
				if err := os.RemoveAll(entry); err != nil {
					t.Fatal(err)
				}
			} else {
				before := readFile(t, source)
				testkit.Write(t, source, string(before)+"\n正文已修改\n")
				assertExitConfirmationStale(t, a, first.ID, watched)
				if !tc.keepEdit {
					testkit.Write(t, source, string(before))
				}
			}
			before := snapshotStopFiles(t, watched...)
			a.RecheckExposure()
			assertStopFiles(t, before)
			next := a.Model().ExposurePreview
			if next == nil || next.ID == 0 || next.ID == first.ID || next.Err != nil || next.Stale ||
				next.Exit == nil || next.Exit.Action != tc.action || next.Exit.RecordOnly != tc.recordOnly ||
				tc.host != "" && (len(next.Exit.Hosts) != 1 || next.Exit.Hosts[0] != tc.host) {
				t.Fatalf("重查未核发正确的新确认：%+v", next)
			}
			if err := a.ConfirmExposurePlan(first.ID); err != nil || a.Model().ExposurePreview != next {
				t.Fatalf("旧编号仍可提交：%v", err)
			}
			assertStopFiles(t, before)
			if err := a.ConfirmExposurePlan(next.ID); err != nil {
				t.Fatal(err)
			}
			report := a.Model().ExposureReport
			if report == nil || report.Exit == nil || report.Exit.Stage != app.ExitComplete || report.Exit.Disclosure.Action != tc.action {
				t.Fatalf("使用新编号未完成退出：%+v", report)
			}
			if tc.recordOnly {
				if len(a.Model().Records.Managed) != 0 || len(a.Model().Records.Claims) != 0 ||
					len(a.Model().Records.Originals) != 0 {
					t.Fatalf("仅移除记录后仍有登记：%+v", a.Model().Records)
				}
				if _, err := os.Stat(source); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("仅移除记录后原件应仍失联：%v", err)
				}
			} else if !bytes.Equal(before[source], readFile(t, source)) {
				t.Fatal("确认后原件正文变化")
			}
			saved := readFile(t, registry)
			if err := a.ConfirmExposurePlan(next.ID); err != nil || a.Model().ExposureReport != report ||
				!bytes.Equal(saved, readFile(t, registry)) {
				t.Fatalf("新编号可重复提交：%v", err)
			}
		})
	}
}

func TestExitRecheckRespectsCurrentBlockersAndLaterDrift(t *testing.T) {
	for _, state := range []string{"索引仍损坏", "登记受限", "重查后正文再变"} {
		t.Run(state, func(t *testing.T) {
			l, _, sk, original, table := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
			a := app.Open(l)
			source := filepath.Join(string(original.Path), "SKILL.md")
			registry := filepath.Join(support(l), "registry.json")
			entry := filepath.Join(l.Home, ".codex", "skills", "one", "SKILL.md")
			paths := []string{source, registry, entry, table, usageHistoryPath(l)}
			first := a.PreviewExit("one", sk.ID, app.ExitStopAll, "")
			if first.ID == 0 {
				t.Fatalf("缺少初始确认：%+v", first)
			}
			if state == "索引仍损坏" {
				testkit.Write(t, table, "损坏索引")
			} else {
				testkit.Write(t, source, string(readFile(t, source))+"\n正文已修改\n")
			}
			assertExitConfirmationStale(t, a, first.ID, paths)
			if state == "登记受限" {
				testkit.Write(t, registry, "损坏登记")
			}
			before := snapshotStopFiles(t, paths...)
			a.RecheckExposure()
			assertStopFiles(t, before)
			next := a.Model().ExposurePreview
			if state != "重查后正文再变" {
				if next == nil || next.Err == nil || next.ID != 0 {
					t.Fatalf("仍有阻断时核发确认：%+v", next)
				}
				if err := a.ConfirmExposurePlan(first.ID); err != nil {
					t.Fatal(err)
				}
				assertStopFiles(t, before)
				return
			}
			if next == nil || next.ID == 0 || next.ID == first.ID {
				t.Fatalf("重查未核发新确认：%+v", next)
			}
			testkit.Write(t, source, string(before[source])+"\n正文再次修改\n")
			assertExitConfirmationStale(t, a, next.ID, paths)
		})
	}
}

func assertExitConfirmationStale(t *testing.T, a *app.App, id app.PreviewID, paths []string) {
	t.Helper()
	before := snapshotStopFiles(t, paths...)
	err := a.ConfirmExposurePlan(id)
	if preview := a.Model().ExposurePreview; err == nil || preview == nil || !preview.Stale || preview.ID != 0 {
		t.Fatalf("实物变化后退出确认未失效：%v，%+v", err, preview)
	}
	assertStopFiles(t, before)
}

const upstreamExitSkill = "---\r\n  name: alpha\r\n  description: |\r\n    技能简介\r\n    disable-model-invocation: true\r\n  disable-model-invocation: true\r\n---\r\n合成正文\r\n"

func installExitSkill(t *testing.T, l p.Locations, level p.ExposureLevel) (*app.App, p.SkillID, string) {
	t.Helper()
	return installExitSkillText(t, l, level, upstreamExitSkill)
}

func installExitSkillText(t *testing.T, l p.Locations, level p.ExposureLevel, source string) (*app.App, p.SkillID, string) {
	t.Helper()
	dir := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), source)
	testkit.Write(t, filepath.Join(dir, "AAA.txt"), "受管资源\n")
	a := app.Open(l)
	a.PreviewSource(dir)
	id := a.Model().Preview.Candidates[0].ID
	a.SelectInstall([]p.SkillID{id}, map[p.Host]p.ExposureLevel{p.Antigravity: level, p.Codex: p.Direct})
	review := a.Model().Preview.Review
	if review.ID == 0 {
		t.Fatalf("合成技能未披露安装：%+v", review)
	}
	a.ConfirmInstall(review.ID)
	a.CancelPreview()
	for _, c := range a.Model().Records.Claims {
		if c.ID == id && c.Host == p.Antigravity && c.Level == level {
			return a, id, filepath.Join(l.Home, ".gemini", "config", "skills", "alpha")
		}
	}
	t.Fatalf("合成技能未登记 %s：%+v", level, a.Model().Records)
	return nil, p.SkillID{}, ""
}

func TestExitEntryOwnershipRecheck(t *testing.T) {
	for _, action := range []app.ExitAction{app.ExitStopHost, app.ExitStopAll, app.ExitRelease} {
		for _, scenario := range []struct {
			name, leaf, reason string
			level              p.ExposureLevel
		}{
			{"常驻同内容策略", "agents/openai.yaml", "常驻入口不应包含此文件，无法确认来源", p.Direct},
			{"常驻同内容策略且登记按需", "agents/openai.yaml", "常驻入口不应包含此文件，无法确认来源", p.Direct},
			{"缺正文摘要", ".kitmesh-managed.json", "入口标记缺少正文摘要", p.Indexed},
			{"短正文摘要", ".kitmesh-managed.json", "入口标记的正文摘要格式无法识别", p.Indexed},
			{"非字符串摘要", ".kitmesh-managed.json", "入口标记的正文摘要格式无法识别", p.Indexed},
			{"非十六进制摘要", ".kitmesh-managed.json", "入口标记的正文摘要格式无法识别", p.Indexed},
			{"正文不符", "SKILL.md", "正文与标记记录不符", p.Indexed},
			{"无正文仍有策略", "agents/openai.yaml", "入口缺少 SKILL.md，无法确认此文件的来源", p.Indexed},
			{"策略内容不同", "agents/openai.yaml", "入口含非受管内容", p.Indexed},
			{"正文不可读", "SKILL.md", "无法读取此位置", p.Indexed},
		} {
			t.Run(string(action)+"/"+scenario.name, func(t *testing.T) {
				l := testkit.New(t)
				t.Setenv("HOME", l.Home)
				testkit.SourceHosts(t, l, "antigravity", "codex")
				_, _, indexed := batch1InstallPersonal(t, l, "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
				a, id, entry := installExitSkill(t, l, scenario.level)
				source := filepath.Join(l.Home, "alpha", "SKILL.md")
				codexEntry := filepath.Join(l.Home, ".codex", "skills", "alpha")
				codexBody, codexMarker := filepath.Join(codexEntry, "SKILL.md"), filepath.Join(codexEntry, ".kitmesh-managed.json")
				body, marker := filepath.Join(entry, "SKILL.md"), filepath.Join(entry, ".kitmesh-managed.json")
				policy := filepath.Join(entry, "agents", "openai.yaml")
				policyBytes := readFile(t, filepath.Join(filepath.Dir(entry), filepath.Base(string(indexed.Path)), "agents", "openai.yaml"))
				external := filepath.Join(l.Home, "openai.yaml")
				testkit.Write(t, external, string(policyBytes))
				host := p.Host("")
				if action == app.ExitStopHost {
					host = p.Antigravity
				}
				failedPath := filepath.Join(entry, scenario.leaf)
				moveEntry := true
				var approved *app.ExposureConfirm
				var restoreAccess func()
				switch scenario.name {
				case "常驻同内容策略", "常驻同内容策略且登记按需":
					moveEntry = false
					if scenario.name == "常驻同内容策略且登记按需" {
						entryBytes := snapshotStopFiles(t, body, marker)
						sel := batch2Selection(t, a, id, p.CanonicalPath(filepath.Dir(source)), p.Antigravity, p.Indexed)
						plan := planScopedIndex(t, a, []p.Selection{sel}, 1)
						if err := a.ConfirmExposurePlan(plan.ID); err != nil {
							t.Fatal(err)
						}
						exposureClaim(t, a, sel, p.Indexed)
						approved = a.PreviewExit("alpha", id, action, host)
						if approved.ID == 0 || approved.Err != nil {
							t.Fatalf("旧入口应能确认退出：%+v", approved)
						}
						for path, data := range entryBytes {
							testkit.Write(t, path, string(data))
						}
					} else {
						testkit.Write(t, policy, string(policyBytes))
					}
				case "缺正文摘要", "短正文摘要", "非字符串摘要", "非十六进制摘要":
					var data map[string]any
					if err := json.Unmarshal(readFile(t, marker), &data); err != nil {
						t.Fatal(err)
					}
					switch scenario.name {
					case "缺正文摘要":
						delete(data, "generatedBodySHA256")
					case "短正文摘要":
						data["generatedBodySHA256"] = "abc"
					case "非字符串摘要":
						data["generatedBodySHA256"] = 123
					case "非十六进制摘要":
						data["generatedBodySHA256"] = strings.Repeat("z", 64)
					}
					encoded, err := json.Marshal(data)
					if err != nil {
						t.Fatal(err)
					}
					testkit.Write(t, marker, string(encoded))
				case "正文不符":
					testkit.Write(t, body, string(readFile(t, body))+"用户改动\n")
				case "无正文仍有策略":
					if err := os.Remove(body); err != nil {
						t.Fatal(err)
					}
				case "策略内容不同":
					testkit.Write(t, policy, "policy:\n  allow_implicit_invocation: true\n")
					moveEntry = false
				}

				table := filepath.Join(filepath.Dir(entry), "kitmesh-skill-index", "catalog.tsv")
				rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
				files := []string{source, marker, policy, filepath.Join(entry, "AAA.txt"), codexBody, codexMarker, table, rule,
					filepath.Join(support(l), "registry.json"), external}
				if scenario.name != "无正文仍有策略" {
					files = append(files, body)
				}
				before := snapshotStopFiles(t, files...)
				if scenario.name == "正文不可读" {
					if os.Geteuid() == 0 {
						t.Skip("root 不受文件读取权限限制")
					}
					restoreAccess = restrictStopAccess(t, body)
				}
				var first *app.ExposureConfirm
				if approved == nil {
					first = a.PreviewExit("alpha", id, action, host)
				} else {
					err := a.ConfirmExposurePlan(approved.ID)
					first = a.Model().ExposurePreview
					if err == nil || first == nil || !first.Stale {
						t.Fatalf("入口档位变化后旧确认仍可写入：%v %+v", err, first)
					}
				}
				if restoreAccess != nil {
					restoreAccess()
					moveEntry = false
				}
				if first.Err == nil || first.ID != 0 || first.Exit == nil {
					t.Fatalf("阻断仍可确认：%+v", first)
				}
				match := func(item app.ExitItem) bool {
					return item.Status == app.ExitFailed && item.Path == failedPath &&
						item.Host == p.Antigravity && strings.Contains(item.Reason, scenario.reason)
				}
				i := slices.IndexFunc(first.Exit.Items, match)
				if i < 0 {
					t.Errorf("应在 %s 报告 %q，实际：%v", failedPath, scenario.reason, first.Err)
				} else {
					item := first.Exit.Items[i]
					switch {
					case restoreAccess != nil:
						assertStopAccessIssue(t, &p.Issue{Path: item.Path, Reason: item.Reason, RawErr: item.RawErr}, body)
					case moveEntry:
						if !strings.Contains(item.Reason, entry+" 移到所有 AI 的技能目录之外") ||
							!strings.HasSuffix(item.Reason, "保留其中的文件。移走后重新检查或重新预览，再确认。") {
							t.Errorf("应给出可执行的文件夹恢复动作：%s", item.Reason)
						}
					default:
						if !strings.HasSuffix(item.Reason, "请移走此文件，重新检查或重新预览后再确认。") {
							t.Errorf("应给出可执行的文件恢复动作：%s", item.Reason)
						}
					}
				}
				assertStopFiles(t, before)
				if scenario.name == "无正文仍有策略" {
					assertExitPathMissing(t, body)
				}

				saved := filepath.Join(l.Home, "保留的入口")
				if moveEntry {
					if err := os.Rename(entry, saved); err != nil {
						t.Fatal(err)
					}
				} else if restoreAccess == nil {
					saved = filepath.Join(l.Home, "保留的策略")
					if err := os.Rename(policy, saved); err != nil {
						t.Fatal(err)
					}
				}
				a.RecheckExposure()
				next := a.Model().ExposurePreview
				confirmExitOwnership(t, a, next, action)
				assertExitPathMissing(t, entry)
				if action == app.ExitStopHost {
					assertStopFiles(t, map[string][]byte{codexBody: before[codexBody], codexMarker: before[codexMarker]})
				} else {
					assertExitPathMissing(t, codexEntry)
				}
				assertStopFiles(t, map[string][]byte{source: before[source], external: before[external], rule: before[rule]})
				if moveEntry {
					for _, path := range files {
						if strings.HasPrefix(path, entry+string(filepath.Separator)) {
							assertStopFiles(t, map[string][]byte{filepath.Join(saved, strings.TrimPrefix(path, entry+string(filepath.Separator))): before[path]})
						}
					}
				} else if restoreAccess == nil {
					assertStopFiles(t, map[string][]byte{saved: before[policy]})
				}
				gotTable := string(readFile(t, table))
				if strings.Contains(gotTable, body) || !strings.Contains(gotTable, filepath.Join(filepath.Dir(entry), "beta", "SKILL.md")) {
					t.Fatalf("退出应只撤本技能的索引行：%s", gotTable)
				}
			})
		}
	}
}

func confirmExitOwnership(t *testing.T, a *app.App, plan *app.ExposureConfirm, action app.ExitAction) {
	t.Helper()
	if plan == nil || plan.ID == 0 || plan.Err != nil || plan.Stale || plan.Exit == nil || plan.Exit.Action != action {
		t.Fatalf("未发出可确认的退出预览：%+v", plan)
	}
	if err := a.ConfirmExposurePlan(plan.ID); err != nil {
		t.Fatal(err)
	}
	report := a.Model().ExposureReport
	if report == nil || report.Err != nil || report.Exit == nil || report.Exit.Stage != app.ExitComplete ||
		report.Exit.Disclosure.Action != action {
		t.Fatalf("未完成退出和读回：%+v", report)
	}
}

func assertExitPathMissing(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Errorf("路径应已撤下：%s，%v", path, err)
	}
}

func TestExitEntryOwnershipRetainsLinkAccessError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录访问权限限制")
	}
	for _, action := range []app.ExitAction{app.ExitStopHost, app.ExitRelease} {
		t.Run(string(action), func(t *testing.T) {
			l := testkit.New(t)
			t.Setenv("HOME", l.Home)
			testkit.SourceHosts(t, l, "antigravity", "codex")
			source := filepath.Join(l.Home, "alpha", "agents", "AAA.txt")
			testkit.Write(t, source, "受管 agents 资源\n")
			a, id, entry := installExitSkill(t, l, p.Indexed)
			host := p.Host("")
			if action == app.ExitStopHost {
				host = p.Antigravity
			}
			agents := filepath.Join(entry, "agents")
			link := filepath.Join(agents, "AAA.txt")
			if target, err := os.Readlink(link); err != nil || target != source {
				t.Fatalf("安装未生成受管链接：%s %v", target, err)
			}
			index := filepath.Join(filepath.Dir(entry), "kitmesh-skill-index")
			before := snapshotStopFiles(t, source, link, filepath.Join(agents, "openai.yaml"),
				filepath.Join(entry, "SKILL.md"), filepath.Join(entry, ".kitmesh-managed.json"),
				filepath.Join(entry, "AAA.txt"), filepath.Join(index, "catalog.tsv"),
				filepath.Join(index, ".kitmesh-managed.json"), filepath.Join(l.Home, ".gemini", "GEMINI.md"),
				filepath.Join(support(l), "registry.json"))

			chmodPath(t, agents, 0444)
			t.Cleanup(func() { _ = os.Chmod(agents, 0755) })
			if children, err := os.ReadDir(agents); err != nil || len(children) != 2 || children[0].Name() != "AAA.txt" {
				t.Fatalf("夹具须能列出目录且先遇到链接：%v %v", children, err)
			}
			_, readErr := os.Readlink(link)
			if !os.IsPermission(readErr) {
				t.Fatalf("夹具须让 Readlink 返回权限错误：%v", readErr)
			}
			first := a.PreviewExit("alpha", id, action, host)
			chmodPath(t, agents, 0755)
			assertStopFiles(t, before)
			if target, err := os.Readlink(link); err != nil || target != source {
				t.Errorf("拒绝后受管链接变化：%s %v", target, err)
			}
			if first.ID != 0 || first.Err == nil || first.Exit == nil {
				t.Fatalf("权限不足时预览仍可确认：%+v", first)
			}
			i := slices.IndexFunc(first.Exit.Items, func(item app.ExitItem) bool {
				return item.Status == app.ExitFailed && item.Host == p.Antigravity && item.Path == link
			})
			if i < 0 {
				t.Errorf("退出预览未定位不可读的链接：%v", first.Err)
			} else {
				item := first.Exit.Items[i]
				assertStopAccessIssue(t, &p.Issue{Path: item.Path, Reason: item.Reason, RawErr: item.RawErr}, link)
				if item.RawErr != readErr.Error() {
					t.Errorf("未保留 Readlink 错误原文：得到 %q，预期 %q", item.RawErr, readErr)
				}
			}

			a.RecheckExposure()
			confirmExitOwnership(t, a, a.Model().ExposurePreview, action)
			assertExitPathMissing(t, entry)
			assertStopFiles(t, map[string][]byte{source: before[source]})
		})
	}
}

func TestExitEntryOwnershipRepreviewsBatchStopAfterMovingEntry(t *testing.T) {
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	testkit.SourceHosts(t, l, "antigravity")
	levels := map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed}
	_, alpha, ao := batch1InstallPersonal(t, l, "alpha", levels)
	a, beta, bo := batch1InstallPersonal(t, l, "beta", levels)
	items := []p.Selection{
		batch2Selection(t, a, alpha.ID, ao.Path, p.Antigravity, p.Disabled),
		batch2Selection(t, a, beta.ID, bo.Path, p.Antigravity, p.Disabled),
	}
	root := filepath.Join(l.Home, ".gemini", "config", "skills")
	alphaDir, betaDir := filepath.Join(root, "alpha"), filepath.Join(root, "beta")
	marker := filepath.Join(alphaDir, ".kitmesh-managed.json")
	raw := strings.Replace(string(readFile(t, marker)), `"generatedBodySHA256"`, `"ignored"`, 1)
	testkit.Write(t, marker, raw)
	first := planScopedIndex(t, a, items, 1)
	if first.Impact.Targets[0].Claim.ID != beta.ID || len(first.Impact.Skipped) != 1 {
		t.Fatalf("批量停用应仅跳过缺摘要的入口：%+v", first.Impact)
	}
	skip := first.Impact.Skipped[0]
	if skip.Location != items[0].Location || skip.Path != marker || !strings.Contains(skip.Reason, "入口标记缺少正文摘要") ||
		!strings.HasSuffix(skip.Reason, "移走后重新检查或重新预览，再确认。") {
		t.Errorf("缺摘要未告知可用的批量重选路径：%+v", skip)
	}

	saved := filepath.Join(l.Home, "保留的入口")
	if err := os.Rename(alphaDir, saved); err != nil {
		t.Fatal(err)
	}
	a.CancelPreview()
	if a.Model().ExposurePreview != nil {
		t.Fatal("取消后仍持有旧预览")
	}
	next := planScopedIndex(t, a, items, 2)
	if next.ID == first.ID || len(next.Impact.Skipped) != 0 {
		t.Fatalf("重新预览未纳入两项停用：%+v", next)
	}
	if err := a.ConfirmExposurePlan(next.ID); err != nil {
		t.Fatal(err)
	}
	if report := a.Model().ExposureReport; report == nil || report.Err != nil || len(report.Outcomes) != 2 {
		t.Fatalf("重新确认未完成两项停用：%+v", report)
	}
	for _, item := range items {
		exposureClaim(t, a, item, p.Disabled)
	}
	assertExitPathMissing(t, alphaDir)
	assertExitPathMissing(t, betaDir)
	assertStopFiles(t, map[string][]byte{filepath.Join(saved, filepath.Base(marker)): []byte(raw)})
}

func TestExitEntryOwnershipRendersMixedLineEndings(t *testing.T) {
	for _, test := range []struct {
		name, source, header, newline, body string
	}{
		{"CRLF 后接 LF", "---\r\nname: alpha\ndescription: hello\ndisable-model-invocation: true\r\n---\r\nbody\n",
			"---\r\nname: alpha\ndescription: hello\n", "\r\n", "---\r\nbody\n"},
		{"LF 后接 CRLF", "---\nname: alpha\r\ndescription: hello: world\r\ndisable-model-invocation: true\r\n---\r\nbody\r\n",
			"---\nname: alpha\r\ndescription: 'hello: world'\r\n", "\n", "---\r\nbody\r\n"},
		{"纯 LF", "---\nname: alpha\ndescription: hello: world\ndisable-model-invocation: true\n---\nbody\n",
			"---\nname: alpha\ndescription: 'hello: world'\n", "\n", "---\nbody\n"},
		{"纯 CRLF", "---\r\nname: alpha\r\ndescription: hello: world\r\ndisable-model-invocation: true\r\n---\r\nbody\r\n",
			"---\r\nname: alpha\r\ndescription: 'hello: world'\r\n", "\r\n", "---\r\nbody\r\n"},
	} {
		for _, action := range []app.ExitAction{app.ExitStopHost, app.ExitRelease} {
			for _, level := range []p.ExposureLevel{p.Direct, p.Indexed} {
				t.Run(test.name+"/"+string(action)+"/"+string(level), func(t *testing.T) {
					l := testkit.New(t)
					t.Setenv("HOME", l.Home)
					testkit.SourceHosts(t, l, "antigravity", "codex")
					a, id, entry := installExitSkillText(t, l, level, test.source)
					want := test.header
					if level != p.Direct {
						want += "disable-model-invocation: true" + test.newline
					}
					want += test.body
					if got := string(readFile(t, filepath.Join(entry, "SKILL.md"))); got != want {
						t.Errorf("入口正文得到 %q，预期 %q", got, want)
					}
					host := p.Host("")
					if action == app.ExitStopHost {
						host = p.Antigravity
					}
					policy := filepath.Join(entry, "agents", "openai.yaml")
					if level == p.Direct {
						const content = "policy:\n  allow_implicit_invocation: false\n"
						testkit.Write(t, policy, content)
						plan := a.PreviewExit("alpha", id, action, host)
						if plan.ID != 0 || plan.Err == nil || !strings.Contains(plan.Err.Error(), policy+"：常驻入口不应包含此文件") {
							t.Errorf("常驻策略未阻断退出：ID=%d，错误=%v", plan.ID, plan.Err)
						}
						assertStopFiles(t, map[string][]byte{policy: []byte(content)})
						return
					}
					confirmExitOwnership(t, a, a.PreviewExit("alpha", id, action, host), action)
					assertExitPathMissing(t, entry)
				})
			}
		}
	}
}

func TestExitEntryOwnershipPreflightsRemovalPermissions(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录写入权限限制")
	}
	for _, action := range []app.ExitAction{app.ExitStopHost, app.ExitRelease} {
		for _, where := range []string{"入口", "agents", "父目录", "入口缺失且父目录只读"} {
			t.Run(string(action)+"/"+where, func(t *testing.T) {
				l := testkit.New(t)
				t.Setenv("HOME", l.Home)
				testkit.SourceHosts(t, l, "antigravity", "codex")
				a, id, entry := installExitSkill(t, l, p.Indexed)
				host := p.Host("")
				if action == app.ExitStopHost {
					host = p.Antigravity
				}
				parent, agents := filepath.Dir(entry), filepath.Join(entry, "agents")
				blocked, mode := entry, os.FileMode(0500)
				switch where {
				case "agents":
					blocked, mode = agents, 0555
				case "父目录", "入口缺失且父目录只读":
					blocked, mode = parent, 0555
				}
				missing := where == "入口缺失且父目录只读"
				if missing {
					if err := os.Rename(entry, filepath.Join(l.Home, "移出的入口")); err != nil {
						t.Fatal(err)
					}
				}
				chmodPath(t, blocked, mode)
				t.Cleanup(func() { _ = os.Chmod(blocked, 0755) })
				first := a.PreviewExit("alpha", id, action, host)
				if first.ID == 0 || first.Err != nil {
					t.Fatalf("权限检查不应改变只读预览：%+v", first)
				}
				if missing {
					confirmExitOwnership(t, a, first, action)
					return
				}
				codex := filepath.Join(l.Home, ".codex", "skills", "alpha")
				before := snapshotStopFiles(t, filepath.Join(entry, "SKILL.md"), filepath.Join(entry, "AAA.txt"),
					filepath.Join(entry, ".kitmesh-managed.json"), filepath.Join(agents, "openai.yaml"),
					filepath.Join(codex, "SKILL.md"), filepath.Join(codex, ".kitmesh-managed.json"), filepath.Join(codex, "AAA.txt"),
					filepath.Join(parent, "kitmesh-skill-index", "catalog.tsv"), filepath.Join(l.Home, ".gemini", "GEMINI.md"),
					filepath.Join(support(l), "registry.json"))
				err := a.ConfirmExposurePlan(first.ID)
				report := a.Model().ExposureReport
				if err == nil || report == nil || report.Exit == nil || report.Exit.Stage != app.ExitWithdraw ||
					!slices.ContainsFunc(report.Exit.Items, func(item app.ExitItem) bool {
						return item.Status == app.ExitFailed && item.FailedPath == blocked && strings.Contains(item.RawErr, "permission denied")
					}) {
					t.Errorf("未报告实际只读目录 %s：%v %+v", blocked, err, report)
				}
				assertStopFiles(t, before)
				chmodPath(t, blocked, 0755)
				a.RecheckExposure()
				if m := a.Model(); m.ExposurePreview != nil || !m.ExposureReport.Rechecked {
					t.Fatalf("失败后重查应只刷新报告：%+v", m.ExposurePreview)
				}
				assertStopFiles(t, before)
				next := a.PreviewExit("alpha", id, action, host)
				if next.ID == first.ID {
					t.Fatal("重新选择应使用新确认")
				}
				confirmExitOwnership(t, a, next, action)
				assertExitPathMissing(t, entry)
			})
		}
	}
}

func TestExitEntryOwnershipResumesOnDiskRemainders(t *testing.T) {
	for _, action := range []app.ExitAction{app.ExitStopHost, app.ExitRelease} {
		for _, test := range []struct {
			level   p.ExposureLevel
			count   int
			foreign bool
		}{
			{level: p.Indexed, count: 2},
			{level: p.Indexed, count: 3},
			{level: p.Indexed, count: 4},
			{level: p.Indexed, count: 5},
			{level: p.ManualOnly, count: 5},
			{level: p.Direct, count: 3},
			{level: p.Indexed, count: 5, foreign: true},
		} {
			t.Run(fmt.Sprintf("%s/%s/%d/外来文件=%v", action, test.level, test.count, test.foreign), func(t *testing.T) {
				l := testkit.New(t)
				t.Setenv("HOME", l.Home)
				testkit.SourceHosts(t, l, "antigravity", "codex")
				batch1InstallPersonal(t, l, "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
				a, id, entry := installExitSkill(t, l, test.level)
				host := p.Host("")
				if action == app.ExitStopHost {
					host = p.Antigravity
				}
				first := a.PreviewExit("alpha", id, action, host)
				if first.ID == 0 || first.Err != nil {
					t.Fatalf("初次预览失败：%+v", first)
				}
				marker := filepath.Join(entry, ".kitmesh-managed.json")
				body := filepath.Join(entry, "SKILL.md")
				removed := []string{filepath.Join(entry, "AAA.txt")}
				if test.level != p.Direct {
					removed = append(removed, filepath.Join(entry, "agents", "openai.yaml"), filepath.Join(entry, "agents"))
				}
				removed = append(removed, body, marker)
				for _, path := range removed[:test.count] {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				}
				if test.foreign {
					testkit.Write(t, filepath.Join(entry, "foreign.txt"), "外来文件\n")
				}
				before := snapshotStopFiles(t, filepath.Join(support(l), "registry.json"))
				if err := a.ConfirmExposurePlan(first.ID); err == nil {
					t.Fatal("入口变化后旧确认仍可执行")
				}
				a.RecheckExposure()
				assertStopFiles(t, before)
				next := a.Model().ExposurePreview
				if test.foreign {
					if next == nil || next.ID != 0 || next.Err == nil ||
						!strings.Contains(next.Err.Error(), marker+"：无法核实该入口的宿主、原件或所有权") {
						t.Fatalf("含外来文件的无标记目录应拒绝撤回：%+v", next)
					}
					assertStopFiles(t, map[string][]byte{filepath.Join(entry, "foreign.txt"): []byte("外来文件\n")})
					return
				}
				if test.count == len(removed) && (next == nil || !slices.ContainsFunc(next.Impact.Targets, func(target p.InstallTarget) bool {
					return target.Path == entry && slices.Equal(target.Work.EntryFiles, []string{entry})
				})) {
					t.Fatalf("空目录重查应明确披露仅撤目录：%+v", next)
				}
				confirmExitOwnership(t, a, next, action)
				assertExitPathMissing(t, entry)
				if got := projection.New(l, "").InspectIndex(p.Antigravity, p.StaticIndex); got.State != p.IndexHealthy || got.Rows != (p.Count{Known: true, Value: 1}) {
					t.Fatalf("继续撤回后索引应只保留其他技能且健康：%+v", got)
				}
			})
		}
	}
}

func TestExitEntryOwnershipLegacyMixedBody(t *testing.T) {
	const source = "---\r\nname: alpha\ndescription: hello\ndisable-model-invocation: true\r\n---\r\nbody\n"
	for _, level := range []p.ExposureLevel{p.Direct, p.Indexed} {
		for _, action := range []string{"停用", "解除", "改档"} {
			t.Run(string(level)+"/"+action, func(t *testing.T) {
				l := testkit.New(t)
				t.Setenv("HOME", l.Home)
				testkit.SourceHosts(t, l, "antigravity", "codex")
				a, id, entry := installExitSkillText(t, l, level, source)
				legacy := source
				if level == p.Indexed {
					legacy = strings.Replace(source, "\r\n---\r\nbody", "\r\ndisable-model-invocation: true\r\n---\r\nbody", 1)
				}
				marker, body := filepath.Join(entry, ".kitmesh-managed.json"), filepath.Join(entry, "SKILL.md")
				oldHash := fmt.Sprintf("%x", sha256.Sum256(readFile(t, body)))
				newHash := fmt.Sprintf("%x", sha256.Sum256([]byte(legacy)))
				testkit.Write(t, marker, strings.Replace(string(readFile(t, marker)), oldHash, newHash, 1))
				testkit.Write(t, body, legacy)
				switch action {
				case "停用":
					confirmExitOwnership(t, a, a.PreviewExit("alpha", id, app.ExitStopHost, p.Antigravity), app.ExitStopHost)
					assertExitPathMissing(t, entry)
				case "解除":
					confirmExitOwnership(t, a, a.PreviewExit("alpha", id, app.ExitRelease, ""), app.ExitRelease)
					assertExitPathMissing(t, entry)
				case "改档":
					next := p.ManualOnly
					if level == p.Indexed {
						next = p.Direct
					}
					item := batch2Selection(t, a, id, p.CanonicalPath(filepath.Join(l.Home, "alpha")), p.Antigravity, next)
					plan := planScopedIndex(t, a, []p.Selection{item}, 1)
					if err := a.ConfirmExposurePlan(plan.ID); err != nil {
						t.Fatal(err)
					}
					exposureClaim(t, a, item, next)
					if got := strings.Count(string(readFile(t, body)), "disable-model-invocation: true"); (next == p.Direct && got != 0) ||
						(next != p.Direct && got != 1) {
						t.Fatalf("旧入口改档后应采用当前生成规则：%s", readFile(t, body))
					}
				}
			})
		}
	}
}

func TestExitEntryOwnershipBatchKeepsReadOnlyTarget(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录写入权限限制")
	}
	l := testkit.New(t)
	t.Setenv("HOME", l.Home)
	testkit.SourceHosts(t, l, "antigravity")
	levels := map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed}
	_, alpha, ao := batch1InstallPersonal(t, l, "alpha", levels)
	a, beta, bo := batch1InstallPersonal(t, l, "beta", levels)
	items := []p.Selection{
		batch2Selection(t, a, alpha.ID, ao.Path, p.Antigravity, p.Disabled),
		batch2Selection(t, a, beta.ID, bo.Path, p.Antigravity, p.Disabled),
	}
	plan := planScopedIndex(t, a, items, 2)
	root := filepath.Join(l.Home, ".gemini", "config", "skills")
	alphaDir, betaDir := filepath.Join(root, "alpha"), filepath.Join(root, "beta")
	index := filepath.Join(root, "kitmesh-skill-index")
	before := snapshotStopFiles(t,
		filepath.Join(alphaDir, "SKILL.md"), filepath.Join(alphaDir, "agents", "openai.yaml"), filepath.Join(alphaDir, ".kitmesh-managed.json"),
		filepath.Join(betaDir, "SKILL.md"), filepath.Join(betaDir, "agents", "openai.yaml"), filepath.Join(betaDir, ".kitmesh-managed.json"),
		filepath.Join(index, "SKILL.md"), filepath.Join(index, "catalog.tsv"), filepath.Join(index, ".kitmesh-managed.json"),
		filepath.Join(l.Home, ".gemini", "GEMINI.md"), filepath.Join(support(l), "registry.json"))
	chmodPath(t, alphaDir, 0500)
	t.Cleanup(func() { _ = os.Chmod(alphaDir, 0755) })
	err := a.ConfirmExposurePlan(plan.ID)
	if err == nil || !strings.Contains(err.Error(), alphaDir) || !strings.Contains(err.Error(), "permission denied") {
		t.Fatalf("批量停用应列出被阻断的目录：%v", err)
	}
	assertStopFiles(t, before)
	exposureClaim(t, a, items[0], p.Indexed)
	exposureClaim(t, a, items[1], p.Indexed)
	if !strings.Contains(err.Error(), betaDir+"　待撤内容与确认时不同：同批其他技能未停用，或磁盘内容已变化。请重新预览后确认。") {
		t.Fatalf("批尾原定撤独占指引，应在仍有消费者时拒绝执行：%v", err)
	}
}

func TestExitEntryOwnershipReconcilePreflightsResidualEntry(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录写入权限限制")
	}
	l, a, sk, original, table := indexModeFixture(t, p.StaticIndex, p.Codex, p.Indexed)
	t.Setenv("HOME", l.Home)
	entry := filepath.Join(l.Home, ".codex", "skills", "one")
	saved := filepath.Join(l.Home, "移出的入口")
	oldTable := readFile(t, table)
	if err := os.Rename(entry, saved); err != nil {
		t.Fatal(err)
	}
	confirmExitOwnership(t, a, a.PreviewExit("one", sk.ID, app.ExitStopHost, p.Codex), app.ExitStopHost)
	if err := os.Rename(saved, entry); err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, table, string(oldTable))
	a.Rescan()
	item := batch2Selection(t, a, sk.ID, original.Path, p.Codex, p.Disabled)
	records := a.Model().Records
	projector := projection.New(l, "")
	impact, err := projector.PreviewExposure(p.SelectionSet{Operation: p.PersonalLevel, Items: []p.Selection{item}}, a.Model().Catalog, records)
	if err != nil || len(impact.Targets) != 1 {
		t.Fatalf("已停用槽的残留入口未披露：%+v %v", impact, err)
	}
	before := snapshotStopFiles(t, table, filepath.Join(entry, "SKILL.md"), filepath.Join(entry, ".kitmesh-managed.json"),
		filepath.Join(entry, "agents", "openai.yaml"), filepath.Join(support(l), "registry.json"))
	chmodPath(t, entry, 0500)
	t.Cleanup(func() { _ = os.Chmod(entry, 0755) })
	results := projector.Reconcile(impact, records)
	if len(results) != 1 || results[0].Entry != p.VerificationFailed || !slices.ContainsFunc(results[0].Issues, func(issue p.Issue) bool {
		return issue.Path == entry && strings.Contains(issue.RawErr, "permission denied")
	}) {
		t.Errorf("调和未披露只读残留目录：%+v", results)
	}
	assertStopFiles(t, before)
	chmodPath(t, entry, 0755)
	results = projector.Reconcile(impact, records)
	if len(results) != 1 || results[0].Entry != p.Verified {
		t.Fatalf("恢复权限后未能调和残留入口：%+v", results)
	}
	assertExitPathMissing(t, entry)
}
