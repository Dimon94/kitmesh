// Package run 冻结 M05（#304）面板一轮连接测试的公开合同。
//
// Run 是面板持有的内存值，按轮次、稳定 ID 和所见 Version 归属结果。
// 本包只含签名与拒绝桩：未实现行为明确失败，不能得到通过或已释放。
// 行为与面板接线由后续票在 #305 共享接入后完成。
package run

import (
	"errors"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

// ErrNotImplemented 标记尚未实现的拒绝桩。
var ErrNotImplemented = errors.New("M05 连接测试尚未实现")

// Target 携带清单所见的 Server 与 Version，开始时据此重读比对。
type Target struct {
	Server  mcp.LocalServer
	Version uint64
}

// Selection 为 All 时 Targets 是库中有序全集，否则只含所选一项。
type Selection struct {
	All     bool
	Targets []Target
}

type Phase string

const (
	Idle     Phase = "idle"
	Queued   Phase = "queued"
	Running  Phase = "running"
	Passed   Phase = "passed"
	Failed   Phase = "failed"
	Auth     Phase = "auth"
	Stopping Phase = "stopping"
	Cleaning Phase = "cleaning"
	Blocked  Phase = "blocked"
	Canceled Phase = "canceled"
)

// Row 只在 Passed 时带 Tools，Failed 或 Auth 时带 Problem，Blocked 时带 Cleanup。
type Row struct {
	Target  Target
	Phase   Phase
	Tools   []transport.Tool
	Problem *transport.Failure
	Cleanup *transport.Cleanup
}

type Run struct{}

func (r *Run) Start(shown Selection) error { return ErrNotImplemented }

func (r *Run) Cancel() { panic(ErrNotImplemented) }

func (r *Run) CheckRelease(id string) error { return ErrNotImplemented }

// Done 在排队已撤销且全部已启动项释放后关闭。拒绝桩返回永不关闭的 nil 通道。
func (r *Run) Done() <-chan struct{} { return nil }

func (r *Run) Rows() []Row { return nil }
