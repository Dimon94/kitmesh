# 主窗口 MCP 分区

在主窗口内容列中调用 `View(loc)`，与技能页共用个人目录。窗口和分区导航由应用入口维护。面板不启动命令，不记录输入、展开值或回执。

- `panel.go` 的 `New` 接收 Library。`Submit` 仅接受一项变更或处理动作，`Reload` 只读。
- `sources.go` 的 `NewSources(loc)` 为每个窗口绑定 Discovery 和同一资源库。进入「Agent 中已有」或重扫时只读四端个人来源，清空旧选择。确认仅传本轮选择标识，逐组调用 Import。单组失证继续，登记故障停止。反馈保留原结果和 ID，Reload 只刷新资源库。
- `sources_darwin_test.go` 用 MyGo 测试器核对取消、重扫、登记故障、失证与重复确认。`testdata/codex.go` 仅回放合成查询，供测试和 M04-S1 至 M04-S10 实窗旅程共用。实窗 run 与 readback 沿用下方命令，合成结果不证明真实宿主能力。
- `view.go` 默认打开「资源库中」。从快照展示数量、分配、总开关和配置读回。分配控件用服务器 ID 和宿主定位。行内操作提交该行所见的登记，登记变化时提示重新核对。待办只展示 Library 允许的动作。重试、补记与保留现场使用该宿主的子操作 ID。取消和恢复使用整笔 ID。待办期间隐藏恢复，暂停或移除未完成时标明残留。
- `hosts.go` 按 Claude Code、Codex、Pi、Antigravity 顺序展示选择与配置读回。`icons/` 的四个 SVG 取自 repo://KitMesh/Assets.xcassets/ 的宿主标志。Codex 仅转发同名引用，Antigravity 的引用展开为 Unknown。已知无法表达的选择在提交前提示。
- `editor.go` 保留草稿和打开时的登记。添加默认选择 Claude Code，可多选或仅入库。编辑时只读显示分配。用 `definition.Render` 回填，无法用表单表示的定义直接打开 JSON。转换失败留在原输入方式。保存直接提交当前 `Draft.Input`。保存编辑与确认移除都提交原登记。取消移除回到草稿。登记已变化时提示退出编辑、重新核对并再次确认。
- `input.go` 用原生分段控件切换本地命令、HTTP 与旧版 SSE。表单内暂存两组字段，HTTP 与 SSE 共用地址和请求头。切换编辑方式交给 `definition.Convert`，只保留当前分支。校验失败将焦点移到原字段或 JSON 中的出错位置。
- `view_test.go` 用 MyGo 测试器操作真实面板和隔离个人目录。运行 `go test -v ./internal/mcp/panel/...`。签版实窗与新会话用 `python3 -BS script/verify_mcp.py run M02-S1 <证据目录> --binary <自动化主窗>`，场景至 M02-S10。用同一构建将 run 改为 readback 可回查。只验证窗口与配置时加 `--window-only`。真实调用缺证时标为 Unknown。

M03-S1 至 M03-S8 复用同一实窗和读回命令。repo://script/mcp/m03/SCENARIOS.md 区分窗口、Go 短会话和独立 Claude Code 新会话证据。
