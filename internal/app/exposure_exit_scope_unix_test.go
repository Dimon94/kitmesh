//go:build !windows

package app_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestBatch3ExitPreservesOtherIndexBytes(t *testing.T) {
	for _, action := range []app.ExitAction{app.ExitStopHost, app.ExitStopAll, app.ExitRelease} {
		t.Run(string(action), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "antigravity")
			batch1InstallPersonal(t, l, "beta", map[p.Host]p.ExposureLevel{p.Antigravity: p.Indexed})
			a, sk, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Antigravity: p.Indexed})
			root := filepath.Join(l.Home, ".gemini", "config", "skills")
			rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
			index := filepath.Join(root, "kitmesh-skill-index")
			table := filepath.Join(index, "catalog.tsv")
			cli := filepath.Join(index, "index.json")
			alpha := filepath.Join(root, "alpha", "SKILL.md")
			beta := filepath.Join(root, "beta", "SKILL.md")
			header := "name\tdescription\tskill_md_path\r\n"
			selected := "alpha\tselected\t" + alpha + "\r\n"
			other := "beta\t手工保留  \t" + beta
			testkit.Write(t, table, header+selected+strings.Replace(other, "手工保留", "原描述", 1))
			if err := os.Remove(rule); err != nil {
				t.Fatal(err)
			}
			constant := fmt.Sprintf(`{"name":"beta", "description":"  用户编辑  ", "skill_md_path":%q,"extension":{"count":19}}`, beta)
			target := fmt.Sprintf(`{"name":"alpha", "description":"selected", "skill_md_path":%q}`, alpha)
			// 同时存在两种可读表，对照 JSON 首行与末行的分隔符。
			withTarget := "\ufeff[\n  " + constant + " , \n  " + target + "\n]\n"
			withoutTarget := "\ufeff[\n  " + constant + "  \n  \n]\n"
			if action == app.ExitStopAll {
				withTarget = "\ufeff[\n  " + target + " , \n  " + constant + "\n]\n"
				withoutTarget = "\ufeff[\n    \n  " + constant + "\n]\n"
			}
			testkit.Write(t, cli, strings.Replace(withTarget, "用户编辑", "原描述", 1))
			host := p.Host("")
			if action == app.ExitStopHost {
				host = p.Antigravity
			}
			c := a.PreviewExit("alpha", sk.ID, action, host)
			if c.ID == 0 || c.Err != nil {
				t.Fatalf("退出未预览：%+v", c)
			}
			status := app.ExitPreserved
			if action == app.ExitRelease {
				status = app.ExitNotRun
			}
			exitItem(t, c.Exit.Items, status, "", filepath.Join(support(l), "registry.json"))
			for _, path := range []string{table, cli} {
				if !slices.ContainsFunc(c.Exit.Items, func(i app.ExitItem) bool {
					return i.Kind == app.ExitIndex && i.Path == path && i.Status == app.ExitNotRun && i.IndexRow == alpha
				}) {
					t.Errorf("未披露具体撤行范围：%+v", c.Exit.Items)
				}
			}
			testkit.Write(t, table, header+selected+other)
			testkit.Write(t, cli, withTarget)
			if err := a.ConfirmExposurePlan(c.ID); err != nil {
				t.Fatal(err)
			}
			exit := a.Model().ExposureReport.Exit
			if exit.Stage != app.ExitComplete {
				t.Fatalf("退出仍未核实：%+v", exit)
			}
			if action == app.ExitRelease {
				status = app.ExitRemoved
			}
			exitItem(t, exit.Items, status, "", filepath.Join(support(l), "registry.json"))
			if got := string(readFile(t, table)); got != header+other {
				t.Fatalf("静态表剩余字节变化：%q", got)
			}
			if got := string(readFile(t, cli)); got != withoutTarget {
				t.Fatalf("CLI 表剩余字节变化：%q", got)
			}
			if _, err := os.Lstat(rule); !os.IsNotExist(err) {
				t.Fatalf("已缺失的共享指引被重建：%v", err)
			}
			readFile(t, beta)
		})
	}
}

func TestBatch3ExitDriftInvalidatesBeforeWrites(t *testing.T) {
	for _, change := range []string{"selected-row", "malformed-index", "selected-rule", "new-original"} {
		t.Run(change, func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "antigravity")
			a, sk, original := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Antigravity: p.Indexed})
			root := filepath.Join(l.Home, ".gemini", "config", "skills")
			table := filepath.Join(root, "kitmesh-skill-index", "catalog.tsv")
			rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
			entry := filepath.Join(root, "alpha", "SKILL.md")
			firstEntry := filepath.Join(l.Home, ".codex", "skills", "alpha", "SKILL.md")
			c := a.PreviewExit("alpha", sk.ID, app.ExitRelease, "")
			if c.ID == 0 || c.Err != nil {
				t.Fatalf("退出未预览：%+v", c)
			}
			switch change {
			case "selected-row":
				lines := strings.Split(string(readFile(t, table)), "\n")
				fields := strings.Split(lines[1], "\t")
				fields[1] = "目标行被手改"
				lines[1] = strings.Join(fields, "\t")
				testkit.Write(t, table, strings.Join(lines, "\n"))
			case "malformed-index":
				testkit.Write(t, table, "无法解析")
			case "selected-rule":
				old := string(readFile(t, rule))
				testkit.Write(t, rule, "我的规则\n\n"+strings.Replace(old, ":created -->", ":appended:0 -->", 1))
			case "new-original":
				dir := string(original.Path)
				body := readFile(t, filepath.Join(dir, "SKILL.md"))
				if err := os.Rename(dir, dir+"-old"); err != nil {
					t.Fatal(err)
				}
				testkit.Write(t, filepath.Join(dir, "SKILL.md"), string(body))
			}
			touched := []string{filepath.Join(support(l), "registry.json"), table, rule, entry, firstEntry}
			before := make([][]byte, len(touched))
			for i, path := range touched {
				before[i] = readFile(t, path)
			}
			if err := a.ConfirmExposurePlan(c.ID); err == nil {
				t.Fatal("执行了过期确认")
			}
			if c := a.Model().ExposurePreview; c == nil || !c.Stale || c.ID != 0 {
				t.Fatalf("旧确认凭据未失效：%+v", c)
			}
			for i, path := range touched {
				if !bytes.Equal(before[i], readFile(t, path)) {
					t.Fatalf("过期确认写入了 %s", path)
				}
			}
		})
	}
}

func TestBatch3ReleasePublishesEmptyUsageAfterReadback(t *testing.T) {
	for _, state := range []string{"健康", "损坏", "不可读"} {
		t.Run(state, func(t *testing.T) {
			if state == "不可读" && os.Geteuid() == 0 {
				t.Skip("root 不受文件读取权限限制")
			}
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			_, sk, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Indexed})
			a := app.Open(l)
			history := loadreport.NewHistory(l)
			load := func() []p.LoadSnapshot {
				t.Helper()
				rows, err := history.Load()
				if err != nil || len(rows) == 0 {
					t.Fatalf("历史未发布：%+v %v", rows, err)
				}
				return rows
			}
			path := filepath.Join(support(l), "load-history.json")
			before := load()
			if len(before) != 1 || len(before[0].Skills) != 1 || before[0].Skills[0].Level != p.Indexed || before[0].IndexTokens == 0 {
				t.Fatalf("全停前应有一条完整按需记录：%+v", before)
			}
			startup := func(name string, at time.Time) {
				testkit.Write(t, filepath.Join(l.Home, ".codex", "sessions", name+".jsonl"),
					fmt.Sprintf("{\"type\":\"session_meta\",\"timestamp\":%q}\n", at.UTC().Format(time.RFC3339Nano)))
			}
			if state == "健康" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				before[0].At = time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
				if err := history.Append(before); err != nil {
					t.Fatal(err)
				}
				startup("before-stop", before[0].At.Add(time.Minute))
			}
			if state == "损坏" {
				testkit.Write(t, path, "无法读取的历史")
			}
			oldBytes := readFile(t, path)
			checkHistoryLimit := func() {
				t.Helper()
				if v := a.Model().Load; v == nil || v.Err == nil || v.Report.HasData() {
					t.Fatalf("用法文件受限时应撤下报表并报告错误：%+v", v)
				}
				if state == "不可读" {
					info, err := os.Stat(path)
					if err != nil || info.Mode().Perm() != 0 {
						t.Fatalf("停用或解除改变了用法文件的访问权限：%v %v", info, err)
					}
					chmodPath(t, path, 0600)
				}
				if !bytes.Equal(oldBytes, readFile(t, path)) {
					t.Fatal("停用或解除时覆盖了受限历史")
				}
			}
			confirm := func(action app.ExitAction) {
				t.Helper()
				c := a.PreviewExit("alpha", sk.ID, action, "")
				if c.ID == 0 || c.Err != nil {
					t.Fatalf("退出未预览：%+v", c)
				}
				if err := a.ConfirmExposurePlan(c.ID); err != nil {
					t.Fatal(err)
				}
				r := a.Model().ExposureReport
				if r == nil || r.Err != nil || r.Exit == nil || r.Exit.Stage != app.ExitComplete || r.Exit.Disclosure.Action != action {
					t.Fatalf("本机退出结果没有照实报告：%+v", r)
				}
			}
			if state == "不可读" {
				chmodPath(t, path, 0)
				t.Cleanup(func() { _ = os.Chmod(path, 0600) })
			}
			confirm(app.ExitStopAll)
			if state != "健康" {
				checkHistoryLimit()
				if state == "不可读" {
					chmodPath(t, path, 0)
				}
				confirm(app.ExitRelease)
				checkHistoryLimit()
				return
			}

			afterStop := load()
			if len(afterStop) != len(before)+1 || !reflect.DeepEqual(before, afterStop[:len(before)]) {
				t.Fatalf("全停应保留每条旧记录并只追加一条：%+v", afterStop)
			}
			stopped := afterStop[len(afterStop)-1]
			wantStopped := before[0].Skills[0]
			wantStopped.Level = p.Disabled
			health := projection.New(l, "").InspectIndex(p.Codex, p.StaticIndex)
			if stopped.Host != p.Codex || !slices.Equal(stopped.Skills, []p.SkillUsage{wantStopped}) || stopped.IndexTokens != 0 ||
				health.Rows != (p.Count{Known: true}) {
				t.Fatalf("全停应保留停用技能，实际索引无技能行且用法不计索引开销：%+v，%+v", stopped, health)
			}
			stoppedBytes := readFile(t, path)
			startup("after-stop", stopped.At.Add(time.Nanosecond))
			a.RecheckExposure()
			a = app.Open(l)
			if !bytes.Equal(stoppedBytes, readFile(t, path)) {
				t.Fatal("全停后重复刷新或重开改变了历史")
			}
			report := openedLoad(t, a)
			actual := 0
			for _, day := range report.Days {
				actual += day.Actual
			}
			if len(report.Hosts) != 1 || report.Hosts[0].Startups != (p.Count{Known: true, Value: 2}) ||
				report.Hosts[0].Actual != 0 || report.Hosts[0].Baseline != 0 ||
				actual != before[0].IndexTokens || report.Baseline != before[0].Skills[0].Tokens {
				t.Fatalf("两次启动应分别按旧按需档位和停用计算：%+v", report)
			}

			confirm(app.ExitRelease)
			afterRelease := load()
			if len(afterRelease) != len(afterStop)+1 || !reflect.DeepEqual(afterStop, afterRelease[:len(afterStop)]) || a.Model().Load == nil {
				t.Fatalf("解除应保留全停前后的记录并立即新增一条用法：%+v", afterRelease)
			}
			empty := afterRelease[len(afterRelease)-1]
			if empty.Host != p.Codex || len(empty.Skills) != 0 || empty.IndexTokens != 0 {
				t.Fatalf("解除最后一项应写入真实空用法：%+v", empty)
			}
		})
	}
}

func TestS26StopHostVerifiesWithdrawnArtifacts(t *testing.T) {
	for _, host := range []p.Host{p.Claude, p.Codex, p.Pi, p.Antigravity} {
		t.Run(string(host), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, string(host))
			_, sk, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{host: p.Indexed})
			a := app.Open(l)
			hist := loadreport.NewHistory(l)
			old, err := hist.Load()
			if err != nil || len(old) != 1 || old[0].IndexTokens == 0 {
				t.Fatalf("缺少宿主的旧按需快照：%+v %v", old, err)
			}
			plan := a.PreviewExit("alpha", sk.ID, app.ExitStopHost, host)
			if plan.ID == 0 || plan.Err != nil || len(plan.Impact.Targets) != 1 {
				t.Fatalf("单停预览缺少宿主目标：%+v", plan)
			}
			target := plan.Impact.Targets[0]
			rule := filepath.Join(l.Home, ".gemini", "GEMINI.md")
			var oldRule []byte
			if host == p.Antigravity {
				oldRule = readFile(t, rule)
			}
			if err := a.ConfirmExposurePlan(plan.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(target.Path); !os.IsNotExist(err) {
				t.Fatalf("单停后入口仍在：%s %v", target.Path, err)
			}
			rows, err := hist.Load()
			if err != nil || len(rows) != 2 || rows[1].Host != host || rows[1].IndexTokens != 0 ||
				len(rows[1].Skills) != 1 || rows[1].Skills[0].Name != "alpha" || rows[1].Skills[0].Level != p.Disabled {
				t.Fatalf("单停应立即核实为停用且保留技能：%+v %v", rows, err)
			}

			if host == p.Pi && os.Geteuid() == 0 {
				return
			}
			stale := old[0]
			stale.At = time.Now()
			if err := hist.Append([]p.LoadSnapshot{stale}); err != nil {
				t.Fatal(err)
			}
			historyPath := filepath.Join(support(l), "load-history.json")
			before := readFile(t, historyPath)
			switch host {
			case p.Antigravity:
				testkit.Write(t, rule, string(oldRule))
			case p.Pi:
				root := filepath.Dir(target.Path)
				chmodPath(t, root, 0)
				t.Cleanup(func() { _ = os.Chmod(root, 0755) })
			default:
				testkit.Write(t, filepath.Join(target.Path, "SKILL.md"), skill("alpha"))
			}
			a.RecheckExposure()
			if !bytes.Equal(before, readFile(t, historyPath)) {
				t.Fatal("入口有残留、规则未撤或目录读不清时误记为已核实停用")
			}
		})
	}
}

func TestS26StopAllPermissionFailureKeepsHostUsage(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 不受目录写入权限限制")
	}
	for _, level := range []p.ExposureLevel{p.Direct, p.Indexed} {
		t.Run(string(level), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex", "pi")
			_, alpha, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: level})
			a, _, _ := batch1InstallPersonal(t, l, "beta", map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
			hist := loadreport.NewHistory(l)
			before, err := hist.Load()
			if err != nil || len(before) != 2 {
				t.Fatalf("需要两条只包含 alpha 的旧宿主快照：%+v %v", before, err)
			}
			for _, row := range before {
				if len(row.Skills) != 1 || row.Skills[0].Name != "alpha" {
					t.Fatalf("初始快照不符：%+v", row)
				}
			}
			plan := a.PreviewExit("alpha", alpha.ID, app.ExitStopAll, "")
			if plan.ID == 0 || plan.Err != nil || len(plan.Impact.Targets) != 2 {
				t.Fatalf("全停预览缺少目标：%+v", plan)
			}
			piPath := filepath.Join(l.Home, ".pi", "agent", "skills", "alpha")
			codexPath := filepath.Join(l.Home, ".codex", "skills", "alpha")
			history := usageHistoryPath(l)
			registry := filepath.Join(support(l), "registry.json")
			files := []string{history, registry, filepath.Join(codexPath, "SKILL.md"),
				filepath.Join(codexPath, ".kitmesh-managed.json"), filepath.Join(piPath, "SKILL.md"),
				filepath.Join(piPath, ".kitmesh-managed.json")}
			if level == p.Indexed {
				files = append(files, filepath.Join(piPath, "agents", "openai.yaml"),
					filepath.Join(filepath.Dir(piPath), "kitmesh-skill-index", "catalog.tsv"))
			}
			watched := snapshotStopFiles(t, files...)
			chmodPath(t, piPath, 0500)
			t.Cleanup(func() { _ = os.Chmod(piPath, 0755) })
			if err := a.ConfirmExposurePlan(plan.ID); err == nil {
				t.Fatal("Pi 权限核对失败却报告全停成功")
			}
			result := a.Model().ExposureReport
			if result == nil || result.Exit == nil || result.Exit.Stage != app.ExitWithdraw {
				t.Fatalf("未报告撤回前的权限失败：%+v", result)
			}
			exitItem(t, result.Exit.Items, app.ExitNotRun, p.Codex, codexPath)
			exitItem(t, result.Exit.Items, app.ExitFailed, p.Pi, piPath)
			assertStopFiles(t, watched)
		})
	}
}

func TestS26PartialStopAllPreservesUnknownHostUsage(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("需要 macOS 的 chflags uchg 模拟删除正文时中断")
	}
	for _, level := range []p.ExposureLevel{p.Direct, p.Indexed} {
		t.Run(string(level), func(t *testing.T) {
			l := testkit.New(t)
			t.Setenv("HOME", l.Home)
			testkit.SourceHosts(t, l, "codex", "pi")
			_, alpha, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct, p.Pi: level})
			a, _, _ := batch1InstallPersonal(t, l, "beta", map[p.Host]p.ExposureLevel{p.Pi: p.Direct})
			hist := loadreport.NewHistory(l)
			before, err := hist.Load()
			if err != nil || len(before) != 2 {
				t.Fatalf("需要两条只包含 alpha 的旧宿主快照：%+v %v", before, err)
			}
			for _, row := range before {
				if len(row.Skills) != 1 || row.Skills[0].Name != "alpha" {
					t.Fatalf("初始快照不符：%+v", row)
				}
			}
			plan := a.PreviewExit("alpha", alpha.ID, app.ExitStopAll, "")
			if plan.ID == 0 || plan.Err != nil || len(plan.Impact.Targets) != 2 {
				t.Fatalf("全停预览缺少目标：%+v", plan)
			}
			piPath := filepath.Join(l.Home, ".pi", "agent", "skills", "alpha")
			codexPath := filepath.Join(l.Home, ".codex", "skills", "alpha")
			oldEntry := readFile(t, filepath.Join(piPath, "SKILL.md"))
			oldMarker := readFile(t, filepath.Join(piPath, ".kitmesh-managed.json"))
			lockExitSkillBody(t, piPath)
			if err := a.ConfirmExposurePlan(plan.ID); err == nil {
				t.Fatal("Pi 撤回失败却仍报告全停成功")
			}
			result := a.Model().ExposureReport
			if result == nil || result.Exit == nil || result.Exit.Stage != app.ExitWithdraw {
				t.Fatalf("未覆盖部分撤回：%+v", result)
			}
			exitItem(t, result.Exit.Items, app.ExitRemoved, p.Codex, codexPath)
			exitItem(t, result.Exit.Items, app.ExitFailed, p.Pi, piPath)
			assertExitPathMissing(t, codexPath)
			if !slices.ContainsFunc(result.Exit.Items, func(i app.ExitItem) bool {
				return i.Kind == app.ExitEntry && i.Status == app.ExitFailed && i.Host == p.Pi &&
					i.Path == piPath && i.FailedPath == filepath.Join(piPath, "SKILL.md")
			}) {
				t.Fatalf("Pi 应在删除锁定正文时中断：%+v", result.Exit.Items)
			}
			if !bytes.Equal(oldEntry, readFile(t, filepath.Join(piPath, "SKILL.md"))) ||
				!bytes.Equal(oldMarker, readFile(t, filepath.Join(piPath, ".kitmesh-managed.json"))) {
				t.Fatal("Pi 的旧入口或标记没有保留")
			}
			after, err := hist.Load()
			if err != nil || len(after) < len(before) || !reflect.DeepEqual(before, after[:len(before)]) {
				t.Fatalf("部分全停更改旧快照：%+v %v", after, err)
			}
			if level == p.Direct {
				if len(after) != 3 || after[2].Host != p.Pi || after[2].IndexTokens != 0 ||
					len(after[2].Skills) != 2 || after[2].Skills[0].Name != "alpha" || after[2].Skills[0].Level != p.Direct ||
					after[2].Skills[1].Name != "beta" || after[2].Skills[1].Level != p.Direct {
					t.Fatalf("Pi 完好的旧档应与已核实的 beta 同时计入，Codex 保留旧记录：%+v", after)
				}
			} else {
				table := filepath.Join(filepath.Dir(piPath), "kitmesh-skill-index", "catalog.tsv")
				data, err := os.ReadFile(table)
				if err != nil && !os.IsNotExist(err) || bytes.Contains(data, []byte(piPath)) || len(after) != len(before) {
					t.Fatalf("Pi 旧按需入口已失去索引行，两宿主都应保留旧记录：%+v %q %v", after, data, err)
				}
			}
		})
	}
}

func lockExitSkillBody(t *testing.T, entry string) func() {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("需要 macOS 的 chflags uchg 模拟删除正文时中断")
	}
	body := filepath.Join(entry, "SKILL.md")
	if out, err := exec.Command("/usr/bin/chflags", "uchg", body).CombinedOutput(); err != nil {
		t.Fatalf("锁定 %s：%v %s", body, err, out)
	}
	locked := true
	unlock := func() {
		t.Helper()
		if !locked {
			return
		}
		if out, err := exec.Command("/usr/bin/chflags", "nouchg", body).CombinedOutput(); err != nil {
			t.Fatalf("解锁 %s：%v %s", body, err, out)
		}
		locked = false
	}
	t.Cleanup(unlock)
	return unlock
}
