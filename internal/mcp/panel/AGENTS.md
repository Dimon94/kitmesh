# 主窗口 MCP 分区

在主窗口内容列中调用 `ViewWith(loc, ctrl)`，与技能页共用个人目录；独立夹具或单测可继续调用 `View(loc)`。窗口、顶栏与分区导航由应用入口维护，通过 `Controller` 同步搜索、总数、刷新、新建与切离回收。面板仅在用户显式点击「测试连接」时经 `run.Run` 发起只读短会话，不记录输入、展开值或回执。

- `controller.go` 导出 `Controller`（`Query`、`Count`、`Reloading`）与 `NewController`、`Reload`、`OpenCreate`、`Leave`、`Shutdown`。`OpenCreate` 内部守卫刷新、待办与全局不可读状态；`Leave` 只取消并回收在途连接测试。退出时在界面线程调用 `Shutdown()`，停止接收写入，取消连接测试，等待所有已提交写入完成。写入在投递界面结果前释放退出屏障，卸载不取消排队写入。
- `async.go` 在后台刷新和提交。Controller 跨切页串行执行写入与来源扫描。刷新保留列表和搜索词，禁用写入。同一服务器、新建表单或导入来源只接受一笔在途写入。失败重新读盘，保留编辑输入。结果经 `Context.Post` 发布，旧刷新和卸载后的回调不更新界面。重新挂载等队列完成后读盘并接收未显示的失败。显式刷新和写入的结果在界面线程经 `Context.Announce` 播报。过期、退出和卸载后的结果不播报。
- `motion.go` 接入 `internal/uimotion`。每个等待位置在卸载时关闭 Waiter。`Controller.Reloading` 驱动顶栏刷新图标，写入守卫使用实际在途状态。首屏等待显示六行骨架。分配、暂停和保存只替换对应按钮的内容，保留按钮节点和键盘焦点。保存成功关闭弹窗后焦点回到原编辑入口。切页后完成的写入在返回后短暂显示成功提示，失败原因保留到重新核对或处理。
- `panel.go` 的 `New` 接收 Library。`Submit` 仅接受一项变更或处理动作，`Reload` 只读。
- `view.go` 按 B1 紧凑卡片渲染每台服务器：首字母图标、名称、单行副标题（`本机命令` / `远程地址 · HTTP` / `远程地址 · SSE`，异常/暂停/待办紧跟 ` · <状态>`）、右侧 4 个宿主图标切换按钮（`mcp-assign-<id>-<host>`）与详情箭头（`mcp-edit-<id>`）。待办、行级冲突与上次写入恢复条仅在需要时展示。按稳定 ID 保留行，增删使用行过渡，搜索直接切换可见性。
- `hosts.go` 按 Claude Code、Codex、Pi、Antigravity 顺序展示图标与配置读回。`icons/` 的宿主 PNG 按名称、灰度和反色组合只解码一次。四个 SVG 取自 repo://KitMesh/Assets.xcassets/ 的宿主标志。
- `editor.go` 承载服务器详情与编辑：顶部提供暂停/启用开关（`mcp-enable-<id>`），内嵌按需连接测试与只读工具清单区块（复用 `run.Run`），新建态提供「从已有配置导入」入口（`import.go`，复用 `library.NewDiscovery` 与 `SourceLibrary.Import`）。保存编辑与确认移除都提交原登记。
- `input.go` 用原生分段控件切换本地命令、HTTP 与旧版 SSE。表单内暂存两组字段，HTTP 与 SSE 共用地址和请求头。切换编辑方式交给 `definition.Convert`，只保留当前分支。校验失败将焦点移到原字段或 JSON 中的出错位置。
- `lifecycle_test.go` 验证退出时排队写入落盘、拒绝新写入、等待期间的键盘焦点与读屏播报。
- `motion_test.go` 用虚拟时间检查防闪烁、读屏状态、固定尺寸、切页提示、卸载回收及减少动态效果。
- `async_test.go` 用受控时钟与隔离资源库验证写入顺序、切页、过期结果、输入保留及并发图标解码。
- `view_test.go` 用 MyGo 测试器操作真实面板和隔离个人目录。运行 `go test -race -count=1 ./internal/mcp/panel ./internal/mcp`。
