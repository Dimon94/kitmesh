package panel

import (
	"os"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

// Open 组装面板与它独占的本轮测试。Run.Start 经同一面板的 Reload 读取资源库；
// 变量只在用户开始后、本项执行时从进程环境查询。
func Open(library mcp.Library) (mcp.Panel, *run.Run) {
	p := panel{library: library}
	p.run = run.New(p.Reload, transport.Open, os.LookupEnv)
	return p, p.run
}

func (p panel) synced(s mcp.Snapshot, err error) (mcp.Snapshot, error) {
	if err == nil {
		p.run.Sync(s.Entries)
	}
	return s, err
}
