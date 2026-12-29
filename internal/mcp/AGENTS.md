# MCP 资源库四宿主共享合同

`library.go` 定义登记、草稿、逐宿主事实与交付。`projection.go` 定义个人目标、归属、回执和宿主格式合同。共享包复用 `personal` 的宿主类型和 `definition` 的定义与草稿类型。构造只接线，用 `var _ mcp.NewProjection = New` 等赋值核对签名。面板用同一份 `personal.Locations` 组装 `panel.New(library.New(loc, projection.New(loc)))`。

## 实现票各自拥有写入范围

| 票 | 独占路径 | 入口与写入责任 |
| --- | --- | --- |
| #284 | 本目录的 `library.go`、`projection.go`、`contract_test.go` 和本文件 | 共享合同和隔离拒绝桩。下游调用仅迁移签名与夹具。 |
| #285 | `internal/mcp/projection/` 及其测试 | `Inspect`、`Apply`、`RestoreLastWrite` 和内部 `HostProfile`。只写注入的个人配置目标及 `ConfigDir/com.dimon.kitmesh/mcp/projection/` 下按宿主隔离的阶段、单槽和回执。 |
| #286 | `internal/mcp/library/` 及其测试 | `Save`、`Read`、`Resolve`。只写 `ConfigDir/com.dimon.kitmesh/mcp/library/` 的定义、版本、待办和关联登记。 |
| #289 | `internal/mcp/panel/`、`script/mcp/`、`script/verify_mcp.py`，以及愿景、词表和系统地图的相关段 | `Submit`、`Reload`、草稿、确认和隔离验收。公共窗口与导航归 #193。 |
| #311 | `internal/mcp/run/`、`internal/mcp/transport/cleanup.go`、`internal/app/mcp.go`、`script/mcp/m05/` 及其测试 | M05 连接测试合同与拒绝桩：`Run`、`Cleanup`、`HoldMCP`、`LeaveMCP`、`WaitMCP`。零进程、零网络、零个人配置读写。场景索引见 `script/mcp/m05/SCENARIOS.md`。 |
| #287 | 共享登记和草稿、`server_record.go`、`host_definition.go`、`internal/mcp/library/` 与相关合同 | 保存同一份类型化定义并读回旧登记。调用点按新类型接线。个人配置新编码归 #288，编辑体验与共用旅程归 #290。 |

Library 与 Projection 分别依赖共享合同，可独立实现。面板只经 Library 操作。四个 Agent Host 使用 `personal.Host` 的 `claude`、`codex`、`pi`、`antigravity`。旧登记中顶层 `Unverified` 的兼容读回归 #286。

## 登记、配置读回与实际调用分别核对

1. `LocalServer` 的稳定 ID、定义、总开关和分配集合各有含义。新增由 `Draft.Assigned` 提交零个或多个宿主。编辑携带打开时所见的 `Before`，保留 ID、分配和开关。单独分配和撤回用 `Change.Host`。Library 在登记锁内核对所见版本、定义及各宿主未核实标记，失配返回 `RegistrationChanged`，零新待办和宿主写入。空分配表合法，缺失或 null 拒读。
2. `Entry.Hosts` 表达配置读回和未核实状态。`Pending.Hosts` 按宿主关联 `Delivery.Target.Operation`、写入证据、失败和允许动作。Library 先持久化意图和子操作，再按 Claude Code、Codex、Pi、Antigravity 顺序只交付实际变化。逐项重试、补记和保留现场用 `Resolution.Host` 与子操作。整笔取消用待办的关联操作，只在全部未写且原态已核实后允许。部分成功保留已证结果，重开零重放。
3. `Apply` 的目标指向原键或已核实空位，空 `Desired` 表示撤除。每份实际替换的回执绑定子操作、服务器、个人目标、写后文件身份与摘要，或已证移除。普通归属只授权操作已证入口。普通 `Inspect` 省略操作，查写入证据时传原请求及原操作。已证 `Written` 才能补记，`NotWritten` 才能考虑重试，缺证返回 `WriteUnknown`。失败带非空错误和可用结果，不输出命令原文、展开值、单槽或回执。
4. 恢复以 `LastWrite.Operation` 发起整笔操作，`LastWrite.Targets` 指向各宿主原写入请求。Library 先核对登记版本和名称空位，再逐项调用 `Inspect`。保留原请求目标，将 `Operation` 替换为 `OperationID{RestoreOf: 本宿主原写入的子操作 ID}`，此时 `ID` 为空。Projection 只读核对该宿主的原回执、单槽与现场，`Written` 和 nil 错误表示原写入可恢复。任一目标不符时，整笔零写。通过后为每个宿主以新 ID 及该宿主核对过的 `RestoreOf` 调用 `RestoreLastWrite(host, op)`，替换前再次核对。恢复前核对不得落盘阶段，也不得报告恢复已执行。
5. `HostProfile.Inspect` 与 `Merge` 处理宿主文档，Projection 保全原件并按宿主选择个人入口。仅启用且已分配需要入口。Claude Code 用 `Home/.claude.json` 顶层 `mcpServers`，沿用原引用。Codex 用 `Home/.codex/config.toml` 的 `mcp_servers`，只支持同名转发。Pi 用 `Home/.pi/agent/mcp.json` 的 `mcpServers`，保留异名引用。Antigravity 用 `Home/.gemini/config/mcp_config.json` 的 `mcpServers`，只接收无引用的本地命令。Codex 与 Pi 的个人目录覆盖按签版由 #285 接线。未知宿主和无法表达的定义明确拒绝。真实调用由 #289 用隔离新会话验证。
6. `Draft.Input` 接收一个表单或单定义 JSON，经 `definition.Parse` 形成 `LocalServer.Definition`。新增分配仍从可信的 `Draft.Assigned` 取得，编辑只替换定义。登记、待办和上次写入共用同一编码，读回旧 stdio 原字段。新登记只持有一个连接分支。读回旧文件时不落盘。
7. Library 在持久化交付意图前检查全部受影响宿主的表达能力，报告具体宿主和字段。备注、扩展和暂停中编辑只写登记，保留上次宿主写入。交付只携带受管字段。#287 用受控 Projection 验证 Claude Code 的 HTTP、SSE 和显式超时。当前个人配置编码遇到这些字段会拒绝，等 #288 接手新编码与真实调用。

## S1–S10 公开入口索引

| 场景 | #286 Library | #285 Projection | #289 Panel 与验收 |
| --- | --- | --- | --- |
| S1 同一旧定义供四端使用 | `Save`、`Read` 核对同 ID 与参数 | `Apply`、`Inspect` 核对逐端唯一入口 | `Submit`、`Reload`，四端新会话工具清单与挑战值 |
| S2 逐个撤回和重新分配 | `Save`、`Read`，全撤保留定义 | `Apply` 撤除目标，保留其他文件 | `Submit`、`Reload`，其余新会话仍可调用 |
| S3 暂停中调整分配 | `Save`、`Read`，只交付当前应有入口 | `Apply` 撤除与重建 | `Submit`、`Reload`，暂停后拒绝调用 |
| S4 取消、确认与陈旧编辑 | `Save`、`Read`，只删目标且拒绝陈旧版本 | `Apply` 保全程序、邻项和项目 | `Submit` 及取消路径，确认前保留草稿 |
| S5 冲突与坏文件 | `Save`、`Resolve`，可取消或只补失败项 | `Inspect`、`Apply`，拒绝同名与损坏，保全原文 | `Submit`、`Reload`，显示原因与动作 |
| S6 漂移和外部换文件 | `Read`、`Save`、`Resolve`，仅重新核对零写 | `Inspect`、`Apply`，区分目标变化与文件变化 | `Reload`，定位受影响宿主 |
| S7 暂停或移除部分完成 | `Save`、`Read`、`Resolve`，仅重试失败宿主 | `Apply`、`Inspect`，提供逐项证据 | `Submit`、`Reload`，明示 Pi 残留和可用动作 |
| S8 中断后补记或保留现场 | `Read`、`Resolve`，仅补一次，缺证结束保留原意 | `Inspect` 拒绝错宿主、缺证与同值新文件 | `Reload`、`Submit`，只展示允许动作 |
| S9 多端改名和恢复 | `Save`、`Resolve`，先核对全体，再回退关联登记 | `Apply`、`Inspect`、`RestoreLastWrite`，精确恢复 | `Submit`、`Reload`，列明恢复影响与冲突 |
| S10 表达限制与真实调用 | `Save`、`Read`，拒绝当前宿主无法表达的提交 | `HostProfile.Inspect`、`Merge`，回读或拒绝 | 表单、`Submit`、`Reload`，分别核实配置和新会话调用 |

## #278 使用稳定 ID、逐宿主状态和待办

以下是脱敏输入与预期公开读回样例。命令 `demo-mcp`，参数 `["blue sky",""]`，无环境变量引用。

| 样例 | 输入与预期字段 |
| --- | --- |
| #206 旧登记 | `Records[0].Server` 为 `{ID:"A",Name:"demo",Command:"demo-mcp",Arguments:["blue sky",""],Enabled:true,Assignments:{"claude":{}}}`，`Version:1`。旧 `Ownership`、`Unverified`、待办与恢复槽只归 Claude Code。#286 负责兼容读取及下一次成功保存的编码。 |
| 四端读回 | `Entries[0].Server.ID == "A"`，`Enabled == true`，`Assignments` 含四端，`Hosts[host].State == Managed`。编辑定义并重开后，ID、开关和分配不变。 |
| 暂停部分完成 | 同一个 A，`Enabled == false`，分配仍为四端。其他三端 `Missing`，Pi 入口仍在。`Pending.Change` 关联原登记与意图，`Pending.Hosts[pi]` 有 `Target.Operation`、`NotWritten`、`Problem` 与 `Retry`，整笔无 `Cancel`。 |
| Pi 处理后恢复 | 重试只处理 Pi。暂停中撤回 Pi 再恢复，Pi 缺失且不在分配中，其余三端各有一个入口。#278 编辑定义时保留此分配、未核实状态、待办与恢复信息。 |

样例中的状态与操作 ID 是夹具。真实回执归 Projection 并绑定实际替换，#286 向 #278 交付验证提交、复跑命令和脱敏的 `Read` 结果。

在仓库根使用隔离 HOME、配置与工作目录运行 `go test -v ./internal/mcp -run TestIsolatedContract` 和 `go test -run '^$' ./internal/mcp/...`。前者核对四宿主签名、三种写入证据、明确拒绝、配置原文不变、应用目录空和零命令启动。场景行为与真实调用归各实现票验证。
