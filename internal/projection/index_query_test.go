package projection_test

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func claudeIndex(f *fixture) string {
	return filepath.Join(f.locations.Home, ".claude", "skills", "kitmesh-skill-index")
}

func commitCLI(f *fixture, count int) string {
	f.t.Helper()
	f.commit(registry.SetIndexMode(p.Claude, p.CLIIndex))
	healthy(f.t, f.projector.SyncIndex(p.Claude, f.records), p.CLIIndex, count)
	return claudeIndex(f)
}

func queryResult(t *testing.T, r p.IndexQueryResult, want p.Verification, path string, reason string) {
	t.Helper()
	if r.Outcome != want || r.Issue.Path != path || !strings.Contains(r.Issue.Reason, reason) ||
		(want != p.Verified && (r.Next == "" || r.Issue.Reason == "" || !filepath.IsAbs(r.Issue.Path))) {
		t.Fatalf("查询结果 %+v，预期 %q、位置 %q、原因含 %q", r, want, path, reason)
	}
}

func TestIndexQueryRealChineseTopFive(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, testkit.SkillSearch(t, filepath.Join(l.Home, "app")), "claude", "codex")
	var items []p.Registration
	for i := range 7 {
		items = append(items, f.local(fmt.Sprintf("src/match-%d", i),
			"---\nname: 中文查询\ndescription: 合成描述\n---\n# 原件正文\n",
			map[p.Host]p.ExposureLevel{p.Claude: p.Indexed, p.Codex: p.Indexed}))
	}
	for _, r := range f.finish(f.preview(items...), items...) {
		verified(t, r)
	}
	index := commitCLI(f, 7)
	first := filepath.Join(filepath.Dir(index), "match-0", "SKILL.md")
	out, code := search(t, index, "中文查询")
	var want strings.Builder
	for i := range 5 {
		path := filepath.Join(filepath.Dir(index), fmt.Sprintf("match-%d", i), "SKILL.md")
		fmt.Fprintln(&want, path)
		equal(t, path, "---\nname: 中文查询\ndescription: 合成描述\ndisable-model-invocation: true\n---\n# 原件正文\n")
	}
	if code != 0 || out != want.String() {
		t.Fatalf("实际 ./search 输出 %q，退出码 %d", out, code)
	}
	other := filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index")
	otherBefore, before := snapshot(t, other), snapshot(t, index)
	registryBefore := read(t, registryPath(l))

	queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Claude), p.Verified, "", "")
	if !maps.Equal(before, snapshot(t, index)) || !maps.Equal(otherBefore, snapshot(t, other)) {
		t.Fatal("查询改写了索引")
	}
	equal(t, registryPath(l), registryBefore)

	second := filepath.Join(filepath.Dir(index), "match-1", "SKILL.md")
	secondBody := read(t, second)
	testkit.Write(t, second, "替换第二条命中的正文\n")
	queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Claude), p.IndexQueryMismatch, second, "正文")
	testkit.Write(t, second, secondBody)

	// 投影和标记保持原样，原件变化仍能证明正文已过期。
	source := filepath.Join(string(items[0].Original.Path), "SKILL.md")
	testkit.Write(t, source, strings.Replace(read(t, source), "# 原件正文", "# 新正文", 1))
	queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Claude), p.IndexQueryMismatch, first, "正文")
}

func TestS14CLIIndexShrinksAndReopens(t *testing.T) {
	l := testkit.New(t)
	helper := testkit.SkillSearch(t, filepath.Join(l.Home, "app"))
	f := newFixture(t, l, helper, "claude")
	const total = 100
	var dirs []string
	for i := range total {
		dirs = append(dirs, fmt.Sprintf("sample-%03d", i))
	}
	levels := map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}
	ids := f.installIndexed(levels, dirs...)
	index := commitCLI(f, total)
	assertSearch := func(names ...string) {
		t.Helper()
		var want strings.Builder
		for _, name := range names {
			fmt.Fprintln(&want, filepath.Join(filepath.Dir(index), name, "SKILL.md"))
		}
		if out, code := search(t, index, "sample-"); code != 0 || out != want.String() {
			t.Fatalf("./search sample- 返回 %q，退出码 %d，预期 %q", out, code, want.String())
		}
	}
	assertSearch(dirs[:5]...)

	var moveToDirect []p.Claim
	for _, id := range ids {
		moveToDirect = append(moveToDirect, p.Claim{ID: id, Host: p.Claude, Level: p.Direct})
	}
	f.commit(registry.SetExposure(moveToDirect[:50]))
	healthy(t, f.projector.SyncIndex(p.Claude, f.records), p.CLIIndex, 50)
	assertSearch(dirs[50:55]...)

	f.commit(registry.SetExposure(moveToDirect[50:]))
	if h := f.projector.SyncIndex(p.Claude, f.records); h.State != p.IndexNotGenerated || h.Rows != (p.Count{Known: true}) || len(h.Issues) != 0 {
		t.Fatalf("零条按需应撤回索引：%+v", h)
	}
	absent(t, index)
	queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Claude), p.NotApplicable, index, "零条")

	f = newFixture(t, l, helper, "claude")
	f.installIndexed(levels, "sample-reopened")
	healthy(t, f.projector.InspectIndex(p.Claude, p.CLIIndex), p.CLIIndex, 1)
	assertSearch("sample-reopened")
}

func TestIndexQuerySelectsUsableName(t *testing.T) {
	l := testkit.New(t)
	f := newFixture(t, l, testkit.SkillSearch(t, filepath.Join(l.Home, "app")), "claude")
	f.installIndexed(map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}, "alpha", "beta", "gamma")
	index := commitCLI(f, 3)
	data := filepath.Join(index, "index.json")
	body := read(t, data)
	dirty := strings.ReplaceAll(body, `"name":"alpha"`, `"name":" "`)
	dirty = strings.ReplaceAll(dirty, `"name":"beta"`, `"name":"\u200bgamma "`)
	testkit.Write(t, data, dirty)
	queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Claude), p.Verified, "", "")
	testkit.Write(t, data, strings.ReplaceAll(dirty, `"name":"gamma"`, `"name":""`))
	root := filepath.Dir(index)
	want := filepath.Join(root, "beta", "SKILL.md") + "\n" + filepath.Join(root, "gamma", "SKILL.md") + "\n"
	if out, code := search(t, index, "gamma"); code != 0 || out != want {
		t.Fatalf("裁剪名称仍可手动查到，实际 %q，退出码 %d", out, code)
	}
	r := f.projector.VerifyIndexQuery(t.Context(), p.Claude)
	queryResult(t, r, p.Unchecked, data, "本次无法自动核对")
	if !strings.Contains(r.Next, "手动查询") {
		t.Fatalf("应提示手动查询：%+v", r)
	}
	testkit.Write(t, data, "{坏")
	if _, code := search(t, index, "gamma"); code != 1 {
		t.Fatalf("真实查询应拒绝坏 JSON，退出码 %d", code)
	}
	queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Claude), p.Unchecked, data, "无效")
}

func TestIndexQueryExecutionGuards(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("用 POSIX 进程替身验证零执行")
	}
	for _, name := range []string{"缺入口", "错指", "普通文件", "应用工具是外链", "应用工具不可执行", "应用工具缺失", "外来索引", "模式不符", "缺索引", "登记损坏"} {
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			helper := filepath.Join(l.Home, "app", "skill-search")
			marker := filepath.Join(l.Home, "launched")
			testkit.Script(t, helper, fmt.Sprintf("printf ran > '%s'", marker))
			f := newFixture(t, l, helper, "claude")
			f.installIndexed(map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}, "alpha")
			f.commit(registry.SetIndexMode(p.Claude, p.CLIIndex))
			index := claudeIndex(f)
			if name != "模式不符" {
				healthy(t, f.projector.SyncIndex(p.Claude, f.records), p.CLIIndex, 1)
			}

			link := filepath.Join(index, "search")
			path := link
			switch name {
			case "缺入口":
				remove(t, link)
			case "错指":
				remove(t, link)
				foreign := filepath.Join(l.Home, "foreign")
				testkit.Script(t, foreign, fmt.Sprintf("printf foreign > '%s'", marker))
				symlink(t, foreign, link)
			case "普通文件":
				remove(t, link)
				testkit.Script(t, link, fmt.Sprintf("printf foreign > '%s'", marker))
			case "应用工具是外链":
				foreign := filepath.Join(l.Home, "foreign")
				if err := os.Rename(helper, foreign); err != nil {
					t.Fatal(err)
				}
				symlink(t, foreign, helper)
				path = helper
			case "应用工具不可执行":
				if err := os.Chmod(helper, 0o644); err != nil {
					t.Fatal(err)
				}
				path = helper
			case "应用工具缺失":
				remove(t, helper)
				path = helper
			case "外来索引":
				path = filepath.Join(index, ".kitmesh-managed.json")
				testkit.Write(t, path, `{"kind":"other"}`)
			case "模式不符":
				path = filepath.Join(index, "catalog.tsv")
			case "缺索引":
				if err := os.RemoveAll(index); err != nil {
					t.Fatal(err)
				}
				path = index
			case "登记损坏":
				path = registryPath(l)
				testkit.Write(t, path, "{坏")
			}
			r := f.projector.VerifyIndexQuery(t.Context(), p.Claude)
			queryResult(t, r, p.Unchecked, path, "")
			if path == helper && !strings.Contains(r.Next, "重新安装 KitMesh") {
				t.Fatalf("查询工具问题应提示重新安装：%+v", r)
			}
			if name == "应用工具缺失" {
				_, err := os.Lstat(helper)
				if !os.IsNotExist(err) || r.Issue.RawErr != err.Error() {
					t.Fatalf("系统原文为 %q，期望 %v", r.Issue.RawErr, err)
				}
			}
			absent(t, marker)
		})
	}
}

func TestIndexQueryStaticZeroAndBackgroundPaths(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("用 POSIX 进程替身验证零执行")
	}
	l := testkit.New(t)
	helper := filepath.Join(l.Home, "app", "skill-search")
	marker := filepath.Join(l.Home, "launched")
	testkit.Script(t, helper, fmt.Sprintf("printf ran > '%s'", marker))
	f := newFixture(t, l, helper, "claude")
	ids := f.installIndexed(map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}, "alpha")
	index := claudeIndex(f)
	queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Claude), p.NotApplicable, index, "静态")
	commitCLI(f, 1)
	healthy(t, f.projector.InspectIndex(p.Claude, p.CLIIndex), p.CLIIndex, 1)
	impact, err := f.projector.PreviewExposure(p.SelectionSet{
		Scope: p.SurfaceScope{Host: p.Claude}, Operation: p.RepairIndex,
	}, f.catalog(), f.records)
	if err != nil {
		t.Fatal(err)
	}
	f.projector.Reconcile(impact, f.records)
	healthy(t, f.projector.InspectIndex(p.Claude, p.CLIIndex), p.CLIIndex, 1)
	absent(t, marker)

	f.commit(registry.SetExposure([]p.Claim{{ID: ids[0], Host: p.Claude, Level: p.Direct}}))
	queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Claude), p.Unchecked, index, "残留")
	if h := f.projector.SyncIndex(p.Claude, f.records); h.State != p.IndexNotGenerated {
		t.Fatalf("应撤下索引：%+v", h)
	}
	queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Claude), p.NotApplicable, index, "零条")
	absent(t, index, marker)
}

func TestIndexQueryProcessFailures(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("用 POSIX 进程替身验证查询故障")
	}
	l := testkit.New(t)
	helper := filepath.Join(l.Home, "app", "skill-search")
	testkit.Script(t, helper, "exit 0")
	f := newFixture(t, l, helper, "claude")
	f.installIndexed(map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}, "alpha", "beta")
	index := commitCLI(f, 2)
	alpha := filepath.Join(filepath.Dir(index), "alpha", "SKILL.md")
	beta := filepath.Join(filepath.Dir(index), "beta", "SKILL.md")
	t.Setenv("KITMESH_QUERY_SENTINEL", "不要传给查询")
	for _, tt := range []struct {
		name, script, path, reason string
		outcome                    p.Verification
		code                       int
	}{
		{"参数和环境", fmt.Sprintf(`[ "$0" = '%s' ] && [ "$#" -eq 1 ] && [ "$1" = alpha ] && [ "$(pwd -P)" = '%s' ] && [ -z "$KITMESH_QUERY_SENTINEL" ] || exit 9; printf '%%s\n' '%s'`, helper, index, alpha), "", "", p.Verified, 0},
		{"非零退出", "printf ' 替身查询失败\n' >&2; exit 7", index, "非零退出", p.IndexQueryExit, 7},
		{"零命中", "exit 0", alpha, "首行", p.IndexQueryMismatch, 0},
		{"错误首行", fmt.Sprintf("printf '%%s\n' '%s' '%s'", beta, alpha), alpha, "首行", p.IndexQueryMismatch, 0},
		{"索引外路径", fmt.Sprintf("printf '%%s\n' '%s' '%s'", alpha, filepath.Join(l.Home, "outside")), index, "索引外", p.IndexQueryMismatch, 0},
		{"重复路径", fmt.Sprintf("printf '%%s\n' '%s' '%s'", alpha, alpha), alpha, "重复", p.IndexQueryMismatch, 0},
		{"标准输出超量", "exec /usr/bin/yes", index, "超过", p.IndexQueryMismatch, 0},
		{"标准错误超量", "exec /usr/bin/yes >&2", index, "超过", p.IndexQueryMismatch, 0},
		{"正文不符", fmt.Sprintf("printf '%%s\n' '%s'", alpha), alpha, "正文", p.IndexQueryMismatch, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			testkit.Script(t, helper, tt.script)
			if tt.name == "正文不符" {
				testkit.Write(t, alpha, strings.Replace(read(t, alpha), "正文。", "内容被换。", 1))
			}
			r := f.projector.VerifyIndexQuery(t.Context(), p.Claude)
			queryResult(t, r, tt.outcome, tt.path, tt.reason)
			if tt.outcome == p.IndexQueryExit && r.Issue.RawErr != " 替身查询失败\n" {
				t.Fatalf("查询错误原文不符：%q", r.Issue.RawErr)
			}
			if r.ExitCode != tt.code || len(r.Issue.Reason) > 2048 {
				t.Fatalf("退出码或诊断上限不符：%+v", r)
			}
		})
	}
	testkit.Write(t, helper, "无法执行的普通文件")
	queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Claude), p.Unchecked, helper, "启动")
}

func TestIndexQueryRechecksIndexAfterExecution(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("用 POSIX 进程替身在查询期间改动索引")
	}
	for _, name := range []string{
		"不变", "删除链接", "改指链接", "修改数据行", "首条归属损坏", "后续归属损坏",
		"删除归属标记", "换成另一技能的归属标记", "修改命中正文",
	} {
		t.Run(name, func(t *testing.T) {
			l := testkit.New(t)
			helper := filepath.Join(l.Home, "app", "skill-search")
			testkit.Script(t, helper, "exit 0")
			f := newFixture(t, l, helper, "claude")
			levels := map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}
			alphaSource := f.local("src/alpha", "---\nname: alpha\ndescription: 首条命中\n---\n第一份正文。\n", levels)
			betaSource := f.local("src/beta", "---\nname: alpha\ndescription: 后续命中\n---\n第二份正文。\n", levels)
			for _, r := range f.finish(f.preview(alphaSource, betaSource), alphaSource, betaSource) {
				verified(t, r)
			}
			index := commitCLI(f, 2)
			link := filepath.Join(index, "search")
			data := filepath.Join(index, "index.json")
			alpha := filepath.Join(filepath.Dir(index), "alpha", "SKILL.md")
			beta := filepath.Join(filepath.Dir(index), "beta", "SKILL.md")
			alphaMarker := filepath.Join(filepath.Dir(alpha), ".kitmesh-managed.json")
			betaMarker := filepath.Join(filepath.Dir(beta), ".kitmesh-managed.json")
			outcome, path, reason := p.IndexQueryMismatch, link, "索引产物缺失"
			action := ""
			switch name {
			case "不变":
				outcome, path, reason = p.Verified, "", ""
			case "删除链接":
				action = "/bin/rm search"
			case "改指链接":
				elsewhere := filepath.Join(l.Home, "elsewhere")
				testkit.Script(t, elsewhere, "exit 9")
				action = fmt.Sprintf("/bin/rm search && /bin/ln -s '%s' search", elsewhere)
				reason = "未指向"
			case "修改数据行":
				row := strings.Replace(read(t, data), `"name":"alpha"`, `"name":"changed"`, 1)
				action = fmt.Sprintf("printf '%%s' '%s' > index.json", row)
				path, reason = data, "索引数据"
			case "首条归属损坏", "后续归属损坏":
				path, reason = alphaMarker, "归属"
				if name == "后续归属损坏" {
					path = betaMarker
				}
				action = fmt.Sprintf("printf '{}' > '%s'", path)
			case "删除归属标记":
				path, reason = alphaMarker, "归属"
				action = fmt.Sprintf("/bin/rm '%s'", path)
			case "换成另一技能的归属标记":
				path, reason = alphaMarker, "归属"
				action = fmt.Sprintf("/bin/cp '%s' '%s'", betaMarker, path)
			case "修改命中正文":
				path, reason = beta, "正文"
				action = fmt.Sprintf("printf '查询期间改动正文\n' > '%s'", path)
			}
			testkit.Script(t, helper, fmt.Sprintf("set -e\n%s\nprintf '%%s\\n' '%s' '%s'", action, alpha, beta))
			r := f.projector.VerifyIndexQuery(t.Context(), p.Claude)
			queryResult(t, r, outcome, path, reason)
			if outcome != p.Verified && !strings.Contains(r.Next, "重新核对") {
				t.Fatalf("查询后变化应提示重新核对：%+v", r)
			}
			if (path == alphaMarker || path == betaMarker) && !strings.Contains(r.Next, "恢复") {
				t.Fatalf("命中技能归属异常应提示恢复：%+v", r)
			}
			if name == "删除链接" {
				repeat := f.projector.VerifyIndexQuery(t.Context(), p.Claude)
				queryResult(t, repeat, p.Unchecked, link, "索引缺少查询链接")
				if r.Next != repeat.Next || !strings.Contains(r.Next, "修复") {
					t.Fatalf("首次发现缺链接就应提示修复：%q，再查提示 %q", r.Next, repeat.Next)
				}
			}
		})
	}
}

func TestIndexQueryTimeoutAndCancelReap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("用 POSIX PID 验证子进程已回收")
	}
	l := testkit.New(t)
	helper := filepath.Join(l.Home, "app", "skill-search")
	pidFile := filepath.Join(l.Home, "pid")
	testkit.Script(t, helper, fmt.Sprintf("printf '%%s\n' \"$$\" > '%s'; exec /bin/sleep 30", pidFile))
	f := newFixture(t, l, helper, "claude")
	f.installIndexed(map[p.Host]p.ExposureLevel{p.Claude: p.Indexed}, "alpha")
	index := commitCLI(f, 1)

	canceled, cancelBefore := context.WithCancel(t.Context())
	cancelBefore()
	queryResult(t, f.projector.VerifyIndexQuery(canceled, p.Claude), p.IndexQueryCanceled, index, "取消")
	absent(t, pidFile)

	assertReaped := func(t *testing.T) {
		t.Helper()
		pid, err := strconv.Atoi(strings.TrimSpace(read(t, pidFile)))
		if err != nil {
			t.Fatal(err)
		}
		proc, err := os.FindProcess(pid)
		if err == nil {
			defer proc.Release()
			err = proc.Signal(syscall.Signal(0))
		}
		if err == nil {
			t.Fatalf("子进程 %d 未回收", pid)
		}
	}
	t.Run("默认超时", func(t *testing.T) {
		start := time.Now()
		queryResult(t, f.projector.VerifyIndexQuery(t.Context(), p.Claude), p.IndexQueryTimeout, index, "超时")
		assertReaped(t)
		if time.Since(start) > 8*time.Second {
			t.Fatal("查询等待超过预期上限")
		}
		remove(t, pidFile)
	})
	t.Run("启动后取消", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan p.IndexQueryResult, 1)
		go func() { done <- f.projector.VerifyIndexQuery(ctx, p.Claude) }()
		ticker := time.NewTicker(5 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case r := <-done:
				t.Fatalf("查询在取消前已结束：%+v", r)
			case <-ticker.C:
				data, err := os.ReadFile(pidFile)
				if err == nil && strings.HasSuffix(string(data), "\n") {
					cancel()
					queryResult(t, <-done, p.IndexQueryCanceled, index, "取消")
					assertReaped(t)
					return
				}
			}
		}
	})
}
