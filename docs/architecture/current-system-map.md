# Current System Map

Status: 主窗口采用按来源分组的极简单一列表，支持顶部「个人 / 项目」切换与双层分组搜索、自动列出 Claude Code/Codex 项目记录并归并工作树、项目技能本机档位控制（Pi 4 档、Codex 2 档、Claude Code/Antigravity 显式说明不支持）、首次改档即接管、四宿主发现与只显已安装宿主、开窗 24 小时自动检查、行内与全部安全更新、公开 GitHub 头像缓存、单输入框添加来源、极简设置页、技能索引异常提示与只读文件阅读。

本文件描述当前可验证的系统边界。产品动机、目标用户与目标体验见 repo://docs/product/vision.md。规划中的 Skill 扫描和更新能力不冒充现状。

## 当前事实

- 产品：KitMesh，面向 Codex、Claude Code、Pi 与 Antigravity 的本地 Agent Skill 与 MCP 管理及安全同步桌面应用。
- 当前阶段：Go 桌面应用扫描五个个人根与已注册项目根，覆盖 Claude Code、Codex、Pi 与 Antigravity，并在同一主窗口提供「技能」与「MCP」分区；技能侧覆盖逐检出 Git 状态、手动 Check Run、安全 Update Run、来源映射、受限恢复、一键接管与审计历史，MCP 侧覆盖四宿主个人配置资源库与分配。
- 技术栈：Go（版本见 `go.mod`）与 MyGo Native UI 桌面应用（`cmd/kitmesh/`、`internal/`）及配套 Go CLI（`cmd/skill-search/`），支持 macOS、Windows 与 Linux。
- 运行入口：`cmd/kitmesh/main.go`；稳定构建入口为 repo://script/build_desktop.sh（如 `script/build_desktop.sh darwin/arm64`）。仓内保留的 `KitMesh/`、`KitMesh.xcodeproj` 与 repo://script/build_and_run.sh 为旧版第一版 macOS SwiftUI 实现，仅作对照参照。
- 分发：本地构建；App Sandbox 关闭。签名、公证和 GitHub Releases 尚未实现。
- 持久状态：当前 Go 桌面应用由 `internal/registry` 与 `internal/audit` 读写系统用户配置目录下的 `com.dimon.kitmesh/registry.json` 与独立的 `audit-history.json`（macOS 下位于 `~/Library/Application Support/com.dimon.kitmesh/`；旧版 SwiftUI 对照代码由 `Persistence actor` 负责同路径读写）。Registry v3 持有扫描根、所选本地原件的物理锚点、来源映射、逐检出观察、接管记录及可选的 Magpie 交接事实、四档主张与逐宿主索引偏好。v1/v2 校验后保留一次迁移前原字节并原子写入 v3，迁移时接管记录为空。运行、确认计划和当次检出选择为瞬态。
- 外部系统：通过唯一 Git seam 调用本机 `git`，全部命令非交互、屏蔽仓库 hooks，本地命令默认 3 秒超时、联网命令（`fetch`、`stagePublicRepository`）使用独立 30 秒超时；Check Run 只顺序 fetch，Update Run 只 fetch 单 upstream 并对被选工作树执行 `merge --ff-only <精确 SHA>`。App 退出时通过同一 seam 尽力终止在途 Git 子进程；重启不恢复 run。公开 GitHub 来源头像匿名拉取并本地缓存 7 天，私有与非 GitHub 来源零请求。公开 GitHub 仓库只用于 Issues；本地代码尚未推送。

- 旧版迁移：首次启动前使用 repo://script/migrate_to_kitmesh.py，默认只读，显式传入 `--apply` 后迁移旧登记库、接管目录和受管宿主入口。常规启动只读取 KitMesh 数据目录。

## Go 桌面接管 Magpie（#261）

- repo://cmd/kitmesh/magpie.go 在个人列表顶部、Magpie 直链行和设置中打开同一份清单。详情页占用主窗模态计数。关闭提示只影响本次会话。返回列表保留查询和分组。
- repo://internal/app/magpie.go 通过同一 Signal 发布清单、选择、当前批次和逐项结果。确认、切源、继续和整批撤销与安装、检查共用操作槽。重开只读取进度，撤销受阻时只可续撤。
- repo://internal/takeover/ 按 [ADR 0015](../adr/0015-magpie-takeover-recovery.md) 独占备份与批次，调用官方命令、Registry 和 Projection。repo://internal/audit/ 追加终态。帮助菜单和接管结果共用操作记录，历史写失败单列。隔离验收命令见 repo://internal/AGENTS.md 的 M09。

## Go 桌面技能更新（#260）

- repo://cmd/kitmesh/update.go 从技能列表发起单项、勾选或全部更新，并提供独立的「全选 / 取消全选」与按数量更新操作。搜索、项目范围、来源、宿主和状态只改变可见行。全部更新按实际检出根和受管原件列出所有候选，披露筛选外目录、共享读者和使用位置；同源多根勾选行支持按行展开完整披露后直接更新。
- repo://internal/app/update.go 与检查共用运行槽。repo://internal/updaterun/ 核对身份、冻结计划并消费一次确认。取消使确认失效，退出停止在途工作。执行正常返回后完整重扫一次，重新检查不重做失败项。
- repo://internal/git/ 对干净检出执行精确提交的快进，暂存受管副本完整目录。repo://internal/registry/ 核对原件与登记后替换。repo://internal/projection/ 只刷新获授权的入口与索引。repo://internal/audit/ 按项保存结果，最近活动可回看并定位。模块与复跑入口见 repo://internal/AGENTS.md 的 M08。

## Go 桌面 MCP 个人配置

repo://cmd/kitmesh/window.go 在同一主窗口切换「技能」和「MCP」。MCP 分区调用 repo://internal/mcp/panel/view.go 的 `panel.ViewWith(loc, state.ctrl)`，与技能的 `app.Open(loc)` 共用个人目录。技能登记受限时仍可切换到 MCP。面板、公共窗口接线与各宿主新会话调用分别验收。

- repo://internal/mcp/panel/ 按服务器 ID 和宿主展示期望分配、配置读回及未完成动作。编辑窗用 `definition.Render` 回填，用 `Convert` 切换表单和单台 JSON。界面保留当前输入、所见登记和确认。提交只走 `Panel.Submit`，重新核对走 `Reload`。
- repo://internal/mcp/library/ 保存同一 ID 的定义、总开关、分配、版本、逐宿主待办和关联登记，决定可用动作。表单与单定义 JSON 共用 repo://internal/mcp/definition/，保存一个 stdio、HTTP 或 SSE 分支。Library 在交付意图落盘前核对受影响宿主的表达能力。技能登记保持独立。
- repo://internal/mcp/transport/ 只负责一次连接的协商、工具列举与调用。repo://script/mcp/m03/ 从隔离登记读回后调用 `Open`，另开 Claude Code 会话核对同类端点。面板不参与连接和凭据展开。
- repo://internal/mcp/projection/ 独占 Claude Code、Codex、Pi 和 Antigravity 个人配置中受管入口的写入、逐宿主回执和恢复。归属不明时保留现场。范围与检查见 repo://internal/mcp/AGENTS.md。

## Go 桌面读合同

repo://internal/app/surface.go 按本轮目录采集 HostProfile 读者、工作区能力与 Projection 失联残留。repo://internal/readmodel/surface.go 按实际目录保留独立入口和原见路径，按宿主与工作区并列同名歧义和遮蔽。个人残留只关联登记检出，不进入项目核对。登记受限时 App 清空旧核对和会话证据。

`go.mod` 和 `go.sum` 锁定共享模块和 MyGo 依赖。跨包签名与隔离样本见 repo://internal/AGENTS.md。运行 `go version`、`go list -m github.com/egoist/mygo` 和 `go test -skip '^TestDesktopTray$' ./...` 核对版本与样本（跳过会打开真实 macOS 窗口的 `TestDesktopTray`）。样本通过只证明隔离目录和本地 Git 历史可用。

repo://cmd/kitmesh/main.go 从系统用户目录启动 MyGo Native UI。repo://internal/app/app.go 持有会话内唯一可提交的 Registry、范围、查询、展开项和扫描模型。打开与重扫先加载登记，合并个人与项目发现后统一归因。repo://cmd/kitmesh/settings.go 通过 App 增删手动项目，成功后用返回的登记刷新，失败指出未保存的动作，放弃后按盘面重读。Discovery 和 Identity 共用 repo://internal/pathmatch/directory.go 核对登记、库和接管进度中的目录拼写。repo://internal/readmodel/browse.go 从同一份 Catalog 派生个人来源和项目代表分组。repo://cmd/kitmesh/window.go 订阅同一份 Signal，浏览时按范围展示，搜索时分层计数，按行 ID 打开实际文件。

个人和项目技能行的「使用位置」打开 repo://cmd/kitmesh/surface.go。repo://internal/app/surface.go 只读重查，向同一 Signal 发布当前选择。repo://internal/readmodel/surface_detail.go 按物理目标分列入口、同名冲突与缺口。项目行和使用检查共享按工作区、物理目录和宿主核实的配置事实，分列登记或默认用法和实际配置。新会话加载仍由独立会话证据确认。所选 AI 受限或读不到它的技能位置时，摘要直接列出原因、路径和处理办法，读不到时不写尚未安装；主列表尚未列出该 AI 且位置可读时，提示先在菜单「重新扫描」。同一来源有多份检出时，个人技能按受管的那份核对。个人技能对所选 AI 停用时，摘要写已停用，并列出残留、仍可读的入口和无法确认的位置；入口另有其他 AI 读取时点名，不显示命令区。项目技能按登记和实际配置写停用，两者不一致或读不到时照实说明，都不给调用命令。关闭后回原菜单。项目核对与确认见 repo://internal/AGENTS.md「按 M06 场景定位档位、索引与用量入口」。

已管理的个人技能行保留登记档位。repo://internal/readmodel/entry_discrepancy.go 按受管检出比对个人入口和宿主索引。repo://cmd/kitmesh/entry_discrepancy.go 在行下显示读者、路径与处理建议，链接到使用位置或技能索引。扫描不调和入口，磁盘可读不代表新会话调用已验证。项目技能继续展示项目登记或默认用法与本机配置的差异。

repo://cmd/kitmesh/filters.go 在技能页顶栏提供来源、宿主和状态筛选。repo://cmd/kitmesh/sourcelist.go 保留「可更新」的来源组判定，只对组内展示行取交集。安装看扫描入口，档位按所选宿主判断，未指定宿主时按技能行的有效档位匹配。切换 MCP 保留选择，清除筛选只重置这三项。阅读和使用检查仍通过原行 ID 取得完整目录记录。

主窗口在 repo://cmd/kitmesh/source.go 预览公开仓库、本机文件夹或已登记行。repo://internal/app/preview.go 在后台调用 Git、Discovery 和 Identity，只向当前会话发布原件与版本。改选、取消和实际退出释放未保留的本轮暂存，在读请求回收不等窗口回调。既有行按身份和实际目录重读，预览不写登记或宿主。

repo://internal/app/install.go 与检查共用运行槽。Host Profile 决定当前可选宿主并说明已检测但不可安装的原因和位置，Projection 披露目标、缺项与冲突。确认只消费当前选择一次，缺项或阻塞变化时须重新预览。远端保留完整仓库后按实际根重新核对原件与影响。Registry 一次提交本批原件、必要的旧版升级和首装主张。仅入库不写宿主和偏好。登记成功后才由 Projection 安装并逐项核实，补齐须重新确认原目标和缺项，提交后新增缺项逐项报告。repo://cmd/kitmesh/install.go 展示磁盘结果，不能据此认定新会话已经调用。

主窗口从「帮助」打开操作记录与少加载报表。repo://cmd/kitmesh/load_report.go 消费 `Model().Load`，仅在有可计算数据且无历史错误时于主窗口顶部展示入口行，无数据、Antigravity 过期、登记受限或历史异常时隐藏不占位；报表弹窗仅在主列表态打开（已有其他模态层时不叠加），展示 30 天少加载约数、整数百分比、30 根本地日历双类柱、逐宿主启动计数与当前每次对照（Antigravity 标明次数未知且不计入合计；登记受限时展示受限提示而不显示历史合计，历史错误时撤下旧合计，均保留原历史文件逐字节不变），关闭或 `Esc` 返回原列表并保留搜索、筛选与展开层级；个人受管技能的档位菜单复用 `loadreport.StartupTokens` 展示各档启动占用估算，视图不扫描文件、不写历史、不联网。repo://internal/app/activity.go 按需读取历史，关闭后保留浏览状态。定位交 repo://internal/readmodel/locate.go 核对当前身份和实际检出，同一检出的多行展示只算一个位置。repo://internal/app/recovery.go 负责受限登记的独立确认和旧文件的本轮披露。Registry 撤销写入依据后，维护入口禁用卸载并提示重新读取。登记受限时隐藏技能列表和卸载入口，禁用来源映射，操作记录只读。交互与验证见 repo://internal/AGENTS.md 的「主窗口的历史与恢复」。

repo://internal/audit 独占 Go 桌面操作记录。同一个 Audit 实例串行追加检查终态与来源映射、读取和清空登记旁的 `audit-history.json`。历史只呈现当时的对象和结果，不参与当前状态、资格或恢复裁决。历史不可用不改变已完成的业务结果。入口和验证见 repo://internal/AGENTS.md 的「操作记录」。

repo://internal/legacyresidue 独占旧版宿主残留检查和已披露的 Pi 独占文件卸载。共享配置及其备份只给出手动处理指引。入口和验证见 repo://internal/AGENTS.md 的「旧版宿主残留」。

repo://internal/discovery/project.go 统一判定项目目录资格。repo://internal/registry/commit.go 独占 Go 登记写入。同一用户会话在同一实例串行读取和提交手动项目、逐检出观察和单个安装位置的来源映射。映射改绑须先按原目标移除，重复新增同值和移除缺项均不写入。首次保存创建 v3，已有登记按原版本增量保存。写前核对已知字节，同目录原子替换并确认持久化后才返回最新记录。外部变更或替换结果未确认时重新读取。

受限读取保留登记原件，阻止常规提交。同一 Registry 的 `Reset` 只接受对本次损坏或未来版原件的明确确认。核对文件身份和字节后，先在同目录独立保留原字节，再沿用常规原子写入路径保存空 v3。失败保持受限，调用方按实际保留位置和登记路径引导修复、重读。重置不写操作记录。

Go 来源首装复用 repo://internal/hostprofile/available.go 的 `Available` 核实宿主的执行与专属根写入资格，共享根只披露读者。repo://internal/registry/registration.go 的 `RegisterOriginals` 经同一 `Commit` 仅登记所选原件及明确目标。首装需要受管记录时在一次提交内升级旧档，迁移前字节保存在独立普通文件。repo://internal/projection 的 `PreviewInstallation` 披露原件、目标、档位、缺项、阻塞和旧入口，`Install` 消费确认影响和成功提交值，只补本轮已确认且仍缺失的入口、资源、索引和规则。`InspectInstallation` 分列入口、资源、索引和规则的磁盘核对。窗口接线、常规调和和真实宿主新会话由各自交付验证。

repo://internal/discovery/projects.go 的 `ScanProjects` 只读宿主项目记录和已加载的手动目录。项目按 Git 公共目录与仓内路径选择展示代表。`WithPersonal` 合并本轮发现，repo://internal/identity/resolve.go 按工作区和实际技能目录关联阅读行与安装。`Catalog.Checkouts` 与 `Skill.Checkouts` 保留归并前的实际检出，展示代表只用于浏览和搜索。

项目卡、技能行和展开区通过 repo://cmd/kitmesh/exposure.go 选择真实读者支持的档位。repo://internal/app/exposure.go 的 `PreviewExposure` 和 `ConfirmExposure` 与个人改档共用串行队列。项目调和按工作区和宿主调用 `ApplyProject`，全部目标核实后才经 `SetProjectExposure` 一次提交。失败时重读登记和目录，在操作位置报告问题及已经生效的宿主设置。

Go 个人受管技能（含失联项）从 repo://cmd/kitmesh/sourcelist.go 的「更多 → 移除」进入解除管理预览。有操作在途时禁用。repo://cmd/kitmesh/exposure_exit.go 展示影响和中断结果，repo://cmd/kitmesh/window.go 在成功提示中列出逐项读回。预览和结果关闭前不能打开少加载报表。

Go 个人退出由 repo://internal/app/exposure_exit.go 接入改档的一次性确认槽。Projection 核对并撤回已披露的个人实物，Registry 提交停用或解除，App 独立读回结果。失联仅在唯一目录锚点、非空全停且入口、两种索引、独占指引与交接授权确证清空时移除管理和目录记录。中断后保留逐宿主结果。退出预览阻断后，重新检查通过即可用新凭据确认同一动作；执行中断后从新选择继续。

`Resolve` 从同一轮扫描得出可绑定安装和旧映射的核实结果。项目阅读行按实际复制安装采用有效映射，保留各宿主的原见入口。repo://internal/readmodel/mappings.go 的 `MappingTargets` 按安装规范路径从完整目录列出已确认身份的候选。Git origin 读取失败时，相关工作树不提供身份，其他已核实来源仍可选。浏览范围、搜索和展示合组不改变映射资格。

repo://cmd/kitmesh/mapping.go 按安装位置打开选择面板，KitMesh 菜单独立列出全部来源映射。repo://internal/app/mapping.go 的 `CreateMapping` 用已加载的登记重新发现安装和目标，`RemoveMapping` 只核对展示时的安装规范路径和旧目标。登记实际变更后，App 通过 repo://internal/audit/audit.go 的同一 Audit 追加一次历史，与检查共用文件、串行写入和留存规则。历史失败不回滚登记。App 用提交返回的记录在本地重扫。个人和项目联合扫描不完整时只显示尚未核实。映射不启动检查、接管或更新。

repo://internal/app/check.go 用同一 App 的运行槽和 Signal 处理开窗与手动检查。repo://internal/checkrun/check.go 从完整目录冻结范围，通过 Git 取回、Registry 逐根保存、Audit 记录终态。重扫后 App 按 Registry 当前槽合并观察，Eligibility 以实时身份和跟踪版本判断候选，Identity 按当前关联重新核对受管副本的完整目录。repo://cmd/kitmesh/check.go 逐项显示进度、结果和恢复动作。检查不修改本地技能或执行更新。

repo://cmd/kitmesh/desktop.go 的 `attachDesktop` 只在能从系统托盘返回时隐藏原窗。隐藏后不发起新检查，已开始的检查继续。无可用托盘时，关闭最后一个窗口即退出。repo://cmd/kitmesh/tray.go 的 `trayMenu` 从主窗口共用的 `SkillReadModel` 读取当前范围或搜索命中的技能数，另列目录检查进度或完成摘要。Linux 面板按展开前的布局分配空间，桌面入口订阅同一 Signal 提前发布菜单。各端展开时都读取当前值。

实际退出时，repo://cmd/kitmesh/main.go 的唯一 `OnWillQuit` 监听器调用 `TerminateInFlight`，取消并等待扫描和检查结束，再销毁托盘。Windows 会话结束时，监听器随后通知 MyGo 退出消息循环。Discovery 读取工作树配置、Identity 读取本地历史和检查取回都通过 repo://internal/git/git.go 的 `CommandContext` 回收在途进程树。

在 macOS 上运行 `go test -v -tags mygo_nowebview -run '^TestDesktopTray$' ./cmd/kitmesh`。repo://cmd/kitmesh/desktop_test.go 驱动原生菜单和窗口，repo://script/verify_tray.py 核对原窗恢复、阅读内容、检查进度和退出。

repo://script/build_desktop.sh 使用 `mygo_nowebview` 构建主窗口。以下命令生成 `.build/desktop/<目标>/kitmesh`，Windows 文件带 `.exe`。每条命令追加 `--deps` 可单独编译共享合同和 MyGo Native UI 依赖。交叉构建、实机启动和窗口交互分别取证。

```sh
script/build_desktop.sh darwin/arm64
script/build_desktop.sh windows/amd64
script/build_desktop.sh linux/amd64
```

取得单窗锁后，用 `python3 script/verify_remove.py --theme light --out .build/remove --background` 采集移除菜单、预览、取消、读回、失联和部分失败。深色传 `--theme dark`。加 `--compare-v1 <目录>` 读取同主题合成样本的第一版 `menu.png`、`result.png`，在主题目录生成 `compare-v1.html`。

用 repo://script/verify_desktop.py 在有图形桌面的目标机验证分组、搜索、同名行原文、滚动与切换文件、读取失败恢复、关闭后保留查询和展开项、重扫和登记恢复。项目场景还会切换范围、增删手动目录、模拟外部修改、重启并对照文件摘要与 Git 状态。映射场景按键盘选择第二处安装、取消、保存、重启、恢复失效项并移除，读回登记、历史和文件。只验映射时在脚本末尾追加 `--mapping`。macOS、Linux 用 Unix 域套接字，Windows 用回环 TCP。仅 `--automation` 产物包含 MyGo 自动化插件，窗口和业务入口与常规构建共用。以 macOS 为例，另两端替换构建目标。

```sh
binary=$(script/build_desktop.sh darwin/arm64 --automation)
python3 -B script/verify_desktop.py "$binary" "$(mktemp -d)"
```

## 当前链路

Go 桌面应用主链路：

    shell / IDE
      -> script/build_desktop.sh <target>
      -> .build/desktop/<target>/kitmesh
      -> cmd/kitmesh/main.go（MyGo Native UI 主窗口与系统托盘）
      -> 技能分区：internal/app.Open(loc) -> internal/registry / discovery / identity / git / eligibility / projection / checkrun / updaterun / takeover / audit -> internal/readmodel -> cmd/kitmesh 视图
      -> MCP 分区：internal/mcp/panel.ViewWith(loc, state.ctrl) -> internal/mcp/library / projection / definition / transport / run / router

旧版 SwiftUI 对照链路（`KitMesh/`，仅作对照参照）：

    Codex Run / shell
      -> script/build_and_run.sh
      -> xcodebuild
      -> KitMesh.app
      -> Persistence.loadRegistry
      -> 缺文件为空 v3 / 合法 v1/v2 保留迁移前证据并迁移 / 正常 v3 继续 / 受限恢复全窗口阻断
      -> Registry 投影 Project Scan Root 可用性
      -> HostProfile 提供五个 Personal Skill Root、逐路径归因与受管写入资格
      -> Git 先读取已接管检出事实 → 校验实际来源键 → 调和受管投影和索引
      -> Discovery 扫描 Personal + Project Scan Root
      -> Git 对其余候选检出执行 local-only inspection
      -> Identity 以 Git origin 规范化 Source Key，聚合 Skill、保留全部物理检出与 Personal/Project scope，并重验证来源映射
      -> Registry 读观察单槽；Eligibility 校验身份与新鲜度
      -> 新鲜成功观察触发 after-successful-check inspection 并按固定 precedence 裁决
      -> Registry durable 来源映射/观察单槽 + Audit best-effort 映射与 Check Run terminal 证据
      -> HostProfile 纯函数按规范化名称产生同名共存组/逐宿主诊断，并提供调用面能力矩阵
      -> Skill Read Model 发布全库同名共存组徽标和逐宿主诊断，Claude Code 阅读器诊断按工作区汇总
      -> Skill Read Model 发布逐态目录短语与需要处理 → 可更新 → 尚未检查 → 无需更新 → 仅本地
      -> 来源卡片按物理检出当次选择，单项更新走同一入口
      -> AppModel 占用唯一运行互斥，Runs 逐检出 fetch 重查；已最新、受阻与失败直接入结果
      -> AppModel 读取全部成员、宿主影响和既有正文，冻结合格项的精确 SHA 与刷新范围
      -> 取消消费本次确认并记录逐项 cancelled，旧观察须由成功检查重新解锁
      -> 确认只消费一次。每个检出轮到时重读身份与资格、重取同一 upstream 并复核正文与入口
      -> 仅按已确认 SHA 执行 ff-only，复核并发布逐项 Git 结果；失败后继续独立项
      -> 以完整期望集保留索引旧行，仅写已确认且复核成功的既有投影；批末一次完整扫描
      -> 原页分列 Git、投影、索引和扫描结果；post-verify 事实只在本轮使用
      -> WindowGroup + MenuBarExtra
      -> ContentView 按来源聚合已接管技能，「未接管」分组包含仅来源条目
      -> 我的 Skill → 公开 Git 预览 → 确认一条 Skill 和一个宿主或仅入库
      -> Git 同卷移动已确认检出 → Registry v3 原子登记所选目录和可选主张
      -> ManagedProjection 按已确认入口调和 → 只读扫描和磁盘回读 → 安装完成或待修复
      -> 技能索引 → 读取各宿主磁盘状态和已接管的按需主张 → 显式选择先保存，修复沿用偏好 → 调和目标专属根并读回
      -> Go 面板编排由 App 一次消费单宿主预览 → Registry 提交偏好或核对修复依据 → Projection 仅调和目标索引目录
      -> App 分列登记、盘面与查询结果 → CLI 有按需条目且写入成功时核实一次 → 手动核对只读刷新目标宿主
      -> 本地文件夹 → 扫描所选范围 → 单项登记原位置与目录锚点 → 重开后按相同锚点读取
      -> 行内接管预览 → 选定实际原件与单个宿主 → 普通接管复核目标并登记 → 限定调和，保留共享入口
          -> Magpie 一键接管 → 确认披露范围 → 库内原件复制并核对 → 官方 CLI 撤销已安装宿主分发 → 确认名单与空路径 → 限定安装并读回 → 登记并读回 → 逐技能进度持久化
      -> 批量设档 → 可见已接管技能、宿主默认档位与逐项覆盖 → 确认有效目标（先列冲突，再分列待写入与待删除的入口、撤下的索引行和随之删除的索引文件） → 限定调和或按退出合同撤回
      -> 技能名称 → 居中只读文件阅读器；MenuBarView 打开主窗口

## 当前模块

当前 Go 桌面应用与 CLI 的核心模块归属：`cmd/kitmesh/`（主窗口、托盘与交互视图）、`internal/app/`（技能业务编排与 Signal 状态）、`internal/registry/`（登记持久化与受限重置）、`internal/audit/`（操作记录）、`internal/readmodel/`（只读展示模型）、`internal/discovery/` / `internal/identity/` / `internal/git/` / `internal/eligibility/` / `internal/projection/` / `internal/checkrun/` / `internal/updaterun/` / `internal/takeover/` / `internal/hostprofile/` / `internal/legacyresidue/` / `internal/loadreport/`、`internal/mcp/*`（MCP 资源库、投影、传输、路由与面板）以及 `cmd/skill-search/`（独立技能索引 CLI），具体合同与验证入口见上方各 Go 节、repo://internal/AGENTS.md 与 repo://internal/mcp/AGENTS.md。

### 旧版 SwiftUI 对照模块（`KitMesh/`，仅作对照参照）

以下 LIB 段落与模块表记录第一版 macOS SwiftUI 实现（`KitMeshApp`、`AppModel`、`Persistence actor` 及 `script/build_and_run.sh` 等），仅作对照参照，不再作为当前功能开发职责分配。

LIB-01 使用 AppModel 保存一次性来源确认。Git 通过同一非交互 runner 在 Application Support 暂存匿名 HTTPS 检出，确认后无覆盖地移入 `Sources`。Registry 只登记所选目录。安装限定实际来源、物理检出、宿主和入口，索引根据完整主张保留可核实的旧行。索引损失风险阻断整表替换。确认区可选 Magpie 库，AppModel 用 MagpieImport 的范围内事实补充已见入口的分发披露。普通启动、重扫和限定安装共用正文生成摘要判定。回读分开记录投影、索引和个人规则。隔离验收入口是 `python3 script/verify_lib01.py S1 --output .build/lib01-s1`，原生宿主新会话另行取证。

LIB-03 从 `AppModel.inspectInvocationSurface()` 发布本轮只读盘点。Discovery 提供原见路径，HostProfile 提供逐宿主归因、版本候选与同名诊断，ManagedProjection 核实磁盘产物与个人规则段，并为未见或未核实的登记路径保留预期宿主，LegacyResidue 提供宿主级历史线索和配置检查缺口。SkillReadModel 提供完整清单、交集筛选和按宿主及工作区判定的三项独立观测。筛选和详情共用安装判定。筛选、收录和索引观测共用当前工作区发现路径与宿主索引行的关联。同时保留同一 Claude Code 组的同范围歧义与跨范围遮蔽。界面接入和参数合同见 repo://KitMesh/AppModel/AGENTS.md「调用面盘点合同」。主窗 `SkillSourceList` 在行内次级菜单（`⋯`）开放「使用位置」，打开 `SkillSurfaceSheet` 并在关闭后恢复原行焦点。`SkillSurfaceSheet` 按所选范围展示本轮标题和详情。来源条目按本轮身份、登记或选中时入口已成的无身份缺口定位，来源不明条目按原见路径定位。选中时原见路径已成无身份缺口时，读模型按当前宿主、工作区和完整正文路径独立核实索引原行。详情沿原行关联同宿主的个人规则段及其消费者依据。有效节点保留自身安装、索引和观测证据。原选择无法定位时提示重新选择，见 repo://KitMesh/Views/AGENTS.md。

Antigravity 的旧 CLI 路由覆盖缺口由 HostProfile 按 AppModel 提供的个人扫描根派生，随宿主选择单独显示。来源不明安装的详情由 SkillReadModel 用原见路径定位本轮节点，标题和点名命令沿用该节点。

个人清单和安装归因按 HostProfile 的 Home 相对根判定宿主。项目清单按逐路由工作区保留宿主影响，同一路径可以属于多个工作区。

LIB-07 由一键接管处理 Magpie 管理的技能，取代被取代的逐个迁移预览与逐个交接界面。检测到 Magpie 管理的技能时列表顶部显示提示，设置页显示「接管其他工具的技能」；点击「一键接管」即授权本次披露的范围，替代逐个技能、逐个宿主的确认，用户全程不需要打开 Magpie 或 CC Switch。接管只处理本机已安装的 Claude Code、Codex、Pi、Antigravity。MagpieImport 提供范围内事实与原件证据；仅存在于 Magpie 库内的原件先复制到 KitMesh 管理的位置并核对哈希，再撤销旧分发。KitMesh 通过 Magpie 官方命令行执行撤销与恢复，不直接改写其数据文件；仍分发给未支持工具的技能保留在 Magpie 中且文件逐字节不变，不再分发给任何工具时才从 Magpie 移除。确认旧入口消失后，ManagedProjection 只向已撤销的空路径安装 KitMesh 投影并保存登记，默认档位为「按需搜索」，原来只能手动调用的技能保持「仅手动」。失败以技能为单位隔离，找不到原件的不接管并在结果中列出名称和原因。逐技能进度持久化，应用中途退出后重开可看出每个技能停在哪里并可继续或撤销；接管后可整批撤销恢复 Magpie 分发和原入口，备份位置在「操作记录」可查。交接事实用于卡片展示和复扫冲突提示。隔离回归覆盖撤销复核、再同步冲突与旧库离线对照，见 repo://KitMeshTests/MagpieHandoffE2ETests.swift。真实 Magpie 命令行行为与宿主新会话调用仍为 Unknown。

LIB-09 退出由 AppModel 串起同轮完整调用面盘点、确认复核、限定撤回和登记读回。ManagedProjection 持有每次撤回的计划及逐项结果。Registry 一次提交接管关系和旧主张差异。Persistence 在退出首写前核对已知登记字节，直接读盘核实本次落盘结果。AppModel 保留结果及实际差异重查。主窗 `ExitDisclosure` 在列表级呈现预览与结果，三个退出入口共用确认；真实窗口观察嵌入对应 S 场景，`testLIB09Window` 另验隔离宿主目录、焦点与零写。隔离验收见 repo://KitMeshTests/ExitScenarioTests.swift，`python3 script/verify_lib09.py S1` 至 `S13` 各选择一个 XCTest 并导出实际读回。

| Module | Owns | Does not own | Public interface | Depends on | Verification |
| --- | --- | --- | --- | --- | --- |
| KitMeshApp | 应用生命周期、自适应明暗主窗口、正式 AppIcon 与可着色状态栏窗口场景 | Skill 扫描、Git 状态、持久化 | macOS App 入口 | SwiftUI、AppKit、Assets.xcassets | `script/build_and_run.sh --verify` |
| ContentView / SkillSourceList / SettingsView | 极简来源分组列表（含四档菜单、已安装宿主 logo、行内/全部更新、公开 GitHub 头像、行内次级菜单、技能索引与命令行工具顶部提示、本机个人技能、只读项目分组与底部「需要处理」折叠区）、单输入框添加来源、设置页、一键接管入口与撤销、只读文件阅读、操作记录与受限恢复、少加载入口行与报表 | 状态裁决与 IO | SwiftUI `View`（`SkillSourceList.swift`、`ExposureControls.swift`、`ContentView.swift`、`LoadReportViews.swift`） | SwiftUI、AppKit、AppModel、DesignTokens | `SkillSourceListWindowE2ETests.swift`、`ControlPlaneE2ETests.swift`、`KitMeshTests.swift`、`LoadReportTests.swift` |
| MenuBarView | 状态栏窗口内的打开主窗口与退出动作 | 更新状态和后台调度 | SwiftUI `View` | SwiftUI、AppKit、DesignTokens | App build + launch |
| DesignTokens | app-owned 界面视觉令牌（品牌与系统明暗画布、间距、圆角、尺寸、字号、语义状态色、表面材质、按压反馈） | 业务状态裁决、ChunUI、IA 语义 | `DesignTokens` enum、`PressFeedbackButtonStyle` | SwiftUI | `KitMeshTests` 令牌不变量 |
| AppIdentity | 产品展示名、Bundle ID、主窗口 ID | 用户配置 | 静态常量 | Swift 标准库 | `KitMeshTests.testProductIdentity` |
| HostProfile | 四宿主标识、发现根、同名诊断、四档与受管写入资格 | 扫描、身份和 UI | `HostProfiles.personalSkillRoots()`、`hosts(for:scope:homeDirectory:)`、`HostVerificationStatus`、`NameCollisionEngine.groups(from:)` | Foundation | `DiscoveryPiRootsTests.swift`、`NameCollisionTests.swift` |
| ManagedProjection | 接管预览、受管投影与两种索引调和、项目技能本机调和（Pi 独占扩展+按项目索引、Codex `config.toml` 结构化合并写与单槽备份/漂移检测）、磁盘健康检查及逐宿主冲突报告 | 上游写入、项目目录写入、接管主张持久化 | `ProjectionReconciling`、`FileSystemProjectionReconciler`、`ProjectExposureReconciling`、`FileSystemProjectExposureReconciler` | HostProfile、Identity、Persistence 值类型 | `ManagedProjectionTests.swift`、`ControlPlaneE2ETests.swift`、`ProjectSkillsE2ETests.swift` |
| 技能索引 CLI | 只读打开当前目录内的常规文件 `index.json`，按关键词返回最多五条技能路径 | 宿主筛选、索引调和 | 独立命令 `cmd/skill-search`，App 内置工具 `Contents/MacOS/kitmesh-skill-search` | 独立命令仅用 Go 标准库，内置工具用 Darwin、Foundation、ManagedProjection 的 `SkillIndexRow` | `cmd/skill-search/main_test.go`、`SkillSearchE2ETests.swift` |
| LegacyResidue | 旧残留报告、只读检查与 Pi 独占文件卸载 | 共享配置写入 | `LegacyResidueHandling`、`FileSystemLegacyResidueHandler` | HostProfile 值类型、Foundation | `LegacyResidueTests.swift` |
| MagpieImport | 所选旧库的盘点、范围内读取、原件证据与逐宿主入口事实，以及显式确认的单原件独立复制 | 原件裁决、预览状态、登记写入、旧库和宿主写入 | `MagpieImportReader.swift` 实现 `MagpieReading.read(root:scope:)`。范围读取归 `MagpieScopedDisk.swift`，入口取证归 `MagpieImportEntries.swift`，未支持宿主的默认目录证据归 `MagpieHostDirectories.swift`，原件证据归 `MagpieImportOriginals.swift` | HostProfile、Identity、Registry 与 Discovery 值类型、`SkillMarkdown` 根字段解析 | repo://KitMesh/MagpieImport/AGENTS.md |
| Discovery | Discovery Scan：遍历全部 Scan Root、发现入口标注；Project Scan Root 集中排除 `.git`、依赖与构建产物目录并设 10 层深度保险，denylist 命中记 Scan Issue 但仍为 complete，第 11 层截断记 Issue/partial；软链接解析、Canonical Path 去重防环、SKILL.md 解析校验（name 缺失/空白时回退安装目录名）与原文读取、Git 工作树根检测（`.git` 存在性）、复制投影内容指纹（SHA-256，fail closed）、受管标记与描述值类型 | 宿主规则与冲突诊断（归 HostProfile）、身份归因与指纹聚合（归 Identity）、Git 子进程 | `Discovery.personalSkillRoots`、`scanAll(personalRoots:projectRoots:)`、`scanPersonalRoots(_:)`、`scanProjectRoot(_:)`、`skillMarkdown(atCanonicalPath:)`、`contentFingerprint(ofSkillAtCanonicalPath:)` | Foundation、CryptoKit、HostProfile | `KitMeshTests/DiscoveryTests.swift`、`DiscoveryPiRootsTests.swift` |
| Identity | Skill Source Key 规范化、人工映射重验证、消费 HostProfile 归因并保留逐 Installation scope、按身份聚合、Skill Source Checkout、同一 remote 多检出及逐检出 Skill 成员清单（全部纯函数） | 宿主规则与冲突诊断、文件系统遍历、Git 调用、状态裁决与主张写入 | `SkillSourceKey.normalize(remoteURL:)`、`SkillDirectory.contents(from:homeDirectory:gitFactsByCheckoutPath:mappings:managedRecords:)`、`OriginalEvidence.swift` 的 `SkillDirectory.original(for:)` | Foundation、HostProfile/Discovery/Git/Persistence 值类型 | `KitMeshTests/IdentityTests.swift`、`AppModelTests.swift`、`OriginalEvidenceTests.swift` |
| Git | 唯一 Git 子进程 seam；非交互环境、timeout、exit/stderr 与锁冲突原语归一化；实时正交 Checkout Git Fact、单 upstream fetch、精确 SHA ff-only、在途进程尽力终止 | Checkout Git State、失败九类与 Eligible Update 裁决、检查/更新编排 | `GitInspecting.inspectCheckout(at:scope:)`、`GitExecuting.fetch(remote:upstreamRef:at:)`、`fastForward(to:at:)`、`terminateInFlight()` | Foundation、OS、本机 git | `KitMeshTests/GitEligibilityTests.swift` |
| Eligibility | 12 态固定 precedence、观察身份摘要匹配与 freshness 裁决（纯函数） | Git 调用、持久化、UI | `evaluate(facts:sourceKey:)`、`identityDigest(facts:sourceKey:)`、`observationMatchesIdentity`、`observationIsFresh` | Git/Identity/Persistence 值类型 | `KitMeshTests/GitEligibilityTests.swift`、`CheckRunTests.swift` |
| Registry | 扫描根、来源映射、逐检出观察的串行变更和接管记录、可见性主张及宿主索引偏好的持久化 | 物理 IO、宿主文件写入 | 扫描根和映射 CRUD、`recordCheckoutObservation(_:)`、`managedSkills()`、`visibilityClaims()`、`upsertManagedSkill`、`setVisibilityClaims` 与 `setIndexMode` | Persistence、Audit、Foundation | `RegistryTests.swift` |
| Persistence | Registry v3 与 Audit v1 物理 IO、主张校验、v1/v2 迁移与受限恢复、双 fsync 原子写、quarantine、外部修改检测 | 主张语义、宿主投影、Git 和扫描 | Registry load/save/reset、Audit load/append/clear | Foundation、Darwin、HostProfile | `PersistenceTests.swift` |
| Audit | 来源映射、Check Run terminal 与 Update Run started/success/cancelled/failed terminal 的窄 append 语义入口；写入/读取失败 fail-open；呈现投影派生（两段折叠、孤儿 interrupted-unknown、「历史不可用」） | 文件 IO、当前主张、恢复、执行许可 | `recordSourceMapping(...)`、`recordCheckRun(...)`、`recordUpdateStarted(...)`、`recordUpdateSucceeded(...)`、`recordUpdateCancelled(...)`、`recordUpdateFailed(...)`、`history()`、`clearHistory()`、`AuditPresentation.project(_:)` | Persistence、Foundation | `KitMeshTests/RegistryTests.swift`、`CheckRunTests.swift`、`AppModelTests.swift` |
| Runs | Check Run 编排；Update Run fetch 重查、精确计划、确认取消、漂移比对、ff-only、post-verify、九类失败归一化与 terminal 审计；run 瞬态 | Git/观察物理 IO、UI 投影、第二把互斥锁 | `CheckRunner.startCheck(scope:)`、`UpdateRunner.prepareUpdate(request:)`、`cancelPrepared(_:)`、`executeConfirmed(_:)` | Git、Eligibility、Registry、Audit | `KitMeshTests/CheckRunTests.swift` |
| AppModel | @MainActor composition root，发布发现、接管、改档和退出预览、一键接管编排（原件复制核对、官方 CLI 撤销、逐技能进度持久化与撤销）与本地登记编排（本轮内存态）、宿主档位、索引选择与磁盘健康度、投影冲突、旧残留和运行结果，编排互斥检查、更新与调和；LoadReport 计算少加载，StartupScanner 只读扫描 Claude/Codex/Pi 会话启动，LoadHistory 存用法快照 load-history.json | 业务裁决与物理 IO | 启动/重扫、接管、切档、退出、卸载、文件阅读、检查/更新、映射、扫描根和审计 intent | Discovery、Identity、HostProfile、ManagedProjection、LegacyResidue、Registry、Git、Eligibility、Runs、Audit | `AppModelTests.swift`、`AppModelCollisionTests.swift` |
| build_and_run.sh | kill、build、launch、进程验证 | 签名、公证、发布 | `run|--debug|--logs|--telemetry|--verify` | `xcodebuild`、macOS CLI | `--verify` |

## 产品不变量

- Skill Source 的原件由 Git 仓库或用户明确指定的本地非 Git 目录维护。Skill Installation 是宿主入口。
- LIB-08 库内原件的复制在一键接管内完成：复制到 KitMesh 管理的位置并核对哈希一致后才撤销旧分发；不再分发给任何工具时才经官方命令行从 Magpie 移除，其他情形旧库保留。新目录身份由 AppRegistry 登记，逐宿主复用 LIB-07 的实物、归属与撤销复核。
- 只有 Checkout Git State 为 update-available 的 Skill Source Checkout 才允许更新：inspection 成功、upstream 身份与 Skill Source Key 一致、无兄弟 worktree 冲突、严格干净、存在成功检查结果且 behind-only。每次快进只作用于一份明确选定的物理检出。同来源的不同 clone 与 worktree 各自入选，在同一批次确认后独立执行。
- 其余 11 个 Checkout Git State（inspection-failed、no-remote、detached、no-upstream、upstream-mismatch、sibling-conflict、check-unknown、dirty、diverged、ahead-only、up-to-date），以及 Unattributed Installation、失效映射与不完整 Scan Result，必须 fail closed，各配人工恢复方向；同一 Skill Source Key 下其他检出的状态本身不阻断更新。
- 同名诊断以规范化 frontmatter 名称聚合，缺失时用安装目录名。诊断独立于 Skill Identity 与更新资格。Claude Code 的同名个人安装遮蔽项目安装，同范围的不同目标报告歧义共存。Codex、Pi、Antigravity 报告歧义共存。个人 `~/.agents/skills` 由 Codex、Pi、Antigravity 共读，项目 `.agents/skills` 由 Codex 与 Antigravity 共读。
- KitMesh 不直接覆盖未知所有权的安装目录。
- UI、缓存、日志和 App Registry 均不能成为 Skill 内容或 Git 状态的第二真相；Checkout Git State 由实时 Git Fact 确定性派生，上次观察结果不充当当前 Git 事实。
- 审计证据（Audit Evidence）是 append-only 历史证据集合，只记录用户发起的 Update Run、Check Run 与来源映射维护动作及其终态结果；它永不充当当前 Git 状态、Eligible Update、Checkout Observation freshness、执行许可、自动恢复、自动重试或回滚依据（repo://docs/adr/0007-audit-evidence-and-recovery-presentation.md）。
- App Registry v3 持有扫描范围、来源映射、观察槽、接管记录、可见性主张和逐宿主索引模式。可见性主张接受四个已验证宿主。Antigravity 的按需投影、索引和个人受管短规则由 ManagedProjection 调和。AppModel 返回所选宿主请求的规则与索引观测。发起选择的面板独占结果。迁移、所有权和旧残留退出以 repo://docs/adr/0012-unified-managed-projection-and-static-skill-index.md 为准。
- 人工来源映射是对文件系统与 Git 事实的主张：每次完整 Discovery Scan 重验证，事实优先；失效不静默删除，只能由用户显式删除。
- Update Run 瞬态不持久。每份检出独立绑定确认时的完整目标 SHA，执行前重取同一 upstream，按目标执行 ff-only。命令成功后核实 HEAD、工作树、身份、上游和 Git 状态。退出中断后续派发，启动按磁盘恢复显示。九类失败保留人工恢复方向。
- 批末只刷新已确认且复核成功的既有受管投影，随后执行一次完整扫描。旧正文触发保护时保留文件与可核实的旧索引行。索引或扫描失败独立于 Git 结果。未受管复制安装、未选检出、失败和跳过项留在原位。
- LIB-10 验收入口见 repo://KitMeshTests/UpdateBatchE2ETests.swift。批量确认、互斥、部分成功和批末调和由 repo://docs/adr/0013-batch-update-confirmation-and-reconciliation.md 定义。

## 明确未实现

- `SKILL.md` frontmatter 的完整 Agent Skills 规范校验（name/description 字段违规标注）。
- 签名、公证与发布。

## 验证

Go 桌面应用与 CLI 基线验证：

```bash
script/build_desktop.sh darwin/arm64
go vet ./...
go test -skip '^TestDesktopTray$' ./...
```

`cmd/kitmesh/desktop_test.go` 中的 `TestDesktopTray` 会打开真实 macOS 桌面窗口并驱动系统状态栏菜单，日常整包测试须用 `-skip '^TestDesktopTray$'` 跳过；仅在改动托盘、窗口隐藏/恢复或退出生命周期时，于有图形桌面的 macOS 单独运行 `go test -v -tags mygo_nowebview -run '^TestDesktopTray$' ./cmd/kitmesh`。跨端窗口验收与 MCP 测试入口见 repo://.github/workflows/desktop.yml、repo://.github/workflows/mcp.yml 与 repo://.github/workflows/mcp-panel.yml，注释与卫生门禁见 repo://.github/workflows/comment-lint.yml 与 repo://.github/workflows/hygiene.yml。

旧版 SwiftUI 对照代码（`KitMesh/`、`KitMesh.xcodeproj`）仅在对照历史实现时使用 repo://script/build_and_run.sh 与 repo://.github/workflows/ci.yml。

## PROTOCOL

产品意图变化时先更新 repo://docs/product/vision.md。根合同变化时同步更新 repo://GLOSSARY.md、repo://AGENTS.md 与命中模块的 L2-L6 合同。难回退且存在真实取舍的决定才写 accepted ADR。
