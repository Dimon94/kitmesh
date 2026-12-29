package transport

import "strings"

// M05（#304）清理凭据。Open 失败时与原 Failure 经 errors.Join 一起返回，
// Close 未确认释放时返回同一凭据。无资源或已全部释放时不返回 Cleanup。
// 调用方用 errors.As 分别取 *Failure 与 *Cleanup。

// Resources 只取下列类别，不含路径、命令或请求内容。
const (
	ResourceProcessTree = "process_tree"
	ResourceStream      = "stream"
	ResourceRequest     = "request"
	ResourceDirectory   = "directory"
)

// Cleanup 列出仍占用的本地资源。Transport 确认全部释放后只关闭一次 Released。
type Cleanup struct {
	Resources []string
	Released  <-chan struct{}
}

func (c *Cleanup) Error() string {
	return "清理未完成：" + strings.Join(c.Resources, "、")
}

// Check 只核对原凭据，绝不重新连接。Released 已关闭返回 nil，否则返回凭据本身。
// 合同阶段尚未接管资源句柄，未关闭的凭据不会被本方法完成。
func (c *Cleanup) Check() error {
	select {
	case <-c.Released:
		return nil
	default:
		return c
	}
}
