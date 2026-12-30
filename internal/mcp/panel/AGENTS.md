# 主窗口 MCP 分区

在主窗口内容列中调用 `ViewWith(loc, ctrl)`，与技能页共用个人目录；独立夹具或单测可继续调用 `View(loc)`。窗口、顶栏与分区导航由应用入口维护，通过 `Controller` 同步搜索、总数、刷新、新建与切离回收。面板仅在用户显式点击「测试连接」或「刷新工具」时经 `run.Run` 发起只读短会话，不记录输入、展开值或回执。

- `controller.go` 导出 `Controller`（`Query`、`Count`、`Reloading`）与 `NewController`、`Reload`、`OpenCreate`、`Leave`、`Shutdown`。`OpenCreate` 内部守卫刷新、待办与全局不可读状态；`Leave` 取消在途登录和连接测试。退出时在界面线程调用 `Shutdown()`，停止接收写入，取消连接测试，等待所有已提交写入完成。写入在投递界面结果前释放退出屏障，卸载不取消排队写入。
- `async.go` 在后台刷新和提交。Controller 跨切页串行执行写入与来源扫描。刷新保留列表和搜索词，禁用写入。同一服务器、新建表单或导入来源只接受一笔在途写入。失败重新读盘。表单校验和陈旧提交保留编辑输入；仅本次交付产生待办后关闭编辑器，其他窗口持锁并留下待办时保留草稿，回到列表处理重试或取消。结果经 `Context.Post` 发布，旧刷新和卸载后的回调不更新界面。重新挂载等队列完成后读盘并接收未显示的失败。显式刷新和写入的结果在界面线程经 `Context.Announce` 播报。过期、退出和卸载后的结果不播报。
- `motion.go` 接入 `internal/uimotion`。每个等待位置在卸载时关闭 Waiter。`Controller.Reloading` 驱动顶栏刷新图标，写入守卫使用实际在途状态。首屏等待显示六行骨架。分配、暂停和保存只替换对应按钮的内容，保留按钮节点和键盘焦点。保存成功关闭弹窗后焦点回到原编辑入口。切页后完成的写入在返回后短暂显示成功提示，失败原因保留到重新核对或处理。
- `panel.go` 的 `New` 接收 Library。`Submit` 仅接受一项变更或处理动作，`Reload` 只读。
- `view.go` 按 B1 紧凑卡片渲染每台服务器：首字母图标、名称、单行副标题（`本机命令` / `远程地址 · HTTP` / `远程地址 · SSE`，异常/暂停/待办紧跟 ` · <状态>`）、右侧 4 个宿主图标切换按钮（`mcp-assign-<id>-<host>`）与详情箭头（`mcp-edit-<id>`）。待办、行级冲突与上次写入恢复条仅在需要时展示。按稳定 ID 保留行，增删使用行过渡，搜索直接切换可见性。
- `hosts.go` 按 Claude Code、Codex、Pi、Antigravity 顺序展示图标与配置读回。`icons/` 的宿主 PNG 按名称、灰度和反色组合只解码一次。四个 SVG 取自 repo://KitMesh/Assets.xcassets/ 的宿主标志。
- `editor.go` 承载服务器详情与编辑：顶部提供暂停/启用开关（`mcp-enable-<id>`），内嵌按需连接测试与只读工具清单区块（复用 `run.Run`），新建态提供「从已有配置导入」入口（`import.go`，复用 `library.NewDiscovery` 与 `SourceLibrary.Import`）。保存编辑与确认移除都提交原登记。校验失败时，表单恢复可用后将焦点移到出错字段一次。
- `input.go` 用原生分段控件切换本地命令、HTTP 与旧版 SSE。表单内暂存两组字段，HTTP 与 SSE 共用地址和请求头。切换编辑方式交给 `definition.Convert`，只保留当前分支。校验失败时定位出错字段或 JSON 中的出错位置。
- `lifecycle_test.go` 验证退出时排队写入落盘、拒绝新写入、等待期间的键盘焦点与读屏播报。
- `motion_test.go` 用虚拟时间检查防闪烁、读屏状态、固定尺寸、切页提示、卸载回收及减少动态效果。
- `async_test.go` 用受控时钟与隔离资源库验证写入顺序、切页、过期结果、输入保留及并发图标解码。
- `view_test.go` 用 MyGo 测试器操作真实面板和隔离个人目录。运行 `go test -race -count=1 ./internal/mcp/panel ./internal/mcp`。

## #322 共享路由

- `view.go` 首次挂载复用 Controller 持有的 Router，用同一组个人目录组装 `library.NewWithRouter`。Controller 持有监听，切页不关闭。独立 View 卸载或主窗口调用 `Shutdown` 时，先取消上游，再等已提交的启动和写入结束，最后关闭监听。
- `route.go` 从后台读回的 `Router.Endpoint` 和 `Snapshot.RouteHosts` 生成 44px 状态条与管理弹窗。端口停止监听后可改。宿主行固定 48px，等待时显示接入或断开方向。恢复区按核实结果列出已生效宿主。列表按分配、直连设置与实际监听显示路由说明。接入、断开和改名提交 `SetRoute` 与 `BeforeRoute`。冲突保留输入。复制配置按宿主分段，复制地址使用实际入口。重新检查和保留现场都只读，后者关闭弹窗，未核实徽标保留。
- `async.go` 把涉及监听的刷新与写入放在同一队列。先在登记锁外启动，再保存。部分完成后按磁盘登记核对监听。管理弹窗与 `editor.go` 的单项直连共用服务器写入守卫，以 `SetServerRoute` 保留 KeepAlive。
- `editor_lock_test.go` 用真实登记锁验证保存失败保留输入。`route_test.go` 用 MyGo Tester、临时个人目录和回环端口验证四端接入、复制、冲突改名、部分完成、恢复、单项直连与退出重开。`lifecycle_test.go` 用虚拟时间验证等待期间防重入、焦点和构建期零信号写入。
- `controller.go` 的 `StartRoute(loc personal.Locations)` 供应用启动调用。与首次挂载共用同一实例和队列。在锁内检查退出状态并登记工作，后台只读。登记开启才监听。启动失败留给首次挂载展示。无需打开窗口即可退出。
- `route.go` 在待核实宿主旁提供「按当前文件断开」。确认后仅提交该宿主的断开请求，不带入未保存的名称或端口。`route_test.go` 验证无关外改保留、入口外改拒绝和上游阻塞时退出。`lifecycle_test.go` 验证托盘监听、挂载与退出顺序。

## HTTP 登录与退出

- `view.go` 和 `async.go` 在后台读回登记时用同一资源库的 `OAuthSession` 读取本机登录状态。列表徽标和详情共用读回结果。按服务器 ID、地址和 Client ID 比较采样序号，旧回执只跳过已更新的目标。钥匙串不可用时可重新检查。改源、关闭认证和删除后的清理提示取自 `Snapshot.OAuthCleanup`。
- `editor.go` 和 `input.go` 只在 HTTP 表单展示认证方式。先保存地址、认证开关和公开的 Client ID，再登录。Client ID 留空使用动态注册。密钥仅从密码框传入本次登录，提交时清空，不进入草稿和登记。自有客户端重登时按需重新输入，公有客户端可留空。
- `oauth.go` 通过 MyGo 的 `OpenURLThen` 打开授权页。等待浏览器时只占用当前服务器，离页、卸载和退出时取消登录。列表和详情在等待期间显示「等待浏览器授权…」。重试清除上一次取消提示。退出登录通过后台队列调用 `Router.Logout`，分别提示本机退出、远端撤销和上游连接清理结果。操作结束按本地记录更新状态，远端撤销失败单独提示。
- `oauth_test.go` 用 MyGo Tester、临时目录、合成回环服务与隔离存储验证登录、取消、旧刷新、滚动访问客户端字段、密钥遮蔽、面板退出关闭真实回环连接与重登。运行 `go test -race -count=1 ./internal/mcp/panel -run '^TestOAuthPanel(Logout)?$'`。

## 工具策略

- `editor.go` 在已有服务器的「连接与认证」与「工具策略」之间切换。两个页面分别保存。策略复用当前登记版本、服务器写队列和固定宽度等待按钮。失败保留输入。
- `tools.go` 用已保存的连接和本机 OAuth 会话在后台刷新原始清单。只列举，不调用。切离和关闭取消刷新。`view.go` 仅在本次挂载内按服务器 ID、定义与认证设置复用清单，展示工具计数和参数变化。`route.go` 按分配、接入核实和监听状态提示直连限制。
- `tool_draft.go` 按原工具名保留跨页草稿，每页八项。清除删除对应默认值键，空文本和 false 可单独保存。客户端名候选仅取声明且兼容四个宿主名的字段。保存用 `SetToolPolicy` 整体提交策略与本次原始 schema，资源库负责校验。错误不回显值。
- `tools_test.go` 经 MyGo Tester、合成 stdio 服务和两个本机路由入口验证策略保存、拒绝、刷新、分页、参数变化和清除。运行 `go test -race -count=1 ./internal/mcp/panel ./internal/mcp/library ./internal/mcp/router -run '^TestM09'`。
