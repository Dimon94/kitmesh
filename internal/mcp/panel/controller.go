package panel

import (
	"context"
	"sync"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/mcp/router"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/egoist/mygo/ui"
)

// Controller 对接主窗口顶栏与 MCP 面板。
// Query 绑定顶栏搜索框，Count 同步服务器总数。
// Reloading 只表示等待控件可见，含延迟显现与最短停留。
// Reload、OpenCreate、Leave 由主窗口在对应顶栏动作或切离窗口时调用。
type Controller struct {
	Query     *ui.Signal[string]
	Count     *ui.Signal[int]
	Reloading *ui.Signal[bool]

	leaveSeq     uint64
	toastPending bool
	toastUntil   time.Time

	router      mcp.Router
	cancelRoute context.CancelFunc
	startupErr  *mcp.Failure
	writes      sync.WaitGroup
	closed      bool
	onStop      func()
	tail        <-chan struct{}
	mu          sync.Mutex
	unreported  map[string]*mcp.Failure
	onReload    func()
	onCreate    func()
	onLeave     func()
}

// NewController 创建一个新的顶栏对接控制器。
func NewController() *Controller {
	return &Controller{
		Query:     ui.NewSignal(""),
		Count:     ui.NewSignal(0),
		Reloading: ui.NewSignal(false),
	}
}

func (c *Controller) ensure() {
	if c.Reloading == nil {
		c.Reloading = ui.NewSignal(false)
	}
	if c.Query == nil {
		c.Query = ui.NewSignal("")
	}
	if c.Count == nil {
		c.Count = ui.NewSignal(0)
	}
}

func (c *Controller) bind(reload, create, leave, stop func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onReload = reload
	c.onCreate = create
	c.onLeave = leave
	c.onStop = stop
}

// Reload 在后台重新核对个人目录与资源库（不启动服务器）。
func (c *Controller) Reload() {
	c.mu.Lock()
	fn := c.onReload
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// OpenCreate 打开新建服务器表单；刷新中、存在待办或全局不可读时静默守卫。
func (c *Controller) OpenCreate() {
	c.mu.Lock()
	fn := c.onCreate
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// Leave 在切离 MCP 页签、隐藏或关闭窗口时回收在途连接测试。已提交的写入继续执行。
func (c *Controller) Leave() {
	c.mu.Lock()
	c.leaveSeq++
	fn := c.onLeave
	c.mu.Unlock()
	if fn != nil {
		fn()
	}
}

// StartRoute 与首次挂载共用一个 Router。登记和入队在锁内完成，后台只读，不依赖窗口。
func (c *Controller) StartRoute(loc personal.Locations) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.router != nil {
		return
	}
	reader := c.initRouter(loc, projection.New(loc))
	c.writes.Add(1)
	c.enqueue(func() {
		defer c.writes.Done()
		snapshot, err := reader.Read()
		if err != nil {
			c.startupErr = routeFailure(snapshot.Route, err)
			return
		}
		if snapshot.Route.On {
			c.startupErr = c.startRoute(snapshot.Route)
		}
	})
}

// 调用方持有 mu。生命周期覆盖托盘和所有挂载。
func (c *Controller) initRouter(loc personal.Locations, p mcp.Projection) mcp.Library {
	reader := library.New(loc, p)
	ctx, cancel := context.WithCancel(context.Background())
	c.cancelRoute = cancel
	c.router = router.NewWithContext(ctx, reader, transport.OpenRouted)
	return reader
}

// Shutdown 拒绝新写入并取消上游，等已提交的本地写入和启动完成，再释放监听端口。
// 可在界面线程同步调用。写入完成不依赖界面事件循环。
func (c *Controller) Shutdown() {
	c.mu.Lock()
	c.closed = true
	stop := c.onStop
	cancel := c.cancelRoute
	c.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if stop != nil {
		stop()
	}
	c.writes.Wait()
	if c.router != nil {
		_ = c.router.Stop()
	}
}
