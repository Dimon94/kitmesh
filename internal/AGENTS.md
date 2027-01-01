# 桌面目录与登记合同

`personal` 只定义跨包值和函数签名，不持有运行状态，不导入业务包或 MyGo。各实现包以编译期赋值核对签名，例如 `var _ personal.Scan = Scan`。测试才可导入 `testkit`。

## 按 #193 场景定位实现和检查

下表分配写入范围，检查在对应实现落地后运行。每票的测试与实现同目录。#200、#201、#202 独立依赖 `personal`，互不导入。各票先在仓库根运行 `go test ./...`。

| 票与写入目录 | 入口和结果 | 场景 | 检查 |
| --- | --- | --- | --- |
| #200 `internal/registry` | `registry.New(locations).Load()` 实现 `personal.Registry`，返回 `Records` 或带登记路径和原因的错误 | S1、S2、S3、S8、S10 | `go test ./internal/registry` |
| #201 `internal/discovery` | `Roots(home)`、`Scan(roots, records.Originals)`、`ReadText(dir, name)`、`ReadScannedText(dir, expected, name)` | S1、S4、S5、S7、S10、S11 | `go test ./internal/discovery` |
| #202 `internal/identity` | `ReadEvidence(locations, scan, records)` 读取本地证据，`Resolve(scan, records, evidence)` 纯计算得到 `Catalog` | S2、S5、S6、S7、S8 | `go test ./internal/identity` |
| #203 `internal/app`、`internal/readmodel`、`cmd/kitmesh` | `Open`、`Rescan`、`Model`、`Toggle`、`Search`、`Browse` 和原生主窗口 | S1–S4、S8、S9、S12 | `go test ./internal/app ./internal/readmodel ./cmd/kitmesh`，另用 repo://script/verify_desktop.py 复跑原生窗口 |
| #204 接续 #203 的目录 | `Read`、`CloseReader`、`Reader` 和原生阅读器 | S9–S12 | 同 #203，另验三端阅读交互 |

## 共享文件与边界

- `personal/registry.go` 定义 `Locations`、`Records`、`SkillID` 和 `Checkout`。生产入口提供用户 Home 和系统用户配置目录。Registry 读写配置目录下的 `com.dimon.kitmesh/registry.json`。项目根与个人原件分列，原件保留已有物理锚点。
- `pathmatch/directory.go` 的 `Directory` 供 Discovery 和 Identity 读取证据时共用。记录与扫描路径仅大小写不同时，逐级核对不同拼写是否指向同一目录。链接改指和区分大小写卷上的独立目录均不匹配。
- `personal/discovery.go` 定义 `ScanResult` 和 `Document`。只按目录打开登记原件，非目录逐项报告。同根按目录物理身份保留首个原见入口，跨根保留各安装和宿主。`Dir` 使用磁盘实际拼写，非 Git 原件沿用 `Root` 中登记的路径作为来源键。工作树另列，保留无技能的根和 origin 是否读取失败的事实。`Document.Files` 列出可选文本文件名。
- `personal/identity.go` 定义 `LocalEvidence` 和 `Catalog`。上游关联随行展示和搜索，不赋予 `SkillID`。登记和进度中的副本关联仅用于本轮核准且身份匹配的原件。受管标记按核准的登记根对应到实际目录，再核对技能身份和检出。无批次的副本按登记父目录判断历史匹配资格，按实际目录读取正文。接管完成后，原入口归入该副本行，保留原检出。未接管的库入口沿用自己的明确关联。安装按 `RowID` 关联展示行。
- `personal/reader.go` 固定 `Open`、`Browse` 和 `Reader` 的参数。App 和读模型各自定义返回类型。
- `testkit/fixture.go` 提供 `New(t)` 创建隔离目录，`Write(t, path, text)` 写入样本，`Repository(t, root, origin)` 提交本地目录，`Git(t, root, args...)` 操作样本历史。只传测试目录。用 `go test -v ./internal/testkit -run TestIsolatedCheckout` 复跑 `fixture_test.go` 的磁盘与 Git 读回。

## 手动项目、逐检出观察和来源映射

- repo://internal/discovery/project.go 的 `ProjectRoot(home, path)` 先打开所选目录。路径清理改变目录身份时，以实际路径登记。新增、自动发现和恢复旧项目都先判定目录资格。失联或禁用只阻止扫描，保留登记。
- 同一用户会话共用一个 `registry.New(locations)` 实例。先 `Load()`，再用 repo://internal/registry/commit.go 的 `Commit(change)` 提交 `AddProject(root)`、`RemoveProject(path)` 或 `PutObservation(value)`。移除只认手动项。检查方先核对身份，按 `CheckoutRoot` 交单槽观察。完成时间按旧格式存 UTC 整秒。
- 来源映射沿用同一 `Commit`。`AddMapping(path, target)` 不覆盖已有目标。`RemoveMapping(path, target)` 按展示时的安装规范路径、来源键和相对目录删除，无需安装仍在。只有 `err == nil` 才发布返回的记录并追加历史。`errors.Is(err, registry.ErrNoChange)` 表示重复同值或移除缺项，未写入。目标不符时重新读取并选择。
- repo://internal/registry/registry.go 保留已知字节，按来源版本读回。提交检测到外部漂移或替换后未确认持久化时，须重新 `Load` 再选择。repo://internal/registry/replace_unix.go 在替换后同步目录，repo://internal/registry/replace_windows.go 执行同卷写穿替换。
- 运行 `go test -v ./internal/registry ./internal/discovery`。`project_test.go` 检查路径边界，`registry_test.go` 与 `commit_test.go` 对照旧档、原件、写入失败和两种提交顺序，`replace_test.go` 验证替换后持久化未确认的读回。
- 运行 `go test -v ./internal/registry -run Mapping`。repo://internal/registry/mapping_test.go 核对逐位置增删、四种旧登记交错提交、无变化零写和拒绝误删。

## 受限登记重置

- repo://internal/registry/registry.go 的 `Load` 失败时原件留在原位。只对读到原字节的损坏或未来版登记开放重置。调用方每次重读都要废弃旧确认。
- repo://internal/registry/commit.go 的 `Reset(confirmed bool) (preservedPath string, err error)` 与 `Load`、`Commit` 共用同一实例和锁。取消保持原受限结果。确认后核对身份与字节，在同目录写入独立的 `registry.reset-*.json` 并同步，再经 `save` 复核并原子替换为空 v3。只有成功才恢复扫描。
- 保全失败时原件仍在原路径。保全后写入失败时同时返回保留路径和错误。提示用户核对登记、修复后重读，不重放确认。该实例在失败后遇到缺文件仍保持受限。
- 运行 `go test -v ./internal/registry -run Reset`。repo://internal/registry/reset_test.go 核对取消、原件变化、保全、重开和其他文件不变。repo://internal/registry/replace_test.go 在原子替换处制造失败，核对保留位置、拒写和修复后重读。

## 按实际安装选择映射目标

- repo://internal/identity/resolve.go 的 `Resolve` 只把没有映射的普通复制安装列入 `Catalog.BindableCopies`。同一项目工作区和阅读目录的行采用实际复制安装的有效映射，按 `RowID` 保留每处安装的 `AsFound` 和 `Hosts`。用所选安装的 `Dir` 查询和提交。
- repo://internal/readmodel/mappings.go 的 `MappingTargets(catalog, path)` 对不可选位置返回空列表。传完整目录，按 `SkillID.Source` 分组，组内优先列出与该安装同名的技能。每个 `SkillID` 只列一次，保留各工作区实际检出。Git origin 读取失败的工作树没有已确认身份，查不到映射目标。已确认无 origin 的本地仓库和可以独立核实的其他来源仍可选。选择只提交身份。
- 独立遍历 `Catalog.Mappings`，用规范路径关联仍在的安装。完整扫描只采用 `Valid`，`Invalid` 保留原因和恢复动作。部分或失败扫描统一为 `Unverified`。显式移除使用展示时的键和 `Target`。
- 运行 `go test -v ./internal/identity ./internal/readmodel -run 'Mapping|Bindable'`。repo://internal/identity/mappings_test.go 核对逐处重验、移除、改绑与接管，repo://internal/readmodel/mappings_test.go 核对合组安装、跨工作区候选和实际检出。

## 窗口按安装位置维护来源映射

- repo://internal/readmodel/browse.go 的 `Entry.BindableCopies` 按行列出可选安装。repo://cmd/kitmesh/mapping.go 为单个位置打开无预选的面板。用完整目录列出目标，空相对目录显示「来源根目录」。应用菜单按 `Catalog.Mappings` 列出全部登记，安装消失时仍可查阅和移除。
- repo://internal/app/mapping.go 的 `CreateMapping(path, target)` 用当前登记重扫，核对可绑定位置与完整 `SkillID`，保留 Commit 的外部变更检测。`RemoveMapping(path, target)` 接受展示时的键和旧身份，无需扫描成功。提交失败返回错误，重新读取不重放。
- 只有实际提交才向同一 repo://internal/audit/audit.go 的 `Audit.RecordMapping` 交入一次 `MappingCreated` 或 `MappingDeleted`。与 `RecordCheckRun` 共用 append 和 200 条留存上限。创建记录带新目标，删除记录带实际旧目标。保留无 action 的旧记录。
- `Model().Mapping` 在提交后随本轮扫描发布。`HistoryError` 单独表示历史写入失败。归属看联合扫描的 `Catalog.Mappings`。重扫保留范围、搜索、展开项、在途检查与本地差异，不发起检查。
- 运行 `CGO_ENABLED=0 go test -v ./internal/app ./cmd/kitmesh -run Mapping`。repo://internal/app/mapping_test.go 核对增删、重启、漂移、未确认写入和历史失败。repo://internal/app/mapping_checks_test.go 核对检查交错和副本差异。repo://cmd/kitmesh/mapping_test.go 核对扫描反馈。repo://script/verify_desktop.py 的 `--mapping` 单独复跑正式窗口键盘操作和磁盘读回。

## 项目发现、展示代表与实际检出

- repo://internal/discovery/records.go 只读取 Claude Code 的 `projects` 和 Codex 项目表头。repo://internal/discovery/projects.go 的 `ScanProjects(home, records.ProjectRoots)` 返回 `ProjectScan`。`Sources` 按 Claude Code、Codex 记录文件位置和缺失情况。`Manual` 与登记同序，`Missing` 表示本次无法使用。`Warnings` 包括预期排除与缺少两份记录的提示。失联、读取失败和深度截断进入 `Issues`，使扫描不完整。
- Codex 项目表头逐段读取键。同一键序列的重复声明或缺少键段使该来源进入 `Issues`。任一来源登记的项目都独立扫描七种宿主安装入口。纯手动项目从项目根计十层，根技能与宿主安装可并存。
- 同一次 `Load` 后，执行 `projects := discovery.ScanProjects(home, records.ProjectRoots)` 和 `scan := projects.WithPersonal(discovery.Scan(discovery.Roots(home), records.Originals))`。将 `scan` 传给 `identity.ReadEvidence(locations, scan, records)` 与 `identity.Resolve(scan, records, evidence)`。保留 `projects` 供设置读取。合并结果的 `Roots` 仍为个人目录报告。
- repo://internal/identity/resolve.go 按实际工作区和技能目录形成项目行。浏览和搜索遍历 `Catalog.Skills` 与 `Catalog.Unattributed`。`Row.Workspace == ""` 为个人。项目仅展示 `catalog.Projects[row.Workspace].Representative == row.Workspace` 的行。`Project.Hosts` 表示记录来源，`Installation.Hosts` 表示实际宿主入口。纯源码没有安装。用 `Reader(catalog, row.RowID, "")` 按 `Dir`、`DirectoryID` 打开原文。
- 检查范围取 `Catalog.Checkouts`。按 `Skill.ID` 汇集所有行的 `Skill.Checkouts`，按 `Root` 去重，包含非展示工作树。同一身份可以对应多个阅读行。
- 运行 `go test -v ./internal/discovery ./internal/identity`。repo://internal/discovery/projects_test.go 验证宿主、登记、遍历与共享入口。repo://internal/identity/projects_test.go 核对真实主树、链接树、独立克隆、子项目和跨层同名原文。

## 主窗口、阅读器与读模型

- #219 在 repo://internal/app/app.go 的 `Open` 创建会话唯一的 Registry。`Rescan` 先 Load，`AddProject` 和 `RemoveProject` 只在 Commit 成功后用返回记录刷新。扫描回传只替换当前模型的 `Scan` 和加载状态，调用 `publish` 更新同一 Signal。后续检查从同一 App 取完整 Catalog，不从列表推断检查范围。
- `SelectScope` 保留用户选择。初始层由 `ActiveScope` 判定。`Browse` 按工作区挑选代表行，`Library.Layer` 返回该层分组和计数。搜索跨层，清空后恢复选择和展开项。repo://cmd/kitmesh/settings.go 用 `readmodel.AutomaticProjects` 按实际工作区列出自动来源和技能数，另列手动登记和读取问题。选择目录或输入完整路径后提交，失败可重新读取。
- repo://internal/app/projects_test.go 经 App 验证工作树选择、只读、拒写与重开。repo://internal/app/app_test.go 另验旧版增删和接管。repo://script/verify_desktop.py 复跑 #215 S11、S12，按语义读取范围、同名原文与错误，重启后对照手动清单、宿主记录、项目内容和 Git 状态。


- repo://internal/app/app.go 的 `Open` 和 `Rescan` 在桌面事件循环中异步读取，`Model` 订阅同一份 Signal。无事件循环时同步返回。repo://internal/app/app_test.go 从隔离目录核对 S1–S4、S8 的文件、链接、检出和来源。repo://internal/app/takeover_darwin_test.go 核对目录仅改大小写后的受管安装与历史来源。
- repo://internal/readmodel/browse.go 的 `Browse` 按完整目录确定账号层级，按命中行计数。搜索期间忽略折叠，清空后恢复。repo://internal/readmodel/browse_test.go 核对 S9。
- repo://cmd/kitmesh/window.go 的 `sourceGroup` 按 `GroupID` 保留焦点，`skillRow` 使用 `RowID` 区分同名结果。窗口提供 `nav-skills` 和 `nav-mcp`，搜索、重扫和登记错误只在技能页显示。切回技能页沿用同一个 App 的查询、展开项和读模型。构建与窗口检查见 repo://docs/architecture/current-system-map.md 的「Go 桌面读合同」。
- repo://internal/readmodel/reader.go 的 `Reader` 按 `RowID` 从同一份 Catalog 取原件、检出和安装位置。打开、切换和重试都由 `Discovery.ReadScannedText` 先核对已打开目录的 `DirectoryID`，再按 `ReadText` 的规则读取直接文件。repo://internal/app/app.go 的 `Read` 失败时仅沿用同一行的可选文件名，`CloseReader` 保留浏览状态。repo://internal/app/reader_test.go 核对 S10、S11。
- repo://cmd/kitmesh/reader.go 的 `readerDialog` 用当前文件路径复制和定位。repo://script/verify_desktop.py 在隔离目录复跑 S9–S12。macOS 请求 Finder 显示文件，GitHub 托管运行器额外粘贴核对路径，避免覆盖本机剪贴板。

## 主窗口的历史与恢复

- repo://cmd/kitmesh/mapping.go 的 `applicationMenu` 保留「来源映射…」，从「帮助」调用 `OpenHistory`。repo://cmd/kitmesh/activity.go 展示当时记录，关闭后保留原范围、搜索和展开项。repo://internal/app/activity.go 用 `Activity.Selected` 关联详情。`RequestClear` 单独披露影响，`ClearHistory(true)` 只清历史，失败重读并保留错误。
- `LocateSkill(recordID)` 只接受选中记录的身份。repo://internal/readmodel/locate.go 的 `Locate` 按完整 `SkillID` 和可用的检出路径查当前 Catalog。跨展示行按实际根去重，同一根优先显示来源行。原检出消失或仍有不同根时留在详情。历史不触发检查、更新或恢复。
- repo://cmd/kitmesh/recovery.go 在受限页列出影响、路径和修复办法。repo://internal/app/recovery.go 的 `RequestReset` 只对可核实的损坏或未来版登记开放。`Rescan` 和取消都撤销确认。`ResetRegistry(true)` 成功才重扫，失败保留受限状态，显示登记目标和已取得的保留路径。
- repo://internal/app/app.go 的 `scan` 在登记可用时随扫描返回旧文件报告。展开后，`RecheckResidue` 只刷新报告。按钮与 `UninstallLegacyPi` 通过同一会话的 `Registry.Ready()` 读取现有写入依据。依据已撤销时保留文件并提示重新扫描，重查旧文件不能恢复登记资格。登记可用且无冲突操作时，只把本轮已披露的文件交回原检查方，按返回的剩余范围和错误更新提示。
- 运行 `CGO_ENABLED=0 go test -count=1 -v ./internal/app -run Activity` 核对 repo://internal/app/activity_test.go 的隔离读回。repo://script/verify_desktop.py 的 `--activity` 调用 repo://script/verify_activity.py，用临时用户目录在正式窗口验证键盘操作、重启和磁盘结果。

## 操作记录

- repo://internal/audit/audit.go 的 `audit.New(locations)` 在同一用户会话中共用。正常检查收尾交 `RecordCheckRun`，映射实际保存后交 `RecordMapping`。追加按原始记录保留最近 200 条。失败单独提示，不重交业务动作。
- repo://internal/audit/history.go 的 `History()` 按逆追加顺序返回 `History.Items`。缺文件为空。不可读或校验失败时报告历史不可用，尝试隔离原文件，隔离失败原位保留。App 确认后才调用 `ClearHistory()`，只原子写入 v1 空集合。失败后重新读取。
- 映射和更新的 `Item.Target` 是当时的技能身份。映射的 `Path` 是安装位置。更新还须按 `Update.Checkout` 核对当前检出。repo://internal/audit/update.go 解释原计划和失败码，只有开始的运行显示「结果未知（已中断）」。检查计数与接管摘要不定位技能，备份路径只供查阅。
- 运行 `go test -count=1 -v ./internal/audit`。repo://internal/audit/audit_test.go 核对追加和原始条数。repo://internal/audit/history_test.go 核对旧格式混排、更新合看、当前 Git 变化、隐私、隔离和清空。更新与接管样本只证明可读。

## 旧版宿主残留

- repo://internal/legacyresidue/residue.go 的 `Inspect(home)` 只读用户主目录。`Report` 分列已核实的 Pi 文件、归属不明的 Pi 路径、共享配置手动指引和各宿主检查错误。四项都为空时 `Empty()` 才返回真。Codex 的 `# kitmesh-project-skills` 项目段不算旧配置。
- repo://internal/legacyresidue/pi.go 的 `UninstallLegacyPi(home, shown)` 接收本轮展示的 `VerifiedPiArtifacts` 原值。App 负责登记状态、操作互斥和明确意图。卸载按 Reefward、Pagugu 分别复核脚本声明、文件身份和披露范围。同一扩展的文件变化时保留标记，返回新报告供重新选择。先删独占配置及两种精确备份，再删标记脚本，只清腾空目录。失败即停，`UninstallError` 给出失败路径和已移除文件。
- repo://internal/legacyresidue/residue_test.go 通过两个公开入口检查隔离目录、链接、共享文件和失败后的剩余范围。运行 `go test -v ./internal/legacyresidue`。

## 按 #216 场景定位检查入口

#222 的 repo://internal/personal/check.go 只定义共享值和函数类型。repo://internal/personal/check_test.go 从调用方核对签名。下表列出各实现票的测试归属，测试与实现同包目录。#223–#226 各自依赖 `personal`，无需互相导入。

| 票与测试目录 | 入口及读回 | 场景 |
| --- | --- | --- |
| #223 `internal/git` | `Git.Inspect`、`Fetch`、`History`（签名 `ReadHistory`）对照工作树、引用、历史树和子进程 | S3、S4、S5、S10、S12、S13 |
| #224 `internal/eligibility` | `Evaluate` 核对逐根主状态，`Candidates` 核对成员与版本 | S2、S5、S6、S9、S10 |
| #225 `internal/identity` | `CompareCopies` 按原件路径核对两版完整树与差异原因 | S12 |
| #226 `internal/audit` | `Audit.RecordCheckRun` 读回每批一条终态与计数 | S6 |
| #227 `internal/checkrun` | `Runner.Check` 读回逐项事件、传输起止、登记和历史。仅由 #217 的 Registry 提供 `Commit` 和 `PutObservation` | S1、S3–S8、S10、S11、S13、S14 |
| #228 `internal/app`、`internal/readmodel`、`cmd/kitmesh` | `WindowOpened`、`WindowClosed`、`CheckNow`、`DismissCheckSummary`、`TerminateInFlight` 和 `Model` 核对窗口与逐项结果。S13 另用 repo://script/verify_desktop.py 验三端实窗 | S1–S14 |

- 运行 `go test -v ./internal/personal ./internal/testkit`。repo://internal/testkit/check_test.go 的 `TestCheckoutsAndControlledFetch` 经 Scan 和 Resolve 读回同源两根，并核对别名、HEAD 和跟踪引用。
- repo://internal/testkit/check.go 的 `NewCheckouts(t)` 返回临时用户目录和本地上游。`NewTransport(f.Remote).Fetch` 只用文件协议。调用 `Pause(root)` 后等待开始信号，再释放该根。`Events()` 按发生顺序记录开始和结束。
- `Digest` 取实际检出和 origin 的身份。`GitUpstream` 取分支上游，`Upstream` 仍指技能文件关联。检查失败或未完成时，空事件和空摘要均不表示成功。只有登记保存成功后才能发布新观察。

## 按 #220 场景定位来源与安装入口

#240 在 repo://internal/personal/source.go 定义共享值和调用签名。运行 `go test -v ./internal/personal ./internal/testkit -run Source`，由 repo://internal/personal/source_test.go 核对调用和读回状态，由 repo://internal/testkit/source_test.go 核对 repo://internal/testkit/source.go 的 `NewSource` 与 `SourceHosts`。下表列出各票的场景验收入口。

| 票与模块 | 入口及读回 | 场景 |
| --- | --- | --- |
| #241 Git | `ParsePublic`、`StagePublic`、`Retain`、`Discard` 核对分支、完整检出和取消清理 | S1、S2、S3、S6、S15 |
| #242 Discovery、Identity | 仓库用 `ScanSource`，本机用 `ScanLocalSource`，`OriginalAt` 和 `Resolve` 核对原件、物理根和内容 | S1、S2、S4、S5、S6、S7、S15 |
| #243 Host Profile | `InstallOptions`、`Available` 核对可执行宿主、专属根、档位、共享读者与阻断 | S1、S4、S5、S8、S10、S11、S12、S13、S15 |
| #244 Registry | `RegisterOriginals`、`Commit`、`Load` 核对仅入库、主张、升级与失败保全 | S4、S5、S9、S10、S11、S13 |
| #245 Projection、Skill Index | `PreviewInstallation`、`Install`、`InspectInstallation` 核对目标、入口、资源、索引和规则 | S1、S5、S7、S8、S10、S11、S12、S13、S14、S15 |
| #246 主窗口 | `PreviewSource`、`PreviewRetained`、`CancelPreview`、`Model` 核对输入、候选与取消 | S1、S2、S3、S4、S5、S6、S7、S8、S10、S15 |
| #247 主窗口 | `SelectInstall`、`ConfirmInstall`、`CancelPreview`、`Model` 核对确认、逐项结果、重开和补齐 | S1–S15 |

- repo://cmd/kitmesh/source.go 的工具栏和空库共用 `EditSource`。repo://internal/app/preview.go 将输入、读取、错误、候选和预选发布到同一 `Model().Preview`。改选或取消后旧结果不能重新发布。临时原件路径见 `Candidates`，`Destination` 只表示预计保留位置。预选不授权写入。
- repo://internal/readmodel/retained.go 按个人行和登记原件列出实际位置。`PreviewRetained` 核对行与目录，只展示该条原件，不再克隆。用 `go test -v ./internal/app -run Preview` 和 repo://script/verify_desktop.py 的 `--source` 复跑。repo://script/verify_source.py 的重开场景预置已登记样本。
- repo://internal/hostprofile/available.go 的 `InstallOptions(locations)` 同时返回可选宿主与已检测但不可安装的宿主。阻断项列出实际位置、原因和恢复动作，不能选择。`Available(locations)` 只返回可选项。默认档位为按需搜索。共享根附实际读者，只说明影响。
- 同一 Registry 已 `Load` 后调用 `Commit(registry.RegisterOriginals(items))`。远程先保留检出，以实际原件生成选项。仅入库传空 Install。本机原件按登记位置去重，同一物理目录移位时指出原位置并要求移回。首装可在同次提交升级 v1/v2，按迁移前字节保留一份旧档。只复用与登记原件独立且字节一致的普通文件，遇链接占位保持登记和占位原状。安装预览与确认均调用同一 Registry 的 `MigrationPath(version)`。普通提交改变留存位置时，旧确认失效，须重新预览。提交成功才发布 Records。漂移或持久化未确认时重新读取并选择。
- repo://internal/projection/projection.go 的 `New(locations, search)` 接收应用内查询工具的绝对路径。静态表可留空。窗口用 `PreviewInstallation` 按真实原件、Catalog 和现有 Records 披露目标、入口及资源缺项、索引行及文件缺项和待追加的个人指引。索引或规则已有阻塞时披露原因，整批入口预览成功才可确认。远程保留后用实际根和原件重建影响，复核确认范围后提交登记。调用方只将当轮成功提交返回的 Records 与已确认 Impact 交给 `Install`。
- repo://internal/projection/install.go 的 `Install` 只首写或补齐原目标，保留已有档位、其他宿主和无法核实的文件。`InspectInstallation` 逐目标读回入口、索引及适用规则。补齐先重新预览和确认。确认前的缺项或阻塞变化使旧确认失效。提交后新增缺项在读回中报告，本轮写入只处理已披露且仍缺失的产物。常规调和、CLI 真实查询和新会话调用由后续链路验证。运行 `go test -v ./internal/projection/...` 复跑隔离目录。repo://internal/projection/installation_test.go 的场景复用 repo://internal/projection/installation_fixture_test.go 的装置和磁盘断言。

- repo://internal/app/install.go 的 `SelectInstall` 从当前候选选择不重复的身份。未选目标用 nil，明确仅入库用非 nil 空集合。只有本轮 `Review.ID` 可交给 `ConfirmInstall`。重选、取消和重扫使旧确认失效。确认占用检查共用的 `inFlight`，先复核，再保留、登记和安装。登记保存失败保留已落位仓库。登记不可读、外部变更、迁移失败或持久性未确认时，从受限页重新读取。重读回列表，旧确认失效。
- repo://internal/app/install_hosts.go 只从 `remembered-source-hosts.json` 预选可用宿主，确认安装并成功登记后才更新偏好。CLI 索引使用桌面程序同目录的 `kitmesh-skill-search`。repo://cmd/kitmesh/install.go 逐项列出 `Result.Readbacks`，新会话另行验证。`RetryInstall` 按当前失败项重新读取原件，只接受原目标和原档位。
- 运行 `CGO_ENABLED=0 go test -v ./internal/app ./cmd/kitmesh -run 'Install|LibraryOnly'`。repo://internal/app/install_test.go 验证本机原件、升级、冲突和补齐。repo://internal/app/install_unix_test.go 经受控传输核对落位、重开和批量首装。repo://cmd/kitmesh/install_test.go 在 MyGo 测试宿主操作选择和确认。repo://script/verify_desktop.py 的 `--install` 用 repo://script/verify_install.py 跨进程读取实际入库结果，非 Windows 另验受控仓库。

## 主窗口检查与退出

- repo://internal/app/check.go 在 `WindowOpened` 后消费一次开窗意图。个人和项目扫描都完整、登记和 Git 可用时，按全部观察的最晚完成时间和本地阻塞状态判断。手动 `CheckNow` 忽略间隔。两者共用 App 的 `inFlight`，项目设置仍可提交。
- `Model().CheckView` 与浏览共用 Signal。`Progress.Completed` 和 `Total` 不计跳过，`Pending` 标识未完成的根。重扫先发布新范围，再按 `Registry.Observation(root)` 合并仍匹配当前槽的结果。拒写保留磁盘旧槽，撤销本轮资格。用 `Candidates()` 读取检出成员和版本。跨重扫发布 `Copies` 时，复用本批历史核对当前关联和完整目录。检查不执行更新。
- repo://internal/app/app.go 的 `refresh` 将同一取消信号传给 `ScanProjectsContext`、`ScanContext`、`ReadEvidenceContext` 和检出检查。Discovery 与 Identity 共用 `git.CommandContext`。退出时回收正在读取配置或历史的进程，停止调度下一根。来源预览与确认安装同样把本轮 ctx 交给 `ScanSourceContext`、`ScanLocalSourceContext`、`ScanContext` 和 Projection 的 `PreviewInstallationContext`、`InstallContext`。repo://internal/app/preview_unix_test.go 的 `TestTerminateReapsPreviewSourceScan` 核对退出回收预览扫描的 Git 父子进程。被取消的扫描记一条问题，不报 `Complete`。`InstallContext` 在写入每个目标前检查取消，已取消的目标记失败且不写入口和索引；`PreviewInstallationContext` 取消时返回错误。repo://internal/projection/install_scope_test.go 的 `TestCanceledInstallWritesNothing` 与 repo://internal/app/install_cancel_test.go 的 `TestReopenAfterCanceledInstall` 核对不写入和重开后重装。
- repo://cmd/kitmesh/main.go 通过同一窗口的显示、隐藏与关闭事件通知 App。常驻关窗用 `WindowClosed` 保留进度。实际退出由唯一的 `OnWillQuit` 调用 `TerminateInFlight`，取消并等待 Git 回收。实际退出也取消在读来源，等待本会话暂存释放，保留已落位检出。后台投递与释放不等 UI 回调。
- repo://cmd/kitmesh/check.go 显示目录结果和恢复动作。repo://internal/app/check_test.go 核对开窗、同源多根、项目交错和副本。repo://internal/app/check_unix_test.go 读取真实传输进程。repo://script/verify_desktop.py 使用隔离的本地上游，核对搜索、检查、收起摘要、原文、关窗以及引用与文件。

## 按 M06 场景定位档位、索引与用量入口

#250 在 repo://internal/personal/exposure.go 定义共享值和调用签名，并为 `Impact` 增加 `Scope`、`Operation` 与 `Skipped`。Change、`PreviewID` 与报表类型由 Registry、App 和读模型各自定义，以泛型参数接入。运行 `go test -v ./internal/personal ./internal/testkit -run Exposure`，由 repo://internal/personal/exposure_test.go 核对签名与零值，由 repo://internal/testkit/exposure_test.go 经 `registry.New`、`Commit(RegisterOriginals)`、`projection.New(locations, helper)`、`PreviewInstallation`、`Install` 与 `InspectInstallation` 装入样本并读回。

- 范围用 `SurfaceScope`。`Workspace == ""` 为个人，项目设置不影响个人同名技能。物理目标用 `Location`，按行、实际根、目录和文件身份区分，名称不能代选。
- `SelectionSet.Items` 逐项授权。`Unselected` 表示本批不处理，与 `Disabled` 不同。`IndexMode` 取 `StaticIndex`（`catalog`）或 `CLIIndex`（`cliTop5`），与 `Records.IndexModes` 的字符串一致。`IndexHealth` 分列偏好 `Selected` 与盘面 `Actual`。`ToolUnavailable` 表示应用内查询工具缺失或不可执行，重建索引无法修复。`Count.Known` 为假时显示 Unknown。
- `Reach` 分列实际读者 `ReachReader` 与版本候选 `ReachCandidate`，候选不授予控制。`Readback` 的入口、索引和规则三项独立。`Impact.Skipped` 与 `Withdrawal.Failed`、`NotRun` 列出可定位的排除、失败和未执行项。撤回完成须后两项都为空，且 `Withdrawal.Verified` 逐项覆盖 `ExitScope.Entries` 所列的技能身份、宿主与规范入口。
- `SessionObservation` 只存证据位置。首轮可见、按需发现、原生点名三个维度各用独立会话，`Verdict` 零值为 Unknown。`LoadSnapshot` 存估算值，`StartupRecord` 只存宿主和时间。
- repo://internal/testkit/exposure.go 的 `NewExposure(t)` 在登记目录 `Sources` 下建同一身份的两份工作树（`Main`、`Linked`），另建同库 `shared` 技能的共享入口 `Shared`。旧登记含 Pi 停用（原为仅手动），Codex 选静态表，Claude Code 选 CLI。`Helper` 由 `SkillSearch(t, dir)` 编译 repo://cmd/skill-search/main.go 并完成首次启动；另写包装脚本的夹具用 `WarmSkillSearch(t, path)` 预热。受等待上限约束的进程替身脚本用 repo://internal/testkit/fixture.go 的 `Script(t, path, body)` 写入并预热；其余现有脚本未统一迁移。`Sessions` 给出三维度与一份错目标样本。PATH 只含四个假宿主与 Git，不启动真实宿主。Projection 会阻断共享入口已提供的同一技能，样本因此让共享入口指向另一技能。

- repo://internal/hostprofile/support.go 持有唯一宿主能力表。`Support(profile, scope)` 个人给完整四档，项目 Pi 四档、Codex 只有常驻和停用，Claude Code 与 Antigravity 返回空档位和限制原因。Registry 解码项目主张也调用它。`Readers(profile, entry)` 只回答本宿主是否读取该入口，汇总各 Profile 得到共享入口的全部读者；项目入口只是候选。`NativeCommand(host, name)` 只给复核提示。`InstallOptions` 另报命令位置存在但无执行权限的宿主。运行 `go test -v ./internal/hostprofile -run 'Readers|Support|InstallOptions'`。
- repo://internal/registry/exposure.go 经同一 `Commit` 提交 `SetExposure`、`SetProjectExposure`、`SetIndexMode` 与 `FinishExit`。个人档位只改已接管技能的所选槽；`SetExposure` 遇任一启用改停用整批拒绝，停用只经 `FinishExit` 提交并记下上次启用档；停用槽传 `Unselected` 按 `Claim.Restored` 恢复上次档，缺旧档则按需。项目档位按 `Support` 拒绝，常驻自动即撤掉例外。退出只接受 `Failed`、`NotRun` 为空、逐槽回执齐全且目标均已移除或缺失的结果（`Withdraw` 在执行点重查入口、索引行与规则，停用核对所选宿主，解除核对所有宿主，未确认位置只读，残留或核实失败记入 `Failed`），解除保留原件登记，随管理记录移除 `externalHandoff`。外部旧入口重现时阻断解除。原件失联时须锚点唯一、全部停用且无待撤产物。若有交接记录，预览和提交均经 `registry.HandoffEntryIssue` 用 `os.Lstat` 确认旧入口返回 `os.ErrNotExist`，断链或读取失败均阻断解除。同值返回 `ErrNoChange`，v1/v2 首次写入 v3 字段时保留一份迁移前原字节。运行 `go test -v ./internal/registry -run 'Exposure|IndexMode|FinishExit'`。
- repo://internal/projection/project.go 的 `ApplyProject(approved, current)` 按 ADR 0014 调和项目档位，只写用户目录与应用支持目录，不写项目。`Scope` 给项目和宿主，`Target.Path` 为项目技能规范目录，`Claim.Level` 为目标档位。宿主配置跨项目共用，Pi 与 Codex 都以磁盘为基线，只合并本次已确认目标。确认绑定项目根、宿主、技能目录和档位：写前用 `discovery.ScanProjects` 取该工作区的实际项目入口，目标须是同一工作区、同一规范目录且由该宿主读取；工作区为空匹配不到项目入口，不落到个人能力表。任一目标不符或不在 `Support` 内则整批拒绝、零写入。Pi 写用户级扩展 `extensions/kitmesh-project-skills/index.ts`、`kitmesh-project-skills.json`，在 `com.dimon.kitmesh/project-indexes/pi/<hash>/` 更新或清理已确认工作区的索引。Codex 按 SKILL.md 绝对路径合并 `config.toml` 的 `[[skills.config]]`，恢复常驻只删内容未改的自有段，用户段只改 `enabled`；先解析合并结果并核对所选档位，通过才允许首写备份和替换。替换前复核原字节，链接或漂移即拒写。逐目标从磁盘重新读回，调用方仅在全部读回无 Issues 时经 `SetProjectExposure` 与 `Commit` 保存。运行 `go test -v ./internal/projection -run ApplyProject`。
- Pi 扩展的 `before_agent_start` 只过滤 `skillMeta.projectRoot` 匹配当前工作区的按需搜索、仅手动与停用项。仅注入当前工作区索引。`input` 对匹配工作区的停用项拦截 `/skill:<name>`。两个钩子跳过工作区根为空、缺失或类型不符的项。`InspectProjectConfigs` 将工作区归属缺失或不符的仅手动项报告为配置缺口。repo://internal/projection/project_test.go 的 `scope-hooks` 用 Node.js 执行生成的 TypeScript，核对工作区隔离与无效归属。
- repo://internal/app/exposure.go 的 `PreviewExposure(items)` 预览同一工作区内所选规范目录、宿主和档位。`ConfirmExposure` 对个人按技能身份、项目按规范目录去重。后续批次使用前一批重新读取的登记，逐宿主执行 `ApplyProject`。全部读回通过才提交一次 `SetProjectExposure`。写入失败仍重扫并报告已应用的目标。运行 `go test ./internal/app -run ProjectExposure` 检查队列和拒写前后登记字节。
- repo://internal/app/project_read.go 的 `scanForDisplay` 在打开和重新扫描时发布 `Scan.EntryDiscrepancies`。repo://internal/readmodel/entry_discrepancy.go 只比较受管个人原件、已扫描的个人读者与登记宿主。repo://internal/projection/surface.go 的 `MatchEntry` 核对受管内容，`IndexPaths` 按宿主读取静态表或 CLI 索引。普通文件占据入口目录时报内容不符并定位占位文件。断链报告失效链接本身，读失败不报缺失，索引无法解析时不推断缺行。重查与显式修复索引后更新提示。扫描和展示不改登记、入口或索引。
- repo://internal/app/exposure_confirm.go 的接管结果按提交后重扫的同一原件附带 `OldLinks`，包括未选宿主仍可读的共享入口。列表按宿主区分未登记与停用。repo://cmd/kitmesh/entry_discrepancy.go 提供独立于操作结果的行提示。运行 `go test -run 'TestEntryDiscrepanc|TestEntryIndexByPath|TestBatch2S3TakeoverAndRoutes' ./internal/readmodel ./internal/app ./cmd/kitmesh`。repo://script/verify_418_test.py 只验证合成数据和判据。取得 #190 单窗锁后，用 `python3 script/verify_418.py --theme light --out .build/418 --background` 采证，再将主题换成 `dark`。主题子目录按场景保存控件树、截图与磁盘状态，前台采样见 `monitors.json`。
- repo://internal/projection/project_read.go 的 `InspectProjectConfigs` 从 Pi 配置、扩展、所属工作区索引或 Codex TOML 取得实际档位。缺失、无法读取、归属不符或冲突的证据显示未知。repo://internal/app/project_read.go 在打开、重扫和重查时按工作区、物理目录和宿主生成 `ProjectUse`。项目行与使用检查共用该结果，分别显示登记或默认用法和实际配置。只有当前检查可发布读回，重查不写配置、索引或登记。
- 个人范围的使用检查遇到停用主张时，repo://internal/app/surface.go 不做安装读回，改用 repo://internal/projection/residue.go 的 `WithdrawnResidue`。它复用 `ExitResidue`，只取所选宿主；用户链接和没有受管标记的目录不算本技能残留，标记损坏、读不到或归属不符以及整表读不到仍算缺口。路径写法无效的索引行，规整后指向本技能且目标存在时列为残留，其余不算；这项识别只供使用检查显示，停用、解除和修复索引的归属判断不变。状态为已停用时不显示命令区。技能根只是不可写时不算读不到。repo://internal/readmodel/surface_detail.go 把残留、仍可读的入口和读不到的位置分开。用法历史仍从 `ClaimTargets` 取得停用目标，安装读回仍拒绝停用档位。项目范围由 repo://cmd/kitmesh/surface.go 的 `projectStopSummary` 按 `ProjectUse` 的登记和实际档位写摘要：任一为停用就不给调用命令，两者不一致或实际读不到时不写已停用，受限、同名和未核实的说明接在后面。运行 `go test ./cmd/kitmesh -run 'TestSurface(Disabled|Project)'` 核对。
- repo://internal/app/exposure_confirm.go 的 `PreviewExposurePlan` 重新读取所选项目技能的实际配置。桌面先发布 `Reading`，读取完成且预览仍有效才发布结果并签发可用的确认凭据。无事件循环时同步返回。取消、改选或重扫使旧读取失效。
- 项目确认在首个文件写入前由 `projectPlanDrift` 核对项目入口、登记和所选宿主的配置。每份配置用同一次读取核对可解析性、实际档位和原始字节，字节基线承接队列前序已核实的写入。任一配置预检失败则整次拒写。失败宿主的回执分别保留配置路径、原因和可用的解析器原文，其他宿主报告未执行。各宿主写入时仍核对配置内容。
- repo://internal/projection/project.go 的 `parsePi` 区分缺失与空文件。缺失时可新建，已有空文件在写入前拒绝。Pi JSON 解析失败的回执分别保留路径、原因与解析器原文。
- repo://cmd/kitmesh/exposure.go 只让实际读者参与项目改档。宿主开关依据已核实的实际配置，混合时只恢复停用项，存在未知时要求明确选档。明确选档只有登记或默认和实际都等于目标才跳过。预览发现 Pi 或 Codex 配置不可解析时，弹窗分列原因、路径和解析器原文，禁用整批确认。修复后重新选择。repo://internal/app/exposure_confirm.go 逐项绑定工作区、物理目录、宿主、当前配置和目标。执行前重核宿主程序、物理目标与当前配置，变化时作废确认。实物全部核实且登记核对返回同值时，按成功回执处理，后续队列继承本次配置变化。运行 `go test ./cmd/kitmesh -run ProjectConfigurationReadbackAndTargets` 和 `go test ./internal/app ./internal/projection -run 'ProjectInspectionReadbackLateResult|ApplyProjectCodexKeepsUnselectedDiskOverride'` 核对差异、切换、漂移和未选项保留。

| 场景 | 公开入口 |
| --- | --- |
| S1–S3 | `Open`、`Search`、`InspectSurface`、`Model`、`Available`、`PreviewExposure`、`InspectInstallation`、`Load` |
| S4–S6 | `ConfirmExposure`、`SetExposure` 经 `Commit`、`Reconcile`、`InspectInstallation`、两宿主索引与入口 |
| S7–S9 | `PreviewExit`、`ConfirmExposurePlan`、`CancelPreview`、`RecheckExposure`；`WithdrawReviewed` 后提交登记并读回 |
| S10–S12 | `Support`、`SetProjectExposure` 经 `Commit`、`ApplyProject`、项目配置与 `git status --porcelain` |
| S13–S15 | `InspectIndex`、`SetIndexMode` 经 `Commit`、`Reconcile`、`VerifyIndexQuery`、索引目录 `./search` 的两流与退出码 |
| S16 | 同一 `Commit`、`Load`、旧版解码与宿主目录 |
| S17–S20 | `Surface`、`ReviewSession`、`Model`，S18、S19 另由真实宿主新会话提交 `SessionObservation` |
| S21–S22 | `Available`、`Reconcile`、`InspectInstallation`、正式窗口脚本与 Git |
| S23–S28 | `ConfirmExposurePlan`、`RecheckExposure`、`MakeLoadReport`、`Startups`、`StartupTokens`、`LoadHistory.Load`、`Append` 与 `Model` |

- S6 从 `PreviewExposurePlan` 取得 `Impact.Targets`、`PreservedIndexRows` 与 `Skipped`。`Skip.Unchanged` 标出无需受管变更的项。已接管技能未在所选宿主登记时，停用属于无需变更。宿主对外部入口的读取情况须独立核实。手改和冲突仍列出位置与原因。`ConfirmExposurePlan` 一次消费凭据，原件正文、实物或披露变化则整份作废。repo://internal/app/exposure.go 逐宿主先撤回再保存停用。个人已受管槽从按需改为常驻或仅手动时，先核对新入口计划，撤已披露的旧索引行和末位指引，再提交新档并发布读回。改入按需仍先保存，再写入口和索引。repo://internal/projection/index_batch.go 按已确认的槽改索引行，单项选择也保留其余行的字节。撤回失败保留旧入口与按需登记。撤回后提交失败可按普通缺行状态重选。新档已登记但入口未生效时，按 `ClaimSaved` 和逐项读回报告。登记非按需却仍有旧行时保留原行并给出位置。已提交撤回的表字节接续到改档，晚占位逐目标报告。repo://internal/projection/exit_batch.go 按批后登记判断是否还需索引和指引。`ExitGuidance` 披露停用或改档末位负责撤回的宿主与位置。`Work.IndexExit.Retire` 只标在同宿主末位目标上，披露索引去留须按整批目标汇总，见 repo://cmd/kitmesh/index_exit.go 的 `indexCuts`。`Work.RemoveEntryFiles` 是 `EntryFiles` 中待删除的部分，只供确认前披露。撤目录前核实所有产物的归属，未核实的文件保留。运行 `go test -race ./internal/app -run '^TestS6'` 核对重选、取消、过期、两种索引和中断后只补缺项。
- repo://internal/app/exposure_exit.go 的 `PreviewExit(origin, id, action, host)` 与普通改档共用一次性凭据。单停选择一个已登记宿主，全停覆盖全部主张，两者保留管理关系。解除保留仍可定位的原件以及共享入口、独立副本和其他规则消费者。未登记的宿主也要核对残留，入口不存在时不列为缺失。每条旧链接移除授权按原路径列为 `ExitAuthorization`，随管理记录撤销。repo://internal/app/exposure_exit_result.go 按登记读回判定授权结果，同路径的入口撤回不能证明授权已撤销。用 `go test ./internal/app -run TestRemoveManagedSkillReadback` 核对重扫作废、逐项结果与其他消费者。Registry 保留个人原件登记；外部 Git 原件在解除时由确切的旧接管记录写入 `releasedGitOriginal`。重开、项目设置和接管共用根分类，同身份同路径重新接管后清除标记。持久格式见 repo://docs/adr/0008-app-registry-persistence-contract.md §4。失联时逐宿主只读核对入口、两种表和独占规则，含读取缺口即拒绝。只有非空全停、无旧链授权和唯一可移除锚点时，才允许 `FinishRecordOnlyExit` 提交移除管理、主张与目录锚点。本机原件须有已登记的物理目录锚点。停用的披露保留管理记录。单停、全停写入后刷新用法，已核实停用的技能仍在用法中。解除读回成功才刷新，末项解除写入空用法。
- repo://internal/projection/exit.go 披露实际待撤位置。确认重新核对本机原件的物理目录身份、正文摘要、读者和登记。索引行或独占指引段漂移、表无法解析时作废旧确认。按宿主只撤冻结的静态或 CLI 行及独占指引段，再撤入口。剩余字节原样保留，共享指引保持原状；失败后的宿主记为未执行。 同一批量停用按整批结束后的消费者计算独占指引，`ExposureConfirm.ExitGuidance` 披露批尾负责撤回的宿主与位置。停用预检失败时，`InstallWork.ExitIssue` 披露失败文件与操作提示。索引标记或受管入口不可读时保留原始文件系统错误并提示恢复访问，归属或内容冲突沿用对应提示。确认前逐项比对该问题。原问题未变时仅拒绝对应目标，回执沿用同一问题。repo://internal/projection/exit_batch.go 的 `WithdrawNext` 只承接本批已提交的登记、共享索引表与待撤个人指引字节，其他漂移令对应目标停止执行。App 在撤回实物前另核对登记原字节，避免未建模字段从外部变化后仍写入宿主。repo://internal/app/exposure_exit_result.go 分开报告撤回、提交、读回阶段，结果逐项带宿主。共享路径为每个读者提供独立检查位置。重查刷新实物、登记与风险提示，保留原报告且不重放。repo://internal/projection/exposure.go 的 `removeEntry` 在预览与执行共用核对。标记缺摘要或摘要格式无效时点名标记，摘要不符时点名正文；移动整个入口到宿主技能目录之外可继续。以摘要核实的正文头末行判断档位。常驻入口中的 `agents/openai.yaml` 整处保留，移走该文件后可继续。正文缺失且该文件仍在时保留入口。撤回首写前核对本次范围内存在的入口、`agents` 与入口父目录的写入和进入权限。任一目标权限不足时，本次撤回范围内的入口、索引、指引和登记不写。入口缺失时只撤相关残留。撤回先删资源链接和 `agents`，再删正文，最后删标记；完全空的残余入口只撤目录。旧版混合换行入口改档时可按原件的旧版生成字节和摘要核实，生成器与退出核对共用当前分行规则。已打开退出预览时，重新检查按新实物和登记披露，核对通过才发新凭据，须再次确认。撤回失败后的重新检查只更新报告，恢复权限后须重新选择退出动作并确认。repo://internal/app/exposure_exit_recheck_unix_test.go 经停用和解除入口核对真实权限拒绝、缺失入口、混合换行和四种残余状态。旧凭据作废。运行 `go test -race ./internal/app -run '^TestBatch3'` 验证取消、失联拒绝、三种中断及重查恢复。
- 失败结果把中文原因和下一步放在 `Issue.Reason`，系统原文完整保存在 `Issue.RawErr`，宿主读回不明用 `Issue.HostReadUnconfirmed` 表示。纯文本摘要用 `Issue.Detail()`。退出结果逐条保留失败，重复路径按结果项各自归属。真实退出只撤各宿主专属受管入口，共享读者保持保留。撤回索引行时，`ExitItem.IndexRow` 指向该行的技能入口，`ExitItem.Path` 指向保留的表。其他项用 `ExitItem.Path` 定位原位置，`FailedPath` 定位具体失败文件，`UnlistedErr` 单列未分配给结果项的错误。个人档位按 `Readback.RegistryUnknown` 与 `ClaimSaved` 区分登记状态。退出按 `ExitReport.RegistryUnknown` 与 `Stage` 区分。执行点无法核对登记、登记被外部改写或替换后持久化未确认时，登记状态未知。普通写入失败在替换前中止，本次确定未保存。写入依据失效后，后续目标沿用原始原因和状态，已确认保存的目标保持已保存。接管、个人改档和项目设置提交共用登记失败分类。连续批次同时保留不同的无对应项读取错误，逐项已列或相同的错误不重复汇总。入口失败而未核对索引时，索引保留 `Unchecked`。登记权限失败点名登记文件并提示恢复配置目录写权限，其他保存失败提示检查磁盘空间和权限，均保留系统错误链。repo://internal/app/exposure_failure_fields_test.go 核对同一入口多条错误、未列项错误和登记失败状态。
- repo://internal/projection/index_health.go 的 `InspectIndex(host, selected)` 只读登记和该宿主专属根的 `kitmesh-skill-index`，不写文件。缺目录时，无按需主张为零行未生成，有主张为不可用。外来标记、正文改动、双数据文件、无法归属的行和查询链接错误都分别报告。损坏数据的行数为 Unknown。缺查询链接时保留行数和首轮估算，按需开销为 Unknown。静态表超过 50 行只给出 `SuggestCLI`，不自动切换。估算复用 `loadreport.StartupTokens`。
- repo://internal/app/index_actions.go 的 `PreviewIndexMode(host, mode)` 与 `PreviewIndexRepair(host)` 只读披露单个宿主、当前和目标模式、索引目录及 `Skipped`。首次写入 v3 字段时披露 v1/v2 迁移及留存路径。`CancelIndexAction()`、切换或关闭核对范围、重扫均撤销待确认凭据。`ConfirmIndexAction(id)` 一次消费 App 内部保存的预览副本。切换先提交该宿主偏好，修复复核原登记后沿用偏好。`IndexActionResult` 用 `Saving`、`Verifying`、`ModeSaved`、`WriteSucceeded`、`RegistryUnknown`、`RegistryReason` 和 `QueryResult` 分列阶段与结果。登记提交失败时索引保持原状。已保存的偏好在修复失败或查询未通过后保留。`QueryMessage()` 在已写入且查询失败时返回「已写入、查询未通过」，手动查询失败时返回「查询未通过」。查询诊断保留在 `QueryResult`。
- repo://internal/projection/index_action.go 的 `PlanIndexAction` 与 `ApplyIndexAction` 共用索引行准备和写入，只作用于所选宿主的 `kitmesh-skill-index`。单条路径不可收录时列入 `Skipped`，其余有效行可继续使用。无法解码或无法归属的表和外来占位原样保留。诊断给出实际路径、原因、下一步和可用原文。
- Confirm 在索引写完且所选宿主使用 CLI、有按需条目时调用一次 `VerifyIndexQuery(ctx, host)`。用户可用 `RecheckIndexQuery(host)` 只读更新该宿主健康，并在 CLI 模式下显式核对一次。`Open`、`WindowOpened`、`Rescan` 与 `InspectSurface` 的查询执行次数为零。查询首行须为预期的完全匹配路径，返回路径须在索引内、互不重复，受管正文须与登记原件一致。通过时显示「已查到预期技能，正文可用」。后续命中的相关性、排序及整表内容完整性需另行核对。运行 `go test -race -count=1 ./internal/app ./internal/projection ./internal/registry` 核对 S13–S16。
- repo://internal/projection/index_sync.go 的 `SyncIndex(host, committed)` 只接收提交成功后的 Records，按 `IndexModes[host]` 生成、切换或修复该宿主索引，缺省为静态表。只有按需技能各占一行，按目录名排序，其他宿主不变。零行时只删受管文件和空目录，Antigravity 先撤回 repo://internal/projection/rule.go 的受管段。`removeRule` 原地改写，保留段外字节和文件元数据。遇外来占位、无法归属的行、目录里的其他内容、规则段冲突、硬链接或读取中变化时，整处保留并报错。CLI 模式不修改应用内查询工具的权限，工具不可执行时直接失败。
- repo://internal/projection/exposure.go 的 `PreviewExposure` 只读个人范围，项目范围交项目调和。逐项核对目录行、受管身份、所选原件与检出、`Support` 档位、共享读者和同批重复目标，不合格项进 `Skipped`。停用时若共享入口仍供该宿主读取则排除。`Reconcile` 只接受与磁盘登记一致的 Records，复核目标、读者和待写产物后：按需目标先写入口，再逐宿主交 `SyncIndex`；个人已受管技能从按需改为常驻或仅手动是登记顺序的窄例外。repo://internal/projection/index_withdrawal.go 的 `WithdrawIndexChange` 在旧按需登记下先核对新入口计划和已披露的索引目录身份、实物与行内容。撤回后才提交新档，`Reconcile` 再发布并读回入口。 选中技能离开按需且整个入口缺失时，只有与本宿主旧登记路径和原件生成内容完全一致的行可撤。同批离开按需且属于同一宿主与索引目录的目标逐行核对，未选行仍须核实原入口归属。未选入口缺失时，点名该技能和入口路径，提示一起选或删去该行后重选。预览披露待撤行，表变化或入口重现令旧确认失效。内容不符时保留行，报告完整索引路径和具体行或条目，并提示删去该行后重选。停用的撤回、提交与读回沿用退出流程。改档只处理已披露的受管产物。确认时复核读者、入口和 `agents` 的物理身份或缺失状态，并按磁盘重算 `Work.EntryDigest`。每次写入、删除和读回时核对两个目录，本次排他新建的目录绑定新身份。已有入口最后更新根标记。旧档摘要仍在时，只按确切的受管旧档和新档续办。标记已是新档时只补缺，按需和仅手动共用摘要并保留隔离。缺摘要、未知摘要或重选时发现外来文件，均拒绝写入并报告位置。技能改档无法核实归属或继续发布时，提示把指定入口移到所有 AI 的技能目录之外，保留文件，重扫后重选。可继续发布时提示重选。暂存是技能根下的非 Markdown 普通点文件；本进程只清理自己仍持有的暂存。强行中断的暂存保留。根标记与预期的原件资源按完整路径核对，改档和技能更新发现未列入受管产物的旧 `.kitmesh-new` 时，该宿主保留原状并报告路径。摘要与写出共用 `planEntry` 产出的同一份待写清单，覆盖相对路径、生成文件字节、待删项、每个链接的指向，以及链接所指原件项的类型、可执行位、文件字节摘要或其自身链接目标；指向目录的链接只记指向，不追踪目录内后续变化。改档确认的是档位和本次实际写出的内容，不保证未写出的既有资源自预览以来没有变化；`verified` 只表示档位和本次写出的内容读回一致。已接受残留：确认时复核与写入之间的极短窗口内，同一用户的其他程序改动原件不保证被发现，不加锁、快照或监听。复核失败的目标按磁盘保留旧索引行，索引同步失败时依赖撤行的入口不写并附同步错误。解除预览按宿主检查规则：撤后再无按需消费者时，残留或不明的规则列为待撤目标，已确认全缺的项单独列入 `Skipped`。`Withdraw` 首次写入前核对主张仍与确认一致，否则全部记为未执行；随后逐宿主仅删除确认的索引行与独占规则段，再删入口；入口含外来内容即失败，同宿主余下入口记为未执行。索引模式切换与修复的预览同样带出共享读者与写入摘要，确认时复核。运行 `go test -v ./internal/projection -run 'TestS5S12S14|TestS3S4S16|TestS7S9|TestS6|TestS7S12|TestS8Lost|TestS13S15Preview|TestS4Preserves|TestS9StaleExit|TestS15FailedSync|TestS6ConfirmBinds'`。
- repo://internal/projection/antigravity_request.go 的 `ObserveAntigravityRequest(path)` 借 `sqlite3` 以只读不可变方式读取最近一条含完整技能段的请求。请求时间、个人指引是否进入、索引列出或裁剪分列报告，不返回正文。库有 `-wal`/`-shm`、读取中变化或格式无法识别时为 Unknown，并附原因。
- 运行 `go test -v ./internal/projection -run 'S5S13|S13Suggests|S15|S12S7|S12Antigravity|S20'`。repo://internal/projection/index_sync_test.go 在索引目录运行真实 `./search`，核对退出码 0、1、2、诊断零写、修复与撤回。repo://internal/projection/antigravity_request_test.go 用 `sqlite3` 生成合成会话库。
- repo://internal/loadreport/history.go 的 `NewHistory(locations)` 唯一维护配置目录下 `com.dimon.kitmesh/load-history.json`，沿用旧版 JSON 数组与 UTC 整秒时间。`Append` 跳过与该宿主窗口内上一条相同的用法和索引估算，无新增不写文件。损坏或不可读时 `Load` 与 `Append` 都返回错误，原字节不变。只从可读且存在的登记推导空用法。登记缺失、受限或不可读时保留用法历史。
- repo://internal/loadreport/startups.go 的 `Startups(home, since)` 与 `StartupsContext` 只读三种会话格式的普通文件，每文件取首个合格启动时间。后台扫描支持取消，跳过管道和其他特殊文件。`StartupTokens` 按名称、换行和描述的字符数除四向上取整。repo://internal/loadreport/report.go 的 `MakeLoadReport` 按 `now` 的时区取 `FirstDay(now)` 起 30 天。运行 `go test -v ./internal/loadreport` 复跑 S23–S28 的隔离样本。
- #257 后端只读核对实际入口。repo://internal/projection/surface.go 的 `ClaimTargets(records)` 按主张与登记原件列出安装目标，原件失联或宿主不可用分别进 Issues。repo://internal/readmodel/surface.go 的 `Surface` 实现 `personal.Surface[SurfaceFacts, SurfaceReport]`：路径来自目录行、受管个人技能的各检出与偏差样本的实际目标；每宿主给期望档位、索引模式、按 `Target.Root` 与相对目录匹配的读回和点名命令；每维度按样本判定，档位或模式不符为过期，同会话重复或结论矛盾为 Unknown 并保留样本，偏差样本只作反证。
- `SurfacePath.Routes` 按原见路径保留读者或项目候选、工作区、程序安装状态、档位支持和写入受限原因。按宿主筛选不裁掉其他读者。`SurfaceReport.Collisions` 按宿主、去空白并折叠大小写的安装名列出不同物理目标对。项目只与个人和本项目比较。Claude Code 个人遮蔽项目时 `Shadows` 为真，同范围歧义另列。
- 个人核对把 repo://internal/projection/residue.go 的 `InspectResidue` 结果挂到失联原件的 `SurfacePath.Residue`，按所选宿主显示。两种表都保留文件、从 1 开始的数据行号、实际路径和归属歧义。读不到的位置列入缺口，不授予解除资格。扫描受限时 repo://internal/app/app.go 清空旧核对。运行 `go test -count=1 ./internal/app -run 'SurfaceInventoryS1S4|SurfaceResidueS8|S16RegistryInspection'` 核对范围、恢复与零写。
- repo://internal/app/surface.go 的 `InspectSurface(scope)`、`ReviewSession(obs)`、`ObserveAntigravity(path, runtime)`、`CloseInspection()` 只读，结果发布到 `Model().Inspection`；换范围清空旧样本，任何重查都清空 Antigravity 观察。Antigravity 请求绑定范围、运行形态与索引模式，范围不含 Antigravity 时只给原因。形态未知时仍可查看请求事实，不能据此填写三项会话观测。宿主按 `hostprofile.Routes` 的完整路由列读者、项目候选与索引，写资格只决定 `Blocked`；个人期望按受管检出根与相对目录匹配物理目标，旁路路径不按名称继承身份；样本缺平台、宿主版本、运行形态或时间时保持 Unknown。
- repo://internal/app/surface.go 的用法刷新随启动、有实际写入的 `ConfirmExposure` 与 `ConfirmExposurePlan`、读回成功的解除，以及登记受限或上次用法历史读写失败后的重扫运行。历史正常且登记未受限时，普通重扫不刷新用法。登记仍受限时不写历史。历史错误给出文件的完整路径与重新扫描的恢复操作。读写失败保留系统原文。格式或时间无效时不回显解析器原文或历史正文。个人档位重新检查先发布检查结果，再用可取消的后台任务刷新用法。项目档位重新检查只发布项目实物核对。确认发布前完成快照写入。桌面先发布列表和确认，随后发布最新的会话统计，退出时取消会话统计读取。首次启动、登记恢复以及上次用法历史读写失败后的重扫，都会先读完用法历史再发布列表。若此时退出，应用也会等待这次历史读取结束。repo://internal/projection/install.go 的 `InspectInstallationContext` 核对入口正文、标记、策略、索引行和适用指引。`ExitResidue` 核对非按需槽无旧行和孤立指引，也核对停用槽的入口未残留。同宿主仍有已核实的按需消费者时保留共享指引。失败槽只尝试本次确认前的档位，仍须完整核实实物。任一槽或首轮索引估算不明时保留该宿主上一条有效快照。`WithdrawIndexChange` 单独返回索引表是否已改写。索引退场随后失败时，App 仍按已写入处理用法刷新。历史损坏时报表为空。repo://internal/app/load_exposure_test.go、repo://internal/app/load_refresh_test.go、repo://internal/app/exposure_index_scope_unix_test.go 与 repo://internal/app/exposure_exit_scope_unix_test.go 覆盖上述用法和退出边界。重选同档补齐索引行但指引写入失败时保留旧历史，恢复后可刷新核实。repo://internal/app/load_exposure_darwin_test.go 用 macOS ACL 复现索引已写、目录退场失败。
- 运行 `go test -count=1 ./internal/app -run Surface`。repo://internal/app/surface_test.go 核对 S17、S18 判定、S2、S15 读回零写、S23、S26 快照与受限、损坏历史。S18、S19 真实宿主新会话、S20 真实 Antigravity 库与 S22 三端正式窗口仍需前台实测。

- repo://cmd/kitmesh/sourcelist.go 的「使用位置」打开 repo://cmd/kitmesh/surface.go。个人行默认仅个人，项目行默认所属工作区。同源多检出合成一行时，个人行经 repo://cmd/kitmesh/result_inspect.go 的 `inspectRow` 改用受管检出的目录，行编号不变，`DescribeSurface` 在目录认不到行时按行编号认回；未受管检出不继承登记，项目范围仍只按目录认行。repo://internal/app/surface.go 的 `InspectSkill(row, scope)` 在后台重读目录和登记。临时只读登记不改变会话内用于提交的登记基线。菜单「重新扫描」用本轮扫描结果刷新打开的使用检查。弹窗「重查」只更新核对结果和对应的项目配置，不更新主列表的「扫描不完整」。读取问题的系统原文放在技术详情，默认画面只列原因、恢复动作和路径。结果只替换当前请求的 `Inspection`，换范围和关闭不接收迟到结果。repo://internal/readmodel/surface_detail.go 的 `DescribeSurface` 按工作区、物理目录与行归属入口，单个同名入口只列线索，不继承原目标或调用命令。只有当前宿主在当前工作区有对应的同名目标对时才报告同范围歧义。`Detail.Gaps` 只收当前宿主所读入口及其技能目录的问题，技能自身目录的问题对所有宿主保留；`Detail.Entries` 仍列全部入口。`Detail.Blocked` 在个人范围给出个人目录或程序的限制。项目范围只保留程序本身的问题，未检测到程序时 `Path` 为空，个人目录限制只见于 `SurfaceRoute.Blocked`。当前宿主在本范围没有入口，而它读取的技能根、本技能的入口位置或其内部有问题时，`Detail.EntryUnread` 为真，状态为未核实，不能写成尚未安装。`Detail.Unread` 逐条给出原因和路径，已由 `Detail.Blocked` 说明的根问题不重复。入口位置按 `entryName` 的受管目录名匹配，只有这一级目录名忽略大小写，根路径和更深层按原样比较；项目技能根取自 repo://internal/discovery/projects.go 的 `ProjectRoots`。运行 `go test ./internal/app -run 'TestSurface(HostReason|SharedRoot|SkillReason|ProjectReason|EntryUnread|BlockedReason)'` 和 `go test ./internal/readmodel -run TestSurfaceEntryUnread` 核对。repo://cmd/kitmesh/surface.go 在默认画面列出 `Blocked`、`Unread` 和其余 `Gaps`，同一路径合成一张卡并保留各条原因；`EntryUnread` 为真时标题和状态写读不到，优先于先「重新扫描」的提示；未核实且有同名入口时另提示到技术详情核对。运行 `go test ./cmd/kitmesh -skip TestDesktopTray -run 'TestSurface(RescanAndRecheck|EntryUnread|ConflictNote|SamePathOneCard|HostReason|SharedAndSkillReason|BlockedCombinations)'` 核对。repo://cmd/kitmesh/surface_facts.go 分列会话证据与所选请求。技术详情按实际目录、原见路径和工作区匹配 `SurfacePath.Routes`。逐宿主区分共享读者、独立入口与项目候选，分列程序安装、支持档位和个人安装限制。未检测到程序时安装状态未知，写入限制不取消读者身份，项目候选不证明实际读取。个人详情单列指向同一目录或与所选入口同名且有共同宿主的项目候选，按工作区和原见路径去重，不计入当前入口。Claude Code 遮蔽只展示与所选实际目录及工作区匹配的路径对，可与同范围歧义并列。运行 `go test ./cmd/kitmesh ./internal/app -run 'SurfaceMenu|SurfaceFilteredRoutesS4|SurfaceRelatedPathsS4|SurfaceScopeAmbiguityS4|InspectionLateResults|InspectionUnknownRuntime'` 验证重查、焦点、隔离和迟到结果。

## M08 按实际检出和受管原件核对更新范围

repo://internal/personal/update.go 定义 #262 调用约定。App 以 `UpdateSelection` 分列根和原件。Runner 的 `Review`、`Apply`、`Cancel` 分别对应 `ReviewUpdates`、`ApplyUpdates`、`CancelUpdates` 函数类型。只有核对接收路径。两类计划用 `Impact` 保留入口和排除项，`Readers` 列出读者。副本另带登记关联和目录锚点。历史用每项目标的 `RunID`，不能用 `ReviewID` 重放。

运行 `go test -v ./internal/personal ./internal/testkit -run Update`。repo://internal/personal/update_test.go 核对签名和零值。repo://internal/testkit/update_test.go 从 `NewUpdate(t)` 装载双根、别名、接管登记、两版目录与旧历史，经 Projection 写出两种索引并运行 `./search probe`。`NewTransport(x.Remote).Pause(root)` 在本地取回前暂停。`NewWriteGate().Pause(path)` 与同一实例的 `BeforeWrite(ctx, path)` 配对，收到开始信号后放行或取消。

- repo://cmd/kitmesh/sourcelist.go 与 repo://cmd/kitmesh/update.go 共用筛选结果；工具栏提供独立的「全选 / 取消全选」（`App.ToggleSelectAllUpdates` / `SkillReadModel.AllUpdatesSelected`）与按数量更新，同源多根勾选行支持独立展开披露并按原页点击直达 `UpdateCheckout`。repo://internal/readmodel/update.go 按可见行的实际目录判定筛选外根，同源聚合不替其他检出作证。列表只传可见行身份，repo://internal/app/update.go 的 `ReviewListUpdates` 从当前候选或勾选构造范围。重扫后只保留所见身份与绑定仍一致的选择。
- repo://internal/updaterun/ 负责逐项核对与执行。单项已披露计划与新核对一致才能直接执行。取消销毁确认，退出丢弃迟到回调。App 在执行返回后完整重扫一次，包括全部失败。部分失败先重新检查，再单独核对与确认。repo://internal/app/activity.go 从真实历史定位，不用旧计划执行。
- 下表列出 #260 的定向入口。用临时 HOME 和本地 Git，按场景核对实物。无窗结果不能代替正式窗口验收。

| 场景 | 入口与读回 | 定向命令 |
| --- | --- | --- |
| S1–S4、S15 | 搜索、独立全选、阻塞恢复、空/混合范围取消、直达披露与互斥 | `go test -v ./internal/readmodel -run TestHiddenUpdates && go test -v ./internal/app -run 'TestUpdates(S1|S2|S3|S4|Selection|Retain|Changed)' && go test -v ./cmd/kitmesh -run TestUpdateSelection` |
| S4–S7 | 快进、引用、锁、工作树与逐项结果 | `go test -v ./internal/git ./internal/updaterun -run 'TestFastForward|TestS[15]|TestS[67]Runner'` |
| S8–S11 | 两版完整目录、锚点与失败后原件 | `go test -v ./internal/git ./internal/registry ./internal/updaterun -run 'TestStageCopy|TestReplaceCopy|TestS2S9|TestS(9|10|11)Runner|TestS11'` |
| S12、S14 | 刷新入口与索引，运行索引搜索 | `go test -v ./internal/updaterun ./internal/projection ./internal/app -run 'TestS12MixedRefresh|TestS5S12S14|TestUpdateFaultsS14|TestUpdatesDualIndexS12S14|TestUpdatesScanFailureS14'` |
| S13、S17 | 两轮实际操作、历史与定位 | `go test -v ./internal/audit ./internal/app -run 'TestRecordUpdate|TestUpdatesS13|TestFaultHistoryS17'` |
| S15、S16 | 进程退出、重开、单次重扫 | `go test -v ./internal/app ./internal/updaterun -run 'TestUpdatesTerminate|TestUpdatesSelection|TestCancelGit|TestFaultConcurrentWritesS15'` |
| S18 | 无窗检查行内、勾选、全部、共享、部分失败和检查进度。三端实窗另验 | `go test -v ./cmd/kitmesh -run 'TestUpdate(Window|Filter|Busy)|TestFault(GitResults|SixRoots|OnlyCopies|CopyFailures|Kept)'` |
| S8、S13、S18 | 无窗检查场景清单、入口内容与失败监控 | `python3 -m unittest -v script/test_verify_update.py` |
| S8、S13、S18 | 取得 #190 单窗锁后在 Apple Silicon Mac 串行运行，逐景留存截图、语义树、登记与磁盘证据 | `out=$(mktemp -d) && python3 script/verify_update.py --theme light --out "$out" --background && python3 script/verify_update.py --theme dark --out "$out" --background` |

## M09 按原分发名核对交接、续办与撤销

#277 由 repo://internal/app/magpie.go 通过 `Model().Magpie` 发布批次、排除原因、历史错误与备份位置，`MagpiePane` 持有当次预览或操作状态。清单检测和预览共用 repo://internal/takeover/cli.go 的路径。`Takeover.Detected` 只检查清单是否存在。清单移除且已撤销时隐藏顶部提示，设置仍可查看原批。三个入口调用 `PreviewMagpie`。首次打开按原名单预选支持的宿主，显式空表不选任何宿主。改选和 `CancelPreview` 使旧 ID 失效。合格目标非空且同名来源唯一时，`ConfirmMagpie` 才能消费一次确认。执行后重扫当前查询。待继续的原批可继续或撤销，撤销中断只接受同批续撤。切源限定在本批保全的候选目录。操作记录只按备份目录和方向定位。

- repo://cmd/kitmesh/magpie.go 承接顶部提示、逐项披露、选择与结果，repo://cmd/kitmesh/exposure_inline.go 和 repo://cmd/kitmesh/settings.go 接入直链和设置。repo://cmd/kitmesh/window.go 与 repo://cmd/kitmesh/load_report.go 让接管详情和其他模态互斥。
- 无窗运行 `go test -count=1 -v -run Magpie ./internal/app ./internal/readmodel ./cmd/kitmesh`。repo://internal/app/magpie_test.go 覆盖旧确认、操作槽和历史写失败。repo://internal/readmodel/magpie_test.go 核对跨层搜索、切源、实际撤销和阅读目标。repo://cmd/kitmesh/magpie_unix_test.go 用 MyGo Tester 核对三入口、五种中断、失败与续撤。
- #229 S14 在隔离目录运行 `KITMESH_TEST_OFFICIAL_MAGPIE="$cli" KITMESH_TEST_UNDO_EVIDENCE="$out" go test -count=1 -v -run '^TestMagpieWindowS2S4S8S11S15S16$' ./cmd/kitmesh`。`cli` 指向官方可执行文件，`out` 使用绝对路径。按批次号保存部分完成、恢复受阻和续撤完成时的账本、原名单、登记与历史。
- `python3 -m unittest script/verify_takeover_test.py` 不开窗。取得 #190 单窗锁后，Apple Silicon Mac 运行 `python3 script/verify_takeover.py --background --theme light --out "$out" --official-magpie "$cli"`，结束后将主题改为 `dark` 串行复跑。主题只作用于验收构建。每景保存窗口、语义树和磁盘状态，按主题保存前台采样与 S14 摘要。未指定官方命令时只验证替身。

repo://internal/personal/magpie.go 定义 #268 共享签名。#261 的 Selection、Scope 在 personal 包中分别叫 `MagpieSelection`、`MagpieScope`，避开已有改档和检查类型。App 保留自己的 PreviewID。原分发用 DistributionID，组内选择用 GroupID 和 CanonicalPath。MagpieOption 的 Directory 核实候选实物。原名单、停发标识、目标宿主与共享读者分列。批次和登记顺序见 repo://docs/adr/0015-magpie-takeover-recovery.md。

#270 由 repo://internal/registry/magpie.go 接收 Takeover 已核实停发的原件与宿主。普通增量用 `Commit(RegisterOriginals(...))`。同名组用 `Commit(SelectMagpieSource(previous, selected, options))`，首次登记传零值 previous。切换沿用原目录名、主张、停用前档位和候选锚点，登记占位冲突时整次拒绝。重开后 `Load` 读生效来源与 `githubUpstream`，同一实例的 `MagpieOptions(id)` 读候选与各自上游。正文匹配不授予目录更新权。登记持久化未确认时不得安装。

撤销用 `FinishMagpieExit(scope, result, restored, unchangedAdded)` 复用 `FinishExit`。Takeover 核实原分发后传 restored，只列本批新增槽，仅新增管理关系传 Release。repo://internal/registry/exit_original.go 核对撤回回执，解除时只清除 Takeover 确认本批新增且内容未变、锚点匹配且无其他引用的本组扫描登记。Registry 不删除实物。运行 `go test -race -count=1 ./internal/registry -run Magpie`，由 repo://internal/registry/magpie_test.go 核对 S3、S4、S7、S9–S12、S14。

#272 由 repo://internal/projection/magpie.go 接收 Takeover 的 `MagpieSlot`。Takeover 持有确认、批次、官方命令和最新名单，逐槽传入选中分发、原件、原名和保留链接文字。同名组宿主原属另一条记录时，`Prior` 指向该记录，`Agents` 和 `Retained` 对应原分发。`Agents` 为 nil 表示未知，非 nil 空名单表示已核实无余项。`InspectMagpie` 核实名单、原入口、保留链接与内容，区分已交出、仍分发、未知。`PreviewMagpie` 复用个人档位的宿主、读者与原件核对，旧投影可先用 `InspectInstallation` 只读核对。`ReconcileMagpie` 只补稳定提交的已选生效槽，复用 repo://internal/projection/install.go 的入口、索引、规则分项读回。停用、占位、非唯一版本均不写。

repo://internal/projection/magpie_exit.go 的 `StageMagpie` 仅在 undoing 时核实批内身份、宿主、实际根与标记，把入口移至专属根外。repo://internal/projection/magpie_move_darwin.go、repo://internal/projection/magpie_move_linux.go 和 repo://internal/projection/magpie_move_windows.go 排他移动目录。`RestoreMagpie` 只在确证未交回且原位仍空时放回。已交回时传本批新增槽给 `WithdrawMagpie`，复用 repo://internal/projection/exit.go 的索引与规则撤回，保留外部入口。旧投影未登记时只核对实物，有登记时完整回执供 `FinishMagpieExit` 使用。普通改档不提供暂存。运行 `go test -race -count=1 -v ./internal/projection -run Magpie` 复跑 repo://internal/projection/magpie_test.go，按实际平台记录链接、权限及磁盘读回，不代表实窗验收。

#273 由 repo://internal/takeover/batch.go 的 `Start` 执行确认快照，未撤销的重复确认返回原批。撤销完成后可用相同范围开启新批。repo://internal/takeover/journal.go 原子保存 `magpie-takeover-journal.json`，保留旧检查点、整秒时间、原名单、保全证据、组内选择和逐项失败原因。`Current` 只读进度，重开的 running 显示待继续，undoing 只允许续撤。`Details` 读取原记录计数、停用和未选、宿主排除原因及历史错误。

repo://internal/takeover/resume.go 的 `Resume` 依次核实保全、旧名单与保留入口，再经 Registry 提交获准增量。Projection 从已读回的登记补齐入口、索引和规则。旧 projectionInstalled 仅在实物核实后补登记，旧 failed 仅在名单、备份和专属残链匹配时续办。同名组保全本次候选并核实原目标交出后，用所选来源安装组内宿主。会话传入共享 Audit，批次落定后追加一次按原分发记录统计的摘要。运行 `go test -race -count=1 ./internal/takeover` 复跑批次编排与恢复，设置 `KITMESH_TEST_OFFICIAL_MAGPIE` 为官方可执行文件绝对路径后同命令复跑隔离官方进程的四宿主、部分失败、登记、目录归因与历史读回。

#274 由 repo://internal/takeover/preview.go 按声明原名和已核实的所有者别名归组，忽略大小写。确认前按原分发名选宿主，按原件路径选来源。repo://internal/takeover/choice_copy.go 按所有者、仓库和原名分存副本，只还原文件头根级匹配的别名。原备份、名单和摘要保持不变。

repo://internal/takeover/choice.go 的 `SelectSource(group, source)` 接收已保全的副本路径。旧批待选和切换共用该入口。旧批未还原的别名副本须与原摘要一致，通过占位核对后才还原根级名称。清理旧残链时按还原后的副本核对内容。按实际目录和候选锚点核实登记，由 Projection 核对并撤回原组入口，再经 Registry 迁移主张和候选。仅生效项持有组内授权宿主，停用槽不安装。运行 `go test -race -count=1 ./internal/takeover -run TestChoice` 复跑 S6、S7、S13、S14 后端场景。

#275 由 repo://internal/takeover/undo.go 的 `Undo(batchID)` 先保存 `undoing`。同一批次的 `Current` 只读返回已经恢复的项与带位置的受阻原因。按实际进度暂存本批入口，以各自原分发名和原标识调用官方进程。只有确认原分发仍未接手且原位为空，才放回本批暂存。已恢复的分发只补做剩余撤回。

repo://internal/takeover/undo_projection.go 核对原名单、入口和保留项，再经 Projection 撤回暂存、索引行和末位指引。Antigravity 官方实体副本须核实库位标记与内容，Projection 再比对指纹。repo://internal/takeover/undo_registry.go 按原批登记增量解除主张和扫描登记，保留原备份、独立原件及其他引用。全部核实后才保存 `undone` 并追加一次撤销成功摘要。历史写入失败单列。

运行 `go test -race -count=1 ./internal/projection ./internal/takeover` 复跑登记未装、旧投影、同名切源、原位占用、备份或副本变化、部分撤回与重开。以 `KITMESH_TEST_OFFICIAL_MAGPIE=/Applications/Magpie.app/Contents/MacOS/magpie go test -v ./internal/takeover -run '^TestBatchS2S4S8S13S14S16Official$'` 复跑同一官方 4/1 批次的受阻与续撤。可设置 `KITMESH_TEST_UNDO_EVIDENCE` 保存各阶段的隔离账本、清单、登记和历史。

repo://internal/testkit/magpie.go 的 `NewMagpie(t)` 设置临时 Home、配置与独立 PATH。repo://internal/testkit/testdata/magpie.go 编译为隔离替身，只提供样本涉及的 `magpie library` 技能列表和 `library skill agents <name> <a,b|none>`、`rm <name>`、`take-over <name>`。完整名单读 Manifest，变更调用读 Calls。每次用新样本调用 `Checkpoint(t, phase)`，依次可选 planned、originalSecured、legacyRevoked、projectionInstalled。completed 样本已进入 undoing。Journal、备份、入口和 registry.json 均在测试临时目录。

运行 `go test -count=1 -v ./internal/personal ./internal/testkit -run Magpie`。下表列 #261 行为票的公开入口。末列是 #268 可重跑的输入或签名检查，取对应名称替换命令中的 Magpie。行为结果、官方进程和三端实窗需另验。

| 场景 | 公开入口与行为读回 | 合同检查 |
| --- | --- | --- |
| S1 | PreviewMagpie、CancelPreview、Model 对照三处入口与过期选择 | TestMagpieSignatures |
| S2 | ConfirmMagpie、Load、InspectInstallation 对照剩余名单与专属链接 | TestMagpieCLI |
| S3 | PreviewMagpie、Available、Readers、Load 对照 offHere 和旧档 | TestMagpieInventory |
| S4 | Start、Undo、History 对照原名、名单、备份与规则 | TestMagpieCLI |
| S5 | Current、ResumeMagpie 对照共享读者和旧链目标 | TestMagpieCLI |
| S6 | Preview、Start、SelectSource、Undo 对照组内目标与各自原名 | TestMagpieInventory |
| S7 | SelectMagpieSource、Model、Load 对照保留候选与占位 | TestMagpieInventory |
| S8 | Start、Model、History 按原记录核对部分完成 | TestMagpieSignatures |
| S9 | Open、Current、Resume 对照四个检查点、命令次数与实物 | TestMagpieCheckpoints |
| S10 | Commit、Reconcile、InspectInstallation、Undo 对照缺件与登记 | TestMagpieCheckpoints |
| S11 | UndoMagpie、Open、Current、History 核对续撤与原名单 | TestMagpieCheckpoints |
| S12 | Undo、Withdraw、Load 核对暂存、占位、备份与副本 | TestMagpieCheckpoints |
| S13 | Open、Search、Browse 核对共享路径、计数与阅读目标 | TestMagpieInventory |
| S14 | ReadEvidence、Load、CompareCopies 对照本地 Git 与副本 | TestMagpieInventory |
| S15 | RecordOneClickTakeover、History 对照方向、计数与备份 | TestMagpieSignatures |
| S16 | 三端正式主窗逐端确认、重开、续办、撤销，留存路径和权限证据 | TestMagpieSignatures |
