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

## M04 扫描已有配置的来源合同

#306 在 `discovery.go` 冻结 M04 签名，基线 619f97e。新方法放在独立接口 `SourceProjection`、`Discovery`、`SourceLibrary`、`SourcePanel` 中，原 `Projection`、`Library`、`Panel` 及其实现不变。各实现票接入时把对应接口并入原实现，签名不变。

1. 逐端事实：`SourceProjection.Enumerate(AgentHost) (PersonalEntries, error)` 只读一个宿主的个人配置。`State` 区分未配置、读取失败和已列出。`PersonalEntry.Definition` 仅在可无损还原时非 nil，引用保留原文。`Digest` 只供进程内复核。`Problem` 非 nil 的行只读。
2. 复核组：`Discovery.Sources(PersonalScope) Report` 汇总并分组，`Confirm(SelectionID)` 换出本轮 `ConfirmedGroup`。组绑定范围、定义、各宿主的位置、键、来源、摘要和扫描时的同名登记 `Before`。重扫后旧选择返回错误。
3. 视图摘要：`Report` 只有 `HostRead` 和 `SourceRow`。行只含显示名、来源宿主、来源种类、传输类型、参数、引用和请求头数量、能力、原因与临时选择标识，不含原文、摘要或凭据。只有 `Importable` 行带 `Selection`。
4. 逐组结果：`SourceLibrary.Import` 与 `SourcePanel.Import` 一次一组。`Created`、`Existing` 带稳定 `ServerID` 且错误为 nil。`Rejected`、`Busy` 无 ID 并返回错误。视图只填 `ConfirmedGroup.Selection`，Panel 经 `Discovery.Confirm` 补全后交给 Library。

| 场景 | 公开入口 | 后续写者 |
| --- | --- | --- |
| S1 四端个人项与项目项 | `Discovery.Sources`、`SourcePanel.Sources`，文件与进程哨点 | #288 Enumerate，#287 Discovery，#289/#290 Panel |
| S2 Codex 个人直连仅复制定义 | `Import`、`Library.Read`、`Sources` | #287 Import，#289/#290 确认框 |
| S3 双窗口与跨进程争锁 | `Import` 返回、`Read`、登记写入计数 | #287 |
| S4 受管、漂移、管理器与插件 | `Sources`、`Projection.Inspect` | #288 来源判定，#287 分组 |
| S5 同名异参、等价名、异名同连接 | `Sources`、`Read`、各端 `Inspect` | #287 |
| S6 坏文件、缺文件与外改 | `Import`、`Panel.Reload` | #288、#287 |
| S7 引用保留与明文凭据 | `Sources`、`Read`、脱敏断言 | #288 |
| S8 待办、暂停、争议与替换失败 | `Import`、`Read`、`Inspect` | #287 |
| S9 仅入库后显式分配原键 | `Panel.Submit`、`Library.Resolve`、`Read` | #289/#290 |
| S10 缺证样本与确认前变更 | `Sources`、`Import`、`Read`、启动哨点 | #288、#287 |

`go test -v ./internal/mcp -run TestIsolatedContract` 另核对四端样本、空参数、同名引用和缺证样本经公开签名原样传递，视图类型与展示值不含命令、参数、引用、摘要和凭据，拒绝桩上的正例断言全部失败。

## M06 共享路由

1. `library.go` 定义 `RouteSettings`、`Router` 与 `NewRouter`。`library/` 用原登记锁和登记文件保存设置。旧登记默认关闭路由与厂商遥测，端口 3426，名称 kitmesh。`Save(SetRoute)` 核对 `BeforeRoute`，四宿主共享路由使用专用编码。`Save(SetServerRoute)` 核对 `Before`，按稳定 ID 更新 `Direct` 和 `KeepAlive`。`server_record.go` 负责读写这两个字段。连接意图不证明宿主交付成功，分组交付由 Projection 核实。
2. `router.New(library, transport.OpenRouted)` 只接线。`Start` 读取登记，只绑定 127.0.0.1 的指定端口。占用时返回错误，不另选端口。`Endpoint` 返回四个宿主各自的固定路径。接入 Router 的 Library 在保存后调用 `Reload(snapshot)`。关闭总路由或退出应用时调用 `Stop`，等全部上游释放。`transport.Open` 仍隔离面板检查。只有 `OpenRouted` 继承用户环境和登录 shell 路径。
3. `router/guard.go` 检查来源地址、Host、转发头、Origin 与 Sec-Fetch-Site。单独的 Sec-Fetch-Mode 放行。**已接受的边界**：入口没有令牌，同一系统用户下的其他程序可以冒用任一宿主入口，列举和调用其获配工具，也可以抢占端口冒充路由。端口占用时 KitMesh 停止启动。
4. `router/http.go` 按入口签发会话，未知或跨入口会话返回 HTTP 404。`mapping.go` 只公开已启用、已分配且非直连的合法唯一名称，冲突数量和原因放在列举结果的 `_meta`。`router.go` 按会话逐行核对公开名、服务器 ID 和原工具名。排序后的映射指纹只控制该入口的变更通知。所有入口按服务器 ID 共享上游，默认闲置十分钟回收，保持运行时免回收。`telemetry.go` 只改本次启动副本。
5. `go test -race -count=1 -v ./internal/mcp/router` 运行 `router_test.go` 的 TestM06S1 至 TestM06S10。临时 HOME 中的 HTTP 客户端使用真实回环入口和合成 stdio 进程。`library/library_test.go` 的 TestM06RouteRegistration 核对关闭重开后的登记与陈旧提交拒绝。
6. #338 的 `router/open_test.go` 从 HTTP 入口验证 D2–D6、D9。请求短暂持锁取得登记快照，转发前重新核对分配、连接与列举行。撤销分配后拒绝新请求和仍在排队的请求，已通过最终核对的调用可以完成。替换连接时只让同一 ID 等待旧进程树释放。同一服务器共用一条请求响应流，串行收发以保证应答对应；整表列举包含忙碌的共享服务器时也要等它。列举失败只移除该服务器的工具，`_meta["kitmesh/failures"]` 按登记名报告阶段和类别。普通工具调用的 JSON-RPC 错误保留原错误对象与连接。传输中断不重发调用。
7. `transport/wire.go` 在登录脚本执行后恢复定义变量，隔开启动输出与协议消息。`exit_darwin.go`、`exit_linux.go`、`exit_windows.go` 观察共享主进程退出，终止仍持管道的后代，读完应答再由 EOF 结束会话。复用连接退出导致只读列举失败时重开一次。

### #321 按宿主交付路由与直连

1. 调用方用 `library.New(loc, p)` 为 Router 提供登记读取，用 `library.NewWithRouter(loc, p, router)` 保存路由设置。连接前在登记锁外按目标端口启动 Router。总路由开启时 Library 按已保存的登记重载 Router。关闭后由调用方停止 Router。断开时移除对应连接意图，关闭时传入 `On=false`。仅连接时要求非空名称和可用的 Router。每个宿主独立返回 `verified`、`disconnected` 或 `uncertain`。待核实项显示「重新检查」，再次调用时先核对原证据。
2. `projection/route.go` 用当前路由名称和该宿主的 `Router.Endpoint` 写固定入口。Claude Code 用 `type=http` 和 `url`，Codex 用 TOML 的 `url`，Pi 用 `url`，Antigravity 用 `serverUrl`。首次移除直连前核对登记归属和实际内容。单项直连保留路由条目。非受管同名键拒写，换名后重新连接。
3. 每个宿主的 `route.json` 保存分组请求和直连归属。路由与直连共用一次文件替换、原有阶段、单槽和回执。断开按最新分配恢复直连。缺回执、原件失配、文件身份或摘要变化时，该组待核实，个人配置零写入。运行 `go test -race -count=1 -v ./internal/mcp/projection -run TestM06` 覆盖 S11–S14，S13 穷举四端各三种状态的 81 种组合。
4. `Save(SetRoute)` 按原登记核对归属，再按分组结果保存连接集合。部分失败时返回具体错误，成功的连接或断开立即生效，失败宿主保留原状态。部分关闭时总路由继续运行，重试只需提交最新登记和目标设置。
5. `library/operation.go` 只给未连接宿主安排普通交付。已连接宿主的增删、编辑、暂停、恢复、分配、撤回和单项直连都由 `library/route.go` 调用 `SyncRoutes`，独占分组回执和单槽。`RouteGroup.Direct` 按服务器 ID 返回直连归属。部分失败时按原登记回退成功组，回退证据不符时明确报错。混合交付已完成分组后，未连接宿主仍可逐项处理待办，不能整笔取消。
6. 总路由开启且宿主已连接时，快照对非直连项跳过个人入口核对，不据此标记受管。单项直连、断开和关闭后仍按个人入口核对。`library/route_test.go` 覆盖四端切换、改名、重开和失败后的登记。

### 隔离 CLI 实测与恢复提示

临时 HOME、空工作目录、本地合成 HTTP 入口，无模型请求。两端 `mcp get` 和 `mcp list` 均读到自身 URL。首次 `tools/list` 返回一次 HTTP 404 与成功列举后经 GET 事件流发送一次 `notifications/tools/list_changed` 分开测试。

- Claude Code 2.1.358 的 stream-json 控制会话收到 404 后重新初始化并列举，收到通知后自动重列，`mcp_status` 可见新工具。单次 `mcp get` 遇到 404 则报告取工具失败。
- Codex CLI 0.180.0 的 app-server 临时线程收到 404 后重新初始化、列举并进入 ready。通知发出后约 8 秒内未观察到自动重列。主动查询 `mcpServerStatus/list` 后可见新工具，自动刷新为 Unknown。
- 实际模型对话中的恢复为 Unknown。工具清单未刷新或连接失效时，需新开会话。

## M09 工具策略只约束经共享路由的调用

1. `library.go` 的 `Save(SetToolPolicy)` 按稳定服务器 ID 和 `Before` 整体替换 `ToolPolicy`。工具键用原工具名。省略规则默认启用，删除缺省值键即清除。旧登记和上游新工具不需要迁移。`server_record.go` 在原登记中编码策略。`library/draft.go` 和 `library/library.go` 在原锁内核对版本并保存，跳过宿主配置交付，再经 `NewWithRouter` 重载。
2. `Change.InputSchemas` 按原工具名传入上游原始 schema，仅供本次离线校验。`library/policy.go` 和 `library/policy/schema.go` 核对显式属性、类型、枚举、常量、数值与长度范围、数组项和嵌套对象。无法判定的字段约束和外部引用拒绝注入。禁止用缺省值保存密钥或凭据。保存时拒绝凭据字段与已知凭据格式。日志和错误不得包含缺省值。
3. `router/mapping.go` 过滤禁用工具，策略参与各入口通知指纹。`router/policy.go` 用最新列举的 schema 计算可注入字段，列举时在字段的 `default` 标明有效值，并从 `required` 中移除。仅向 `properties` 明确声明的兼容字段传入已绑定会话的入口名。工具级 `ClientNameParam` 优先于服务器设置。显式参数优先于入口名，入口名优先于静态缺省值。
4. `router/router.go` 转发前核对禁用状态和当前策略。列举结果的 `_meta["kitmesh/warnings"]` 按公开名列出不兼容字段，调用成功时返回该工具的跳过字段。缺失受影响的必填参数时拒绝转发。`LocalServer.DirectLimited(route, host)` 为真时须显示直连限制，单项直连、总路由关闭或宿主未连接时均不能拦截直连调用。
5. `go test -race -count=1 -v ./internal/mcp/library ./internal/mcp/router -run TestM09` 覆盖登记重开、陈旧版本、离线拒绝、四入口合成 stdio 回显、双端通知、上游新增工具与 schema 漂移。

## M07 共享 HTTP 授权

1. `library.go` 和 `server_record.go` 只登记 OAuth 开关和公开 Client ID。旧登记默认关闭。新增和编辑通过 `Draft.OAuth` 提交，编辑省略时保留原值，显式零值关闭。`library/draft.go` 拒绝非 HTTP、非回环明文地址和手动 Authorization 头冲突。`library/definition.go` 将授权配置纳入陈旧版本核对。
2. `library/registry.go` 的 `NewWithRouter` 默认接系统钥匙串。`NewWithStore` 允许测试隔离存储。调用方经 `OAuthLibrary.OAuthSession` 按登记 ID、URL、Client ID 取得同一凭据和刷新锁，登录密钥只传给 Session。移除、改源、换客户端和关闭授权在登记替换后撤销并清除整条凭据。`library/route.go` 在分组交付成功后交接旧目标。`library/library.go` 的返回快照用 `OAuthCleanup` 报告结果。LocalCleared 为假时提示检查钥匙串，RemoteMayRemainValid 为真时提示到服务端撤销。清理失败不回滚登记。
3. `router/router.go` 按服务器共享授权会话，重连复用，配置变更时替换。列举失败在原失败表给出登录或解锁指引，调用失败返回脱敏错误。`transport/remote.go` 的 OpenOAuth 只接受 Streamable HTTP，每次发送前取令牌，401 只用遭拒令牌刷新并重发一次。拒绝重定向。`transport/session.go` 禁止透传 OAuth 上游原始错误，`transport/failure.go` 区分登录失效和存储不可用。
4. 临时 HOME 中运行 `go test -race -count=1 ./internal/mcp/transport ./internal/mcp/router ./internal/mcp/library -run TestOAuth`。三个目录的 `oauth_test.go` 分别验证单次重发与脱敏、双宿主共享登录与并发刷新、登记重开与清理结果。

## #322 路由状态读回与复制

- `projection.go` 的 `RouteInspector.InspectRoutes(RouteSettings)` 只读。由 `projection/route.go` 逐宿主核对分组请求、回执、原件、当前文件和登记名称及地址。缺证或不一致返回待核实。路由同名冲突通过 Failure.Field 标识宿主。`RouteConfig` 用相同编码在空文档生成复制片段。
- `library/library.go` 把核对结果放入 `library.go` 的 `Snapshot.RouteHosts`，不写进登记。连接集合只表示意图。`router/router.go` 与核对逻辑共用 `RoutePrefix`。面板用 Controller 管理实际监听，读取和保存分别接入 `library.New` 与 `library.NewWithRouter`。
- `library.go` 的 `Change.ConfirmedDisconnect` 只适用于用户确认断开的一个已连接宿主。`library/route.go` 仅为本次交付传递确认。`projection/route.go` 与 `projection/projection.go` 仍核对回执、原件和受管入口，以当前文件为替换基线，保留无关字段。普通写入、刷新与恢复原件仍要求整份文件匹配。
- `router.NewWithContext` 由 Controller 持有取消权。退出先取消预加载和在途请求，排队交付仍能取得监听地址，最后由 Stop 释放端口。仅端口占用返回 `PortInUse`。

## HTTP OAuth 退出

- `library.go` 的 `Router.Logout(ctx, server)` 按服务器 ID、HTTP 地址和 Client ID 匹配授权目标。未挂载或已改源时只退出原授权。返回值 `LocalCleared` 表示本机凭据是否已清除，错误单独表示退出或连接清理失败。
- `router/router.go` 与重载串行交接。匹配的上游在自身锁内退出、清空工具、停止空闲计时、关闭连接并检查 `Done`。重登后的请求重新建连，其他服务器及监听不变。`router/oauth_test.go` 的 `TestOAuthSharedRoute` 和 `TestLogoutHandoff` 验证退出、重载、重登交错与未确认释放。
