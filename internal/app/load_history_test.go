package app_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/loadreport"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestLoadHistoryCorruptionS28(t *testing.T) {
	const body = "S28_PRIVATE_BODY"
	// 子进程内复用同一个 App，父进程同时检查标准输出和错误流。
	if os.Getenv("KITMESH_S28_CHILD") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestLoadHistoryCorruptionS28$")
		cmd.Env = append(os.Environ(), "KITMESH_S28_CHILD=1")
		out, err := cmd.CombinedOutput()
		if bytes.Contains(out, []byte(body)) {
			t.Fatal("标准输出或错误流包含正文")
		}
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}

	for name, bad := range map[string]string{
		"时间":   `[{"at":"` + body + `"}]`,
		"重复字段": `[{"` + body + `":1,"` + body + `":2}]`,
	} {
		t.Run(name, func(t *testing.T) {
			x := testkit.NewExposure(t)
			at := time.Now().Add(-time.Hour)
			h := loadreport.NewHistory(x.Locations)
			if err := h.Append([]p.LoadSnapshot{{
				At: at.Add(-time.Hour), Host: p.Codex,
				Skills: []p.SkillUsage{{Name: "demo", Level: p.ManualOnly, Tokens: 42}},
			}}); err != nil {
				t.Fatal(err)
			}
			testkit.Write(t, filepath.Join(x.Locations.Home, ".codex", "sessions", "s28.jsonl"),
				fmt.Sprintf(`{"type":"session_meta","timestamp":"%s","payload":{"instructions":"%s"}}`+"\n", at.UTC().Format(time.RFC3339), body))
			a := surfaceOpen(t, x)
			v := a.Model().Load
			if v == nil || v.Err != nil || !v.Report.HasData() || v.Report.Saved != 42 || v.Report.Baseline != 42 || strings.Contains(fmt.Sprint(v.Report), body) {
				t.Fatal("合成启动应计入 42 token，统计不应包含正文")
			}
			path := filepath.Join(x.Locations.ConfigDir, "com.dimon.kitmesh", "load-history.json")
			testkit.Write(t, path, bad)
			a.RecheckExposure()
			m := a.Model()
			if m.Load == nil || m.Load.Err == nil {
				t.Fatal("损坏历史未报错")
			}
			if message := m.Load.Err.Error(); !strings.Contains(message, path) || !strings.Contains(message, "修复后重新扫描") {
				t.Error("历史错误缺少文件完整路径或恢复操作")
			}
			if strings.Contains(fmt.Sprint(m.Load.Err, m.Load.Report), body) {
				t.Error("错误或统计包含正文")
			}
			r := m.Load.Report
			if r.HasData() || r.Saved != 0 || r.Baseline != 0 || len(r.Hosts) != 0 || len(r.Days) != 0 {
				t.Error("损坏后仍有旧统计")
			}
			a.Rescan()
			a.InspectSurface(p.SurfaceScope{})
			host := surfaceHost(t, a.Model().Inspection.Report, x.MainDir, p.Codex)
			if a.Model().Blocked != nil || host.Expected != p.Indexed {
				t.Error("无法读回个人登记的按需主张")
			}
			if len(host.Cells) != 3 {
				t.Fatal("缺少三项会话判定")
			}
			for _, cell := range host.Cells {
				if cell.Verdict != p.Unknown || len(cell.Samples) != 0 {
					t.Error("启动统计进入会话判定")
				}
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != bad {
				t.Error("损坏历史未原样保留")
			}
		})
	}
}
