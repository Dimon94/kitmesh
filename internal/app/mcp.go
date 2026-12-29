package app

import "github.com/Dimon94/kitmesh/internal/mcp/run"

// M05（#304）窗口外的回收责任。App 先经 HoldMCP 登记当前 Run 的取消和等待句柄，
// 登记成功后面板才可派发。切离 MCP、托盘隐藏或实际关窗时调用 LeaveMCP，
// 正常退出在 TerminateInFlight 路径调用 LeaveMCP 后等待 WaitMCP。
// 当前均为拒绝桩，接线归 #305 之后的 M05 单一写者。

func (a *App) HoldMCP(r *run.Run) error { return run.ErrNotImplemented }

func (a *App) LeaveMCP() { panic(run.ErrNotImplemented) }

// WaitMCP 在 Run.Done 关闭后返回 nil。受阻时返回未释放类别。
func (a *App) WaitMCP() error { return run.ErrNotImplemented }
