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
	check     func()
}

func (c *Cleanup) Error() string {
	return "清理未完成：" + strings.Join(c.Resources, "、")
}

// Check 只用原凭据持有的句柄重试未完成的清理，绝不重新连接。
// Released 已关闭返回 nil，否则返回凭据本身。
func (c *Cleanup) Check() error {
	if c.check != nil {
		c.check()
	}
	select {
	case <-c.Released:
		return nil
	default:
		return c
	}
}
