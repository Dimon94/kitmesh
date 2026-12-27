# 主窗口 MCP 分区

在主窗口内容列中调用 `View(loc)`，与技能页共用个人目录。窗口和分区导航由应用入口维护。面板不启动命令，不记录输入、展开值或回执。

- `panel.go` 的 `New` 接收 Library。`Submit` 仅接受一项变更或处理动作，`Reload` 只读。
- `view.go` 从快照展示数量、分配、总开关和配置读回。分配控件用服务器 ID 和宿主定位。行内操作提交该行所见的登记，登记变化时提示重新核对。待办只展示 Library 允许的动作。重试、补记与保留现场使用该宿主的子操作 ID。取消和恢复使用整笔 ID。待办期间隐藏恢复，暂停或移除未完成时标明残留。
- `hosts.go` 按 Claude Code、Codex、Pi、Antigravity 顺序展示选择与配置读回。`icons/` 的四个 SVG 取自 repo://KitMesh/Assets.xcassets/ 的宿主标志。Codex 仅转发同名引用，Antigravity 的引用展开为 Unknown。已知无法表达的选择在提交前提示。
- `editor.go` 保留草稿和打开时的登记。添加默认选择 Claude Code，可多选或仅入库。按 repo://internal/mcp/library.go 的 `Draft.CommandLine` 规则回填命令，Windows 路径保留原有反斜杠。保存编辑与确认移除都提交原登记。取消移除回到草稿。登记已变化时提示退出编辑、重新核对并再次确认。
- `view_test.go` 用 MyGo 测试器操作真实面板和隔离个人目录。运行 `go test -v ./internal/mcp/panel/...`。签版实窗与新会话用 `python3 -BS script/verify_mcp.py run M02-S1 <证据目录> --binary <自动化主窗>`，场景至 M02-S10。用同一构建将 run 改为 readback 可回查。只验证窗口与配置时加 `--window-only`。真实调用缺证时标为 Unknown。
