package panel

import (
	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/run"
)

var _ mcp.NewPanel = New

type panel struct {
	library mcp.Library
	run     *run.Run
}

func New(library mcp.Library) mcp.Panel {
	p, _ := Open(library)
	return p
}

// Reload 与 Submit 成功读回后交给本轮测试，撤掉定义已变或已移除的旧行。
func (p panel) Reload() (mcp.Snapshot, error) { return p.synced(p.library.Read()) }

func (p panel) Submit(a mcp.Action) (mcp.Snapshot, error) {
	switch {
	case a.Change != nil && a.Resolution == nil:
		return p.synced(p.library.Save(*a.Change))
	case a.Change == nil && a.Resolution != nil:
		return p.synced(p.library.Resolve(*a.Resolution))
	default:
		return mcp.Snapshot{}, &mcp.Failure{Code: mcp.InvalidField, Reason: "未能确定要提交的操作。", Remedy: "请一次只提交一项操作。"}
	}
}
