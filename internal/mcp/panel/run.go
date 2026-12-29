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
	// Start 自己在锁内提交读回，避免旧快照经 Sync 抢先覆盖期间的更新。
	reader := panel{library: library}
	r := run.New(reader.Reload, transport.Open, os.LookupEnv)
	return panel{library: library, run: r}, r
}

func (p panel) synced(s mcp.Snapshot, err error) (mcp.Snapshot, error) {
	if err == nil && p.run != nil {
		p.run.Sync(s.Entries)
	}
	return s, err
}
