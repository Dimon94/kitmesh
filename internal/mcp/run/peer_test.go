package run_test

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

// launcher 在测试进程外托管 #313 的 peer.py 端点：首行给出合成定义与变量，
// 标准输入关闭后按端点自己的记录输出判定与计数，不读取客户端回执。
const launcher = `
import json, sys
from pathlib import Path
sys.path.insert(0, sys.argv[1])
import peer
sample = {s.name: s for s in peer.samples()}[sys.argv[2]]
endpoint = peer.start(sample, work=Path(sys.argv[3]))
print(json.dumps({"server": endpoint.server, "variables": endpoint.variables}), flush=True)
sys.stdin.read()
verdict = peer.judge_list(sample, endpoint)
print(json.dumps({"stage": verdict.stage.value, "failure": verdict.failure, "matched": verdict.matched, "readback": endpoint.readback(), "events": [[e.stage.value, e.failure] for e in endpoint.events()]}), flush=True)
endpoint.close()
`

type peerVerdict struct {
	Stage    string
	Failure  *string
	Matched  bool
	Readback map[string]int
	Events   [][]any
}

type hostedPeer struct {
	definition definition.Definition
	variables  map[string]string
	stdin      io.WriteCloser
	out        *bufio.Scanner
	cmd        *exec.Cmd
}

func hostPeer(t *testing.T, name string) *hostedPeer {
	t.Helper()
	fixtures, err := filepath.Abs("../../../script/mcp/m05")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "-I", "-B", "-c", launcher, fixtures, name, t.TempDir())
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	out := bufio.NewScanner(stdout)
	if !out.Scan() {
		t.Fatal("对端未给出定义")
	}
	var first struct {
		Server    json.RawMessage
		Variables map[string]string
	}
	if err := json.Unmarshal(out.Bytes(), &first); err != nil {
		t.Fatal(err)
	}
	d, err := definition.Parse(definition.JSONInput(first.Server))
	if err != nil {
		t.Fatal(err)
	}
	return &hostedPeer{definition: d, variables: first.Variables, stdin: stdin, out: out, cmd: cmd}
}

func (p *hostedPeer) lookup(key string) (string, bool) {
	value, ok := p.variables[key]
	return value, ok
}

func (p *hostedPeer) verdict(t *testing.T) peerVerdict {
	t.Helper()
	p.stdin.Close()
	if !p.out.Scan() {
		t.Fatal("对端未给出判定")
	}
	var v peerVerdict
	if err := json.Unmarshal(p.out.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	if err := p.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	return v
}

// TestM05RunPeerList 经真实 transport.Open 对 #313 端点各跑一轮单项测试（S1–S4、S8）。
// 通过与否以端点自己的时间线判定；任何样本的 tools/call 计数都必须为零。
func TestM05RunPeerList(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("缺少 python3，无法托管 #313 对端")
	}
	cases := []struct {
		sample  string
		phase   run.Phase
		stage   string
		failure string
		tools   int
	}{
		{"stdio-round-1", run.Passed, "", "", 1},
		{"http-json-two-pages", run.Passed, "", "", 6},
		{"http-stream-two-pages", run.Passed, "", "", 6},
		{"http-empty", run.Passed, "", "", 0},
		{"sse-relative", run.Passed, "", "", 6},
		{"repeat-cursor", run.Failed, "list", "repeat_cursor", 0},
		{"protocol-mismatch", run.Failed, "", "", 0},
		{"init-401", run.Auth, "", "", 0},
		{"list-403", run.Auth, "", "", 0},
		{"refused", run.Failed, "", "", 0},
	}
	for _, c := range cases {
		t.Run(c.sample, func(t *testing.T) {
			p := hostPeer(t, c.sample)
			target := run.Target{Version: 1, Server: mcp.LocalServer{ID: c.sample, Definition: p.definition}}
			snapshot := mcp.Snapshot{Entries: []mcp.Entry{{Server: target.Server, Version: 1}}}
			r := run.New(func() (mcp.Snapshot, error) { return snapshot, nil }, transport.Open, p.lookup)
			if err := r.Start(run.Selection{Targets: []run.Target{target}}); err != nil {
				t.Fatal(err)
			}
			done(t, r)
			row := r.Rows()[0]
			v := p.verdict(t)
			if row.Phase != c.phase || len(row.Tools) != c.tools {
				t.Fatalf("行 = %s，工具 %d；对端判定 %+v", row.Phase, len(row.Tools), v)
			}
			if v.Readback["calls"] != 0 {
				t.Fatalf("对端记录到调用：%v", v.Readback)
			}
			// judge_list 依次核对握手、逐页游标与工具全集，最后才看释放事件；停在 release 说明列举完整一致。
			// HTTP 关闭时不发 DELETE，端点可能记不到释放事件，
			// 释放改由 Run 的 Done 与传输清理凭据保证。
			if c.sample == "stdio-round-1" && !v.Matched {
				t.Fatalf("未收到标准输入关闭通知：%v", v.Events)
			}
			if c.phase == run.Passed && (v.Stage != "release" || !(v.Matched || *v.Failure == "incomplete")) {
				t.Fatalf("对端未确认完整列举：%s %v", v.Stage, v.Events)
			}
			if c.phase != run.Passed && (v.Matched || row.Problem == nil || row.Tools != nil) {
				t.Fatalf("失败行应只带问题：%+v，对端 %s %v", row, v.Stage, v.Events)
			}
			if c.stage != "" && (v.Stage != c.stage || v.Failure == nil || *v.Failure != c.failure) {
				t.Fatalf("对端判定 = %s %v", v.Stage, v.Events)
			}
		})
	}
}
