package projection_test

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func inspectClaude(t *testing.T, f *fixture, mode p.IndexMode) p.IndexHealth {
	t.Helper()
	before := snapshot(t, f.locations.Home)
	h := f.projector.InspectIndex(p.Claude, mode)
	if !maps.Equal(before, snapshot(t, f.locations.Home)) {
		t.Fatal("检查改动了文件或链接")
	}
	return h
}

func estimate(text string) p.Count {
	return p.Count{Value: (utf8.RuneCountInString(text) + 3) / 4, Known: true}
}

func TestS13DiskBudgets(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, "", "claude")
	index := filepath.Join(l.Home, ".claude", "skills", "kitmesh-skill-index")
	levels := map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}
	var dirs []string
	for i := range 50 {
		dirs = append(dirs, fmt.Sprintf("s%02d", i))
	}
	f.installIndexed(levels, dirs...)
	for _, count := range []int{50, 51} {
		if count == 51 {
			f.installIndexed(levels, "s50")
		}
		h := inspectClaude(t, f, p.StaticIndex)
		healthy(t, h, p.StaticIndex, count)
		head, body, _ := strings.Cut(read(t, filepath.Join(index, "SKILL.md")), "\n---\n")
		_, desc, _ := strings.Cut(head, "description: ")
		table := read(t, filepath.Join(index, "catalog.tsv"))
		if h.FirstTurn != estimate("kitmesh-skill-index "+desc) || h.OnDemand != estimate(body+table) || h.SuggestCLI != (count > 50) {
			t.Errorf("%d 条应按正文和表估算 %v，读回 %+v", count, estimate(body+table), h)
		}
	}
	h := inspectClaude(t, f, p.CLIIndex)
	if h.State != p.IndexMismatch || h.Selected != p.CLIIndex || h.Actual != p.StaticIndex || h.SuggestCLI || h.Command != p.VerificationFailed || !h.OnDemand.Known {
		t.Errorf("模式不符时应保留盘面估算，停用建议：%+v", h)
	}
}

func TestS15IndependentIndexFields(t *testing.T) {
	l := testkit.New(t)
	helper := testkit.SkillSearch(t, filepath.Join(l.Home, "app"))
	f := newFixture(t, l, helper, "claude")
	root := filepath.Join(l.Home, ".claude", "skills")
	index := filepath.Join(root, "kitmesh-skill-index")
	entry := filepath.Join(index, "SKILL.md")
	link := filepath.Join(index, "search")
	f.installIndexed(map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}, "a", "ab", "abc", "abcd", "abcde", "abcdef")
	healthy(t, f.projector.SyncIndex(p.Claude, withMode(f.records, p.Claude, p.CLIIndex)), p.CLIIndex, 6)
	original := read(t, entry)
	_, body, _ := strings.Cut(original, "\n---\n")
	for _, name := range []string{"ab", "abc", "abcd", "abcde", "abcdef"} {
		body += filepath.Join(root, name, "SKILL.md") + "\n"
	}
	ready := inspectClaude(t, f, p.CLIIndex)
	if ready.OnDemand != estimate(body) {
		t.Errorf("正文和最长五行应为 %v，读回 %+v", estimate(body), ready)
	}
	check := func(reason string, rows, cost p.Count) {
		t.Helper()
		h := inspectClaude(t, f, p.CLIIndex)
		if h.State != p.IndexFailed || h.Command != p.VerificationFailed || h.Actual != p.CLIIndex || h.FirstTurn != ready.FirstTurn || h.Rows != rows || h.OnDemand != cost || len(h.Issues) == 0 {
			t.Errorf("%s：%+v", reason, h)
		}
	}
	if err := os.Chmod(helper, 0644); err != nil {
		t.Fatal(err)
	}
	check("工具不可执行", ready.Rows, ready.OnDemand)
	if err := os.Chmod(helper, 0755); err != nil {
		t.Fatal(err)
	}
	remove(t, link)
	check("缺链接", ready.Rows, p.Count{})
	symlink(t, filepath.Join(l.Home, "other"), link)
	check("错指", ready.Rows, ready.OnDemand)
	remove(t, link)
	symlink(t, helper, link)
	testkit.Write(t, entry, original+"改动")
	check("仅正文改动", ready.Rows, p.Count{})
	testkit.Write(t, entry, original)
	data := filepath.Join(index, "index.json")
	testkit.Write(t, data, "[")
	check("坏表", p.Count{}, p.Count{})
	remove(t, data)
	check("缺表", p.Count{}, p.Count{})
}

func TestInspectIndexProtectedMatchesCheckOwned(t *testing.T) {
	t.Run("静态表未知行标Protected并带TablePath", func(t *testing.T) {
		l := testkit.New(t)
		f := newFixture(t, l, "", "codex")
		f.installIndexed(map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}, "alpha")
		index := filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index")
		table := filepath.Join(index, "catalog.tsv")

		// 静态索引目录中 search 被普通文件占用 -> Protected=true, State=failed, Issues 非空, TablePath 非空
		searchFile := filepath.Join(index, "search")
		testkit.Write(t, searchFile, "foreign")
		if h := f.projector.InspectIndex(p.Codex, p.StaticIndex); !h.Protected || h.State != p.IndexFailed || len(h.Issues) == 0 || h.TablePath != table {
			t.Fatalf("静态索引 search 被普通文件占用应标 Protected+Failed 且保留原因：%+v", h)
		}
		remove(t, searchFile)

		// 静态表未知行 -> Protected=true 且带 TablePath
		testkit.Write(t, table, read(t, table)+"rogue\tunknown\t/tmp/foreign/rogue/SKILL.md\n")
		h := f.projector.InspectIndex(p.Codex, p.StaticIndex)
		if !h.Protected || h.TablePath != table || h.State != p.IndexFailed {
			t.Fatalf("静态表含未知行应标 Protected 且带 TablePath：%+v", h)
		}

		// 归属标记不符 -> Protected=true 且保留预期 TablePath
		marker := filepath.Join(index, ".kitmesh-managed.json")
		testkit.Write(t, marker, `{"schemaVersion":1,"kind":"other"}`)
		if h := f.projector.InspectIndex(p.Codex, p.StaticIndex); !h.Protected || h.TablePath != table {
			t.Fatalf("归属标记异常应标 Protected 且带 TablePath：%+v", h)
		}

		// 整个索引目录被普通文件占用 -> Protected=true 且保留预期 TablePath
		if err := os.RemoveAll(index); err != nil {
			t.Fatal(err)
		}
		testkit.Write(t, index, "foreign-dir-file")
		if h := f.projector.InspectIndex(p.Codex, p.StaticIndex); !h.Protected || h.TablePath != table {
			t.Fatalf("索引目录被普通文件占用应标 Protected 且带 TablePath：%+v", h)
		}
	})

	t.Run("CLI表未知行与占位标Protected且缺链接可修复", func(t *testing.T) {
		l := testkit.New(t)
		helper := testkit.SkillSearch(t, filepath.Join(l.Home, "app"))
		f := newFixture(t, l, helper, "claude")
		f.installIndexed(map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}, "alpha")
		healthy(t, f.projector.SyncIndex(p.Claude, withMode(f.records, p.Claude, p.CLIIndex)), p.CLIIndex, 1)

		index := filepath.Join(l.Home, ".claude", "skills", "kitmesh-skill-index")
		table := filepath.Join(index, "index.json")
		link := filepath.Join(index, "search")
		entry := filepath.Join(index, "SKILL.md")
		marker := filepath.Join(index, ".kitmesh-managed.json")

		// 对照：缺少 search 链接可修复，Protected 必须为 false
		remove(t, link)
		if h := inspectClaude(t, f, p.CLIIndex); h.Protected || h.State != p.IndexFailed {
			t.Fatalf("仅缺少 search 链接应可修复（Protected=false）：%+v", h)
		}
		// search 被普通文件占用 -> Protected=true
		testkit.Write(t, link, "foreign")
		if h := inspectClaude(t, f, p.CLIIndex); !h.Protected {
			t.Fatalf("search 被普通文件占用应标 Protected=true：%+v", h)
		}
		remove(t, link)
		symlink(t, helper, link)

		// CLI 表含未知行 -> Protected=true 且带 TablePath
		origTable := read(t, table)
		testkit.Write(t, table, strings.TrimSuffix(origTable, "]")+`,{"name":"rogue","description":"x","skill_md_path":"/tmp/foreign/rogue/SKILL.md"}]`)
		if h := inspectClaude(t, f, p.CLIIndex); !h.Protected || h.TablePath != table {
			t.Fatalf("CLI 表含未知行应标 Protected 且带 TablePath：%+v", h)
		}
		// 坏表无法解码 -> Protected=true 且带 TablePath
		testkit.Write(t, table, "{bad")
		if h := inspectClaude(t, f, p.CLIIndex); !h.Protected || h.TablePath != table {
			t.Fatalf("无法解码的数据表应标 Protected 且带 TablePath：%+v", h)
		}
		testkit.Write(t, table, origTable)

		// 正文被改 -> Protected=true
		origEntry := read(t, entry)
		testkit.Write(t, entry, origEntry+"改")
		if h := inspectClaude(t, f, p.CLIIndex); !h.Protected {
			t.Fatalf("正文被改应标 Protected=true：%+v", h)
		}
		testkit.Write(t, entry, origEntry)

		// 归属标记不符 -> Protected=true
		origMarker := read(t, marker)
		testkit.Write(t, marker, `{"schemaVersion":1,"kind":"other"}`)
		if h := inspectClaude(t, f, p.CLIIndex); !h.Protected {
			t.Fatalf("归属标记不符应标 Protected=true：%+v", h)
		}
		testkit.Write(t, marker, origMarker)

		// 对照：整个索引目录缺失可修复，Protected=false
		if err := os.RemoveAll(index); err != nil {
			t.Fatal(err)
		}
		if h := inspectClaude(t, f, p.CLIIndex); h.Protected || h.State != p.IndexUnavailable {
			t.Fatalf("缺失索引目录应可修复（Protected=false）：%+v", h)
		}
	})
}
