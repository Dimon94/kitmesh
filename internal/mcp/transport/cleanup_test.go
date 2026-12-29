package transport_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

// #282 的 Open 与 Session 原签名保持不变。
var (
	_ func(context.Context, definition.Definition, func(string) (string, bool)) (transport.Session, error) = transport.Open
	_ func(transport.Session, context.Context) ([]transport.Tool, error)                                   = transport.Session.ListTools
	_ func(transport.Session, context.Context, string, json.RawMessage) (transport.ToolResult, error)      = transport.Session.CallTool
	_ func(transport.Session) error                                                                        = transport.Session.Close
	_ func(*transport.Cleanup) error                                                                       = (*transport.Cleanup).Check
	_ error                                                                                                = (*transport.Cleanup)(nil)
)

func TestM05CleanupContract(t *testing.T) {
	blocked := &transport.Cleanup{
		Resources: []string{transport.ResourceProcessTree, transport.ResourceDirectory},
		Released:  make(chan struct{}),
	}
	opened := errors.Join(&transport.Failure{Stage: transport.StageInitialize, Category: transport.ProtocolError}, blocked)

	var problem *transport.Failure
	var cleanup *transport.Cleanup
	if !errors.As(opened, &problem) || problem.Category != transport.ProtocolError || problem.Stage != transport.StageInitialize {
		t.Fatalf("原 Failure 未保留：%v", opened)
	}
	if !errors.As(opened, &cleanup) || cleanup != blocked {
		t.Fatalf("清理凭据未保留：%v", opened)
	}
	if got := cleanup.Error(); got != "清理未完成：process_tree、directory" {
		t.Fatalf("Error() = %q", got)
	}

	err := cleanup.Check()
	var still *transport.Cleanup
	if !errors.As(err, &still) || still != blocked {
		t.Fatalf("受阻凭据 Check() = %v，应返回原凭据", err)
	}

	unset := &transport.Cleanup{Resources: []string{transport.ResourceStream}}
	if unset.Check() == nil {
		t.Fatal("没有释放事件的凭据不能报告已释放")
	}

	done := make(chan struct{})
	close(done)
	released := &transport.Cleanup{Resources: []string{transport.ResourceRequest}, Released: done}
	if err := released.Check(); err != nil {
		t.Fatalf("已释放凭据 Check() = %v", err)
	}
}
