# 主窗口 MCP 分区

在主窗口内容列中调用 `View(loc)`，与技能页共用个人目录。窗口和分区导航由应用入口维护。只有用户核对清单并点「开始测试」后，面板才委托 Run 执行命令或访问远端。编辑、重新核对和展开工具都不连接。

- `panel.go` 的 `New` 接收 Library。`Submit` 仅接受一项变更或处理动作，`Reload` 只读。
- `run.go` 的 `Open` 为面板创建一个 Run。确认时重新读库，由 Run 比对所选范围后同步行。读失败或范围变化保留旧结果。普通读写成功后用 `Sync` 撤销过期行。
- `diagnostics.go` 展示清单、进度与行内诊断。仅在本轮活动时随窗口帧读取快照，按 Phase 显示动作。取消和清理受阻期间等待 Done。清理重查只用原凭据。销毁视图时取消本轮。
- `tools.go` 只为通过行展示纯文本工具描述和参数摘要。结果仅证明本次完整列举。禁止调用工具、持久化诊断或展示请求值。
- `diagnostics_test.go` 用 MyGo 测试器和环回对端核对确认、列举、展开、范围失效与重新核对。
- `view.go` 从快照展示数量、分配、总开关和配置读回。分配控件用服务器 ID 和宿主定位。行内操作提交该行所见的登记，登记变化时提示重新核对。待办只展示 Library 允许的动作。重试、补记与保留现场使用该宿主的子操作 ID。取消和恢复使用整笔 ID。待办期间隐藏恢复，暂停或移除未完成时标明残留。
- `hosts.go` 按 Claude Code、Codex、Pi、Antigravity 顺序展示选择与配置读回。`icons/` 的四个 SVG 取自 repo://KitMesh/Assets.xcassets/ 的宿主标志。Codex 仅转发同名引用，Antigravity 的引用展开为 Unknown。已知无法表达的选择在提交前提示。
- `editor.go` 保留草稿和打开时的登记。添加默认选择 Claude Code，可多选或仅入库。编辑时只读显示分配。用 `definition.Render` 回填，无法用表单表示的定义直接打开 JSON。转换失败留在原输入方式。保存直接提交当前 `Draft.Input`。保存编辑与确认移除都提交原登记。取消移除回到草稿。登记已变化时提示退出编辑、重新核对并再次确认。
- `input.go` 用原生分段控件切换本地命令、HTTP 与旧版 SSE。表单内暂存两组字段，HTTP 与 SSE 共用地址和请求头。切换编辑方式交给 `definition.Convert`，只保留当前分支。校验失败将焦点移到原字段或 JSON 中的出错位置。
- `view_test.go` 用 MyGo 测试器操作真实面板和隔离个人目录。运行 `go test -v ./internal/mcp/panel/...`。签版实窗与新会话用 `python3 -BS script/verify_mcp.py run M02-S1 <证据目录> --binary <自动化主窗>`，场景至 M02-S10。用同一构建将 run 改为 readback 可回查。只验证窗口与配置时加 `--window-only`。真实调用缺证时标为 Unknown。

M03-S1 至 M03-S8 复用同一实窗和读回命令。repo://script/mcp/m03/SCENARIOS.md 区分窗口、Go 短会话和独立 Claude Code 新会话证据。

M05-S1 至 S12 使用 `python3 -BS script/verify_mcp.py run M05-S1 <证据目录> --binary <自动化主窗>`，同一构建将 run 改为 readback 回查。S7 只检查同 ID 换定义和删除，窗口生命周期另验。对端缺少释放事件时保留 incomplete，不能据此证明远端释放。
