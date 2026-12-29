package panel

import (
	"sync"

	"github.com/egoist/mygo/ui"
)

// Controller 对接主窗口顶栏与 MCP 面板。
// Query 绑定顶栏搜索框，Count 同步资源库服务器总数；
// Reload、OpenCreate、Leave 由主窗口在对应顶栏动作或切离窗口时调用。
type Controller struct {
	Query *ui.Signal[string]
	Count *ui.Signal[int]

	mu       sync.Mutex
	onReload func()
	onCreate func()
	onLeave  func()
}

// NewController 创建一个新的顶栏对接控制器。
func NewController() *Controller {
	return &Controller{
		Query: ui.NewSignal(""),
		Count: ui.NewSignal(0),
	}
}

func (c *Controller) ensure() {
	if c.Query == nil {
		c.Query = ui.NewSignal("")
	}
	if c.Count == nil {
		c.Count = ui.NewSignal(0)
	}
}

func (c *Controller) bind(reload, create, leave func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onReload = reload
	c.onCreate = create
	c.onLeave = leave
}

// Reload 触发重新核对个人目录与资源库（不启动服务器）。
func (c *Controller) Reload() {
	c.mu.Lock()
	fn := c.onReload
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// OpenCreate 打开新建服务器表单；存在待办或全局不可读时静默守卫。
func (c *Controller) OpenCreate() {
	c.mu.Lock()
	fn := c.onCreate
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// Leave 在切离 MCP 页签、隐藏或关闭窗口时回收在途连接测试。
func (c *Controller) Leave() {
	c.mu.Lock()
	fn := c.onLeave
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}
