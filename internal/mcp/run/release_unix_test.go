//go:build unix

package run_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

// lockedPeer 是只列举的合成 stdio MCP 服务：在隔离工作目录留下只读子目录，使目录回收受阻，
// 并把该目录写到测试指定的位置，供测试解锁。
const lockedPeer = `
import json, os, sys
locked = os.path.abspath("locked")
os.mkdir(locked)
open(os.path.join(locked, "held"), "w").close()
os.chmod(locked, 0o500)
open(sys.argv[1], "w").write(locked)
for line in sys.stdin:
    m = json.loads(line)
    if "id" not in m:
        continue
    if m["method"] == "initialize":
        r = {"protocolVersion": "2025-06-18", "capabilities": {"tools": {}}, "serverInfo": {"name": "locked", "version": "1"}}
    else:
        r = {"tools": [{"name": "search", "inputSchema": {"type": "object"}}]}
    print(json.dumps({"jsonrpc": "2.0", "id": m["id"], "result": r}), flush=True)
`

// TestM05RunCheckRelease 核对 R4（S11）：经真实 transport.Open，清理受阻的行停在受阻并占名额；
// CheckRelease 只用原凭据重查，未释放返回同一凭据且不重连；解锁后提交原结果并结束本轮。
func TestM05RunCheckRelease(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("缺少 python3，无法启动合成服务")
	}
	report := filepath.Join(t.TempDir(), "locked")
	d := definition.Definition{Name: "locked", Link: definition.Stdio{Command: python, Args: []string{"-I", "-B", "-c", lockedPeer, report}}}
	e := mcp.Entry{Version: 1, Server: mcp.LocalServer{ID: "locked", Definition: d, Enabled: true}}
	opens := 0
	open := func(ctx context.Context, d definition.Definition, lookup func(string) (string, bool)) (transport.Session, error) {
		opens++
		return transport.Open(ctx, d, lookup)
	}
	r := run.New(func() (mcp.Snapshot, error) { return mcp.Snapshot{Entries: []mcp.Entry{e}}, nil }, open, os.LookupEnv)
	if err := r.CheckRelease("locked"); !errors.Is(err, run.ErrNotBlocked) {
		t.Fatalf("未受阻时 CheckRelease = %v", err)
	}
	if err := r.Start(run.Selection{All: true, Targets: []run.Target{{Server: e.Server, Version: 1}}}); err != nil {
		t.Fatal(err)
	}
	row := eventually(t, r, "locked", run.Blocked)
	if row.Cleanup == nil || !strings.Contains(strings.Join(row.Cleanup.Resources, ","), transport.ResourceDirectory) {
		t.Fatalf("受阻行应带目录清理凭据：%+v", row)
	}
	err = r.CheckRelease("locked")
	var c *transport.Cleanup
	if !errors.As(err, &c) || c != row.Cleanup {
		t.Fatalf("未释放时应返回原凭据：%v", err)
	}
	select {
	case <-r.Done():
		t.Fatal("受阻项未释放前不得结束本轮")
	case <-time.After(50 * time.Millisecond):
	}
	locked, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(string(locked), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := r.CheckRelease("locked"); err != nil {
		t.Fatalf("解锁后 CheckRelease = %v", err)
	}
	done(t, r)
	row = r.Rows()[0]
	if row.Phase != run.Passed || len(row.Tools) != 1 || row.Cleanup != nil || opens != 1 {
		t.Fatalf("释放后 = %+v，打开 %d 次", row, opens)
	}
	if _, err := os.Stat(string(locked)); !os.IsNotExist(err) {
		t.Fatalf("隔离目录应已删除：%v", err)
	}
}
