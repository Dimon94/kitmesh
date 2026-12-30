//go:build !windows

package app_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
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
	for _, damaged := range []bool{false, true} {
		t.Run(fmt.Sprintf("damaged-history=%v", damaged), func(t *testing.T) {
			l := testkit.New(t)
			testkit.SourceHosts(t, l, "codex")
			_, sk, _ := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{p.Codex: p.Direct})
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
			before := load()
			confirm := func(action app.ExitAction) {
				t.Helper()
				c := a.PreviewExit("alpha", sk.ID, action, "")
				if c.ID == 0 || c.Err != nil {
					t.Fatalf("退出未预览：%+v", c)
				}
				if err := a.ConfirmExposurePlan(c.ID); err != nil {
					t.Fatal(err)
				}
			}
			confirm(app.ExitStopAll)
			afterStop := load()
			if len(before) != len(afterStop) || len(afterStop[len(afterStop)-1].Skills) != 1 {
				t.Fatal("全停改变了用法历史")
			}
			path := filepath.Join(support(l), "load-history.json")
			if damaged {
				testkit.Write(t, path, "无法读取的历史")
			}
			confirm(app.ExitRelease)
			if damaged {
				if got := string(readFile(t, path)); got != "无法读取的历史" || a.Model().Load.Err == nil {
					t.Fatalf("解除覆盖了受限历史：%q", got)
				}
				return
			}
			after := load()
			if len(after) != len(before)+1 || len(after[len(after)-1].Skills) != 0 ||
				!slices.Equal(before[0].Skills, after[0].Skills) || a.Model().Load == nil {
				t.Fatalf("解除后未即时发布空用法：%+v", after)
			}
		})
	}
}
