# Magpie 按原分发记录交接与恢复

Status: accepted

Related: [#261](https://github.com/Dimon94/kitmesh/issues/261)、[#268](https://github.com/Dimon94/kitmesh/issues/268)、[ADR 0008](0008-app-registry-persistence-contract.md)、[ADR 0012](0012-unified-managed-projection-and-static-skill-index.md)

## Context

旧 Swift 在安装后保存登记。repo://KitMesh/MagpieImport/MagpieOneClickTakeover.swift 的四个中断点包括投影已存在而登记尚未保存。M09 沿用 #249 的登记与限定调和顺序。名单、入口与登记分开写入，中断时可能只有一方已完成。同名候选还可能共用一个生效入口。

## Decision

### 1. 新写先登记再调和

一次确认绑定原分发名、所选宿主、同名来源、内容、物理路径、读者和保留影响。先核实备份和必要副本，保存 originalSecured。仅通过 Magpie 官方命令停发，保留原标识与余下名单。命令成功即保存 legacyRevoked，再核实名单及入口。登记增量经 Registry 提交并确认持久后，Projection 才按批准范围调和。入口、索引和适用规则均核实才记 completed。登记未确认时不安装。

### 2. 旧投影按事实恢复

沿用 magpie-takeover-journal.json、ISO 8601 时间、原子保存和登记 v3。Takeover 独占批次与备份。打开只读，running 显示待继续，损坏时禁止覆盖。显式继续先读实际名单、登记和实物。legacyRevoked 可能已登记，旧 projectionInstalled 可能只缺登记，核对归属与内容后只补缺口。旧 failed 仅在确证已停发且符合专属残链记录时按 legacyRevoked 复核。保留其他失败。禁止重放已达成的动作或另存同步标志。

### 3. 撤销先暂存再核实

先持久保存 undoing，禁止新交接。只反转本批变更。Projection 暂存已匹配的自有入口。Takeover 按原名和原标识恢复分发，核实名单、入口及保留项后才完成撤回并由 Registry 解除对应增量。恢复失败时仅在确认未交回且原位仍空时放回。占位或归属未知则保留现场、暂存和登记，禁止重建冲突入口。已恢复分发只补解除缺口。逐项保存 undone，全部核实才结束，保留备份。

### 4. 按原分发记录计数

同名组先保全各候选，按各自名单停发。仅选中来源使用原名和组内授权宿主并集。沿用 magpieOptions 和目录锚点。保全候选与生效版本分列，宿主明细不增加计数。停用、未选单列。沿用 one-click-takeover 的 takeoverSummary，撤销全部核实才报成功。历史失败单列，历史不授权恢复。

## Consequences

### 正面

新旧批次共用恢复入口，重开可区分待继续和待续撤。

### 负面 / 成本

每次续办需要核对多方实物。无法证明归属时该项保持受阻。

### 边界

本决定替代 ADR 0012 中新交接先安装后登记的顺序。普通改档、既有持久格式和共享入口权限不变。真实进程与三端窗口由行为票验收。
