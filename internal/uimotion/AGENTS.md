# 技能和 MCP 共用的等待反馈与过渡

仅导入标准库和 MyGo。调用方持有业务状态，负责排队写操作、丢弃旧结果和固定按钮宽度。

- `motion.go` 集中定义等待时间、提示时长和过渡参数。在 MyGo 绑定内调用 `Detail.Spec()` 等方法以跟随系统偏好。退出时长为零时直接移除。减少动态效果时仅用透明度，关闭高度和位置过渡。
- `waiter.go` 为每个独立等待位置创建 `NewWaiter(ctx.Post, visible.Set)`。开始操作时保存 `done := w.Begin()`，完成或取消时调用 `done()`。重入沿用已显示的等待状态。销毁前调用 `w.Close()`。等待计时不控制业务操作的生命周期。
- `widgets.go` 提供列表和正文骨架。列表默认调用 `SkeletonRows(0)`。文字按钮用 `Spinner`，仅有图标的按钮用 `SpinnerIcon`。两者都需要可读的操作名称。
- `motion_test.go` 用虚拟时间和 MyGo 测试窗口检查等待、并发销毁、布局与读屏状态。运行 `go test -race -count=1 ./internal/uimotion/...`。
