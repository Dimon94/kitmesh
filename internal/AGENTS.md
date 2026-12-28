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
- `personal/discovery.go` 定义 `ScanResult` 和 `Document`。只按目录打开登记原件，非目录逐项报告。同根按物理身份计一次，首个原见入口另存其他别名，跨根保留各安装和宿主。`Dir` 使用磁盘实际拼写，非 Git 原件沿用 `Root` 中登记的路径作为来源键。工作树另列，保留无技能的根和 origin 是否读取失败的事实。`Document.Files` 列出可选文本文件名。
- `personal/identity.go` 定义 `LocalEvidence` 和 `Catalog`。上游关联随行展示和搜索，不赋予 `SkillID`。登记和进度中的副本关联仅用于本轮核准且身份匹配的原件。受管标记按核准的登记根对应到实际目录，再核对技能身份和检出。无批次的副本按登记父目录判断历史匹配资格，按实际目录读取正文。接管完成后，原入口归入该副本行，保留原检出。未接管的库入口沿用自己的明确关联。安装按 `RowID` 关联展示行。
- `personal/reader.go` 固定 `Open`、`Browse` 和 `Reader` 的参数。App 和读模型各自定义返回类型。
- `testkit/fixture.go` 提供 `New(t)` 创建隔离目录，`Write(t, path, text)` 写入样本，`Repository(t, root, origin)` 提交本地目录，`Git(t, root, args...)` 操作样本历史。只传测试目录。用 `go test -v ./internal/testkit -run TestIsolatedCheckout` 复跑 `fixture_test.go` 的磁盘与 Git 读回。

## 调用面与用法估算共享值

- `personal/surface.go` 定义个人与项目选择、撤回明细、索引健康和会话证据。`SessionObservation` 绑定单一会话维度和实际目录。`personal/registry.go` 的 `Observation` 继续表示逐检出 Git 检查结果。
- `personal/source.go` 的 `Impact` 复用 `InstallTarget`，分别披露实际目标、保留读者、版本候选、索引变化和未执行项。首装继续按本轮 `InstallTarget.Work` 执行。`personal/surface.go` 的 `ExitScope` 单列旧主张、索引变化和获准撤回的实物，供 `Withdraw` 与 `FinishExit` 共用。
- 改档、项目设置与退出复用 `registry.Change`。窗口确认复用 `app.PreviewID`。可选宿主经 `Available` 取得，需解释阻断时用 `InstallOptions`。阻断只供展示。
- `personal/usage.go` 共用 `LoadSnapshot`、`StartupRecord` 和 `EstimateTokens`。调用方传字符数。启动样本只携带宿主和时间。
- `testkit/surface.go` 的 `NewSurface(t)` 装入两份物理检出、共享入口、含上次启用档的登记和两种索引文件。`SessionObservations` 生成三项合成证据。运行 `go test ./internal/personal ./internal/testkit` 核对共享值、只读入口和样本。

### 宿主能力与实际入口

- repo://internal/hostprofile/available.go 的 `Inspect` 分别读回四个宿主的程序路径、程序问题与专属根问题。首装用 `InstallOptions` 返回的可选档案和只展示的 `BlockedHost`，或用 `Available` 取得可选档案。`ProfileFor` 提供磁盘读回所需的静态专属根和个人规则路径。
- repo://internal/personal/profile.go 的 `Host.ProjectSupport` 统一判定项目档位与拒绝原因。登记解码只核对档位。展示及项目执行用 `Profile.ProjectSupport` 绑定本轮实际工作区和入口，另外核实宿主资格。恢复个人停用目标用 `Claim.ResumeLevel`。
- Discovery 从 `ProjectDiscoveryFolders` 取得扫描位置。`Profile.Readers` 按原见入口和实际工作区分别披露已归因读者和版本候选。`ProjectCommand` 用原文的 `InvocationName` 给 Pi 和 Codex 提供提示。命令结果归独立会话证据。

### 个人受管入口、撤回与限定刷新

- repo://internal/projection/surface.go 的 `PreviewExposure` 接受逐目标实际原件或入口、宿主和档位。repo://internal/projection/surface_readers.go 核对原见位置与全部保留读者。返回的影响绑定同一 Projection 本轮确认。调用方负责当前 PreviewID、取消和操作互斥。确认时传当前 Catalog 和旧 Records 调用 `ValidateExposure`，再提交接管或启用档位。首次接管沿用 `RegisterOriginals`，已有接管用 `SetExposure`。切换索引模式用所选宿主的 `SetIndexMode`。模式与修复影响中的目标只披露索引和规则。显式首装与补齐继续走 `PreviewInstallation`、`Install` 和原 Work。
- repo://internal/projection/reconcile.go 的 `Reconcile` 只消费已确认目标及成功提交的 Records。repo://internal/projection/surface_entry.go 核对接管关系、标记、正文摘要、策略和完整资源路径。专属旧链只在指向同一核实原件时可替换。启用、切档和模式调和分别读回入口、索引、规则。旧链只在这些适用栏核实后结束，外部占位与不明整表单独报告。晚冲突按目标分列。命令是否可用由索引单独核实。
- repo://internal/projection/withdraw_plan.go 以旧登记披露完整退出范围。repo://internal/projection/withdraw.go 的 `Withdraw` 按宿主先处理适用规则、再处理目标行、最后撤入口。每项按宿主、种类和路径报告撤下、保留、缺失、失败或未执行。repo://internal/projection/exit_residue.go 逐宿主核对失联锚点、两种表、规则及交接，全空才给 RegistryOnly。只有 `Withdrawal.Verified` 才交 `FinishExit`。混合操作先完成并提交退出，再提交启用并调和。失败重读实物和登记，重新选择后才执行。
- M08 从确认且核实成功的检出或副本传 `[]personal.Checkout` 给 `PreviewRefresh`，再用已成功提交的 Records 调用同一 `Reconcile`。刷新限定既有合格入口；失败栏与上游结果分开。M09 和盘点用 `hostprofile.Inspect`、`InspectDistribution(id, host, records)`、`InspectExpectedIndex` 及 `InspectDiscoveryRule` 分读资格、实物归属、停用和规则。会话结果需要独立证据。
- repo://internal/projection/exposure_test.go 和 repo://internal/projection/exposure_scope_test.go 通过真实 Commit 与两种索引核对上述合同。运行 `go test -v ./internal/projection -run '^TestExposure'`。repo://internal/projection/exposure_sample_test.go 在 `KITMESH_256_EVIDENCE` 指定目录生成四宿主两模式的 S18 样本。CLI 用 `KITMESH_254_SEARCH` 指向已构建的本机 #194 查询工具。

### Pi 和 Codex 项目本机用法

- #255 的 `ApplyProject` 和 `InspectProject` 绑定实际工作区、原见入口和同一宿主能力表。Pi 将用户级扩展和按工作区筛选的静态索引写入用户侧。Codex 合并用户配置中的目标 `skills.config` 项。调用者逐项核实磁盘后交 `SetProjectExposure`，再重读登记。运行 `go test -v ./internal/projection -run '^(TestProject|TestCodexProject)'` 复跑项目 Adapter。

### 个人技能索引与 Antigravity 证据

- repo://internal/projection/index_health.go 的 `InspectExpectedIndex` 按本宿主登记读回实际模式、行、命令和估算。没有登记期望时用 `InspectIndex` 观察实物。`InspectIndexInventory` 同轮披露两种表的完整目标、归属问题和表错误。`SuggestCLI` 只依据可读静态表条数。用法估算按宿主取一次 `StartupTokens`。
- repo://internal/projection/index_change.go 的 `PreviewIndex` 接收个人宿主、动作、确定的入口目标和旧登记。`IndexPlan.Change` 披露完整前后行，`RuleImpact` 披露规则位置、指引与撤销方式。先确认，再按所选动作交 `ApplyIndex` 或 `WithdrawIndex`。切换以成功提交的偏好为准。普通调和只合入核实成功的目标。明确修复才可按完整期望重建可归属损坏表。撤回用旧登记，末位先撤规则段，再撤索引。调用方据这两项结果决定能否继续撤入口并提交退出。
- repo://internal/projection/rule.go 的 `InspectDiscoveryRule` 只核对成对规则段。首次追加等索引可用。末项撤回保留段外字节、现有文件身份和权限。repo://internal/projection/request.go 的 `InspectAntigravityRequest` 以只读方式查询所选原生记录。结果含时间、规则和普通索引线索。面板按 `RequestEvidence.For` 绑定当前选择并在关闭时释放。
- 从隔离用户目录运行 `go test -v ./internal/projection`。S14、S15 用 `KITMESH_254_SEARCH` 指向本机已构建的 #194 查询工具。用 `KITMESH_254_EVIDENCE` 保存生成目录的查询两流、状态和正文。S20 仅生成合成 SQLite 样本。

## 少加载与用法历史

- repo://internal/loadreport/history.go 独占应用数据目录中的 `load-history.json`。同一应用会话共用一个 `New(dataDir)` 实例。`Append` 接收已核实的个人用法。已管理宿主的空技能表示确认解除最后一项，登记受限时跳过追加。读取或保存失败时，调用方撤下旧报表。
- repo://internal/loadreport/startups.go 的 `Startups(home, since)` 仅读 Claude Code、Codex 和 Pi 的本机启动线索。扫描结果只含宿主和时间。
- repo://internal/loadreport/report.go 的 `FirstDay(now)` 供扫描和报表共用。`MakeLoadReport` 按启动时有效的用法计算合计、每日柱和逐宿主行。`StartupTokens` 与索引共用 `personal.EstimateTokens`。用 `go test ./internal/loadreport` 复跑 repo://internal/loadreport/loadreport_test.go 的 S23–S28 隔离样本。

## 手动项目、逐检出观察和来源映射

- repo://internal/discovery/project.go 的 `ProjectRoot(home, path)` 先打开所选目录。路径清理改变目录身份时，以实际路径登记。新增、自动发现和恢复旧项目都先判定目录资格。失联或禁用只阻止扫描，保留登记。
- 同一用户会话共用一个 `registry.New(locations)` 实例。先 `Load()`，再用 repo://internal/registry/commit.go 的 `Commit(change)` 提交 `AddProject(root)`、`RemoveProject(path)` 或 `PutObservation(value)`。移除只认手动项。检查方先核对身份，按 `CheckoutRoot` 交单槽观察。完成时间按旧格式存 UTC 整秒。
- 来源映射沿用同一 `Commit`。`AddMapping(path, target)` 不覆盖已有目标。`RemoveMapping(path, target)` 按展示时的安装规范路径、来源键和相对目录删除，无需安装仍在。只有 `err == nil` 才发布返回的记录并追加历史。`errors.Is(err, registry.ErrNoChange)` 表示重复同值或移除缺项，未写入。目标不符时重新读取并选择。
- repo://internal/registry/registry.go 保留已知字节，按来源版本读回。提交检测到外部漂移或替换后未确认持久化时，须重新 `Load` 再选择。repo://internal/registry/replace_unix.go 在替换后同步目录，repo://internal/registry/replace_windows.go 执行同卷写穿替换。
- 运行 `go test -v ./internal/registry ./internal/discovery`。`project_test.go` 检查路径边界，`registry_test.go` 与 `commit_test.go` 对照旧档、原件、写入失败和两种提交顺序，`replace_test.go` 验证替换后持久化未确认的读回。
- 运行 `go test -v ./internal/registry -run Mapping`。repo://internal/registry/mapping_test.go 核对逐位置增删、四种旧登记交错提交、无变化零写和拒绝误删。

## 调用面登记与退出

- repo://internal/registry/exposure.go 的 `SetExposure` 保存已接管技能的个人启用档位。恢复时取 `Claim.ResumeLevel`。初次接管沿用 `RegisterOriginals`。项目改档在调和回读后交 `SetProjectExposure`，常驻撤销单槽例外。个人 `SetIndexMode` 的偏好跨零条索引保留。
- 停用或解除使用 `FinishExit`。先用确认时的旧主张和接管关系限定撤回，核实整个范围后传回按宿主、种类和路径区分的结果。失联只去登记时，`ExitScope.RegistryOnly` 指向已经核实的唯一失联原件锚点。停用保留接管及上次启用档位。解除只移除所选接管及相关主张和旧授权。
- 应用只用成功提交或重读的记录计算用法。全停保留主张，末项解除后才按空用法处理。受限、撤回失败或登记保存未核实时重读实际状态。运行 `go test ./internal/registry -run '^TestExposure'` 核对指定槽、升级与退出。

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

## 主窗口调用面盘点与新会话

- repo://internal/app/surface.go 用同一轮目录和登记读回个人、项目入口及两种索引。按实际工作区、宿主和原见路径核实。保留物理目录、同根别名、版本候选、读者、缺件及冲突。repo://internal/readmodel/surface.go 的 `Surface` 从未筛选库存取行详情，索引用完整文件路径关联。repo://internal/readmodel/browse.go 的 `BrowseSurface` 在原查询上应用来源、宿主、状态和实际工作区交集。具体工作区可越过浏览代表。
- repo://internal/app/surface_evidence.go 的 `ReviewSession` 只消费当前目标范围的独立证据索引。`SelectSessionRuntime` 绑定平台、宿主版本与形态。repo://internal/readmodel/session.go 按目录及正文身份、路径、实际档位、模式、时间及轨迹判定每个维度。按需与点名的命中轨迹须指向盘点中可按物理归属核实的独有资源。冲突双方保留。切换、关闭、刷新释放旧证据。Antigravity 用 `ReadAntigravityRequest` 独立读取所选请求。
- repo://cmd/kitmesh/surface.go 在原主窗口显示盘点和会话核对。首装或操作结果用 `ReviewInstallation` 或 `OpenSurfaceReview` 打开同一个视图。只读重查用 `Rescan`。
- repo://internal/app/usage.go 在启动及确认操作后的 `RefreshLoadReport` 中追加可核实用法，使用同一个 LoadHistory。只读重查只读取统计；受限或无登记时不追加。报表或错误通过 `Model().LoadReport`、`LoadReportError` 发布。
- 复跑 `go test -v ./internal/app -run '^TestSurface'`。设 `KITMESH_257_S18_MANIFEST` 可连接 #256 已生成的隔离实物清单。repo://script/verify_desktop.py 的 `--surface` 从各端正式窗口检查实际范围、三格 Unknown、返回阅读与重开。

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
- repo://internal/app/app.go 的 `refresh` 将同一取消信号传给 `ScanProjectsContext`、`ScanContext`、`ReadEvidenceContext` 和检出检查。Discovery 与 Identity 共用 `git.CommandContext`。退出时回收正在读取配置或历史的进程，停止调度下一根。
- repo://cmd/kitmesh/main.go 通过同一窗口的显示、隐藏与关闭事件通知 App。常驻关窗用 `WindowClosed` 保留进度。实际退出由唯一的 `OnWillQuit` 调用 `TerminateInFlight`，取消并等待 Git 回收。实际退出也取消在读来源，等待本会话暂存释放，保留已落位检出。后台投递与释放不等 UI 回调。
- repo://cmd/kitmesh/check.go 显示目录结果和恢复动作。repo://internal/app/check_test.go 核对开窗、同源多根、项目交错和副本。repo://internal/app/check_unix_test.go 读取真实传输进程。repo://script/verify_desktop.py 使用隔离的本地上游，核对搜索、检查、收起摘要、原文、关窗以及引用与文件。
