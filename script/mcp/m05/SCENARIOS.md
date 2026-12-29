# M05 场景索引

M05-S1 至 S12 来自 #304 Testing Decisions。本表只冻结编号、Go 落点与对端夹具；业务断言归后续票，同号 MyGo 主窗旅程在 #305 共享接入后补齐。

复跑：

- 签名与拒绝桩：`go test -v -run M05 ./internal/mcp/transport/ ./internal/mcp/run/ ./internal/app/`
- 对端夹具：`cd script/mcp/m05 && python3 -B check_fixtures.py -v`
- 访问哨点（S9、S10、S12）：`cd script/mcp/m05 && python3 -B check_access.py -v`；观察命令见 `access.py` 头注释。

| 编号 | 主题 | Go 落点 | 对端夹具 |
| --- | --- | --- | --- |
| M05-S1 | 隔离 stdio、两轮不同进程、零调用 | `transport.Open`、`run.Run.Start` | `wrong-connection`、`call-violation` |
| M05-S2 | HTTP JSON 与事件流、旧 SSE、两页及空数组 | `transport.Session.ListTools` | `empty-tools`、`two-pages` |
| M05-S3 | 配置、启动、连接、握手、列举、超时分类 | `transport.Failure`、`run.Row.Problem` | `missing-page` |
| M05-S4 | 初始化或列举 401/403 | `run.Auth` | 无 |
| M05-S5 | 六项全集、峰值三个名额、乱序归行 | `run.Selection.All`、`run.Run.Rows` | 无 |
| M05-S6 | 取消、旧轮不能覆盖新轮 | `run.Run.Cancel`、`run.Row.Target` | `wrong-round` |
| M05-S7 | 重新核对、切离、托盘隐藏、关窗与退出 | `app.App.HoldMCP`、`LeaveMCP`、`WaitMCP` | 无 |
| M05-S8 | 工具描述与参数摘要文案 | `transport.Tool` | 无 |
| M05-S9 | 暂停且分配、启用但仅入库 | `run.Target` | `access.py`：`paused-assigned`、`inventory-remote`、`assigned-confirmed` |
| M05-S10 | 开始时重读、清单变化需重选 | `run.Run.Start` | `access.py`：`stale-checklist` |
| M05-S11 | 清理受阻、重查、释放补位、Done 只完成一次 | `transport.Cleanup.Check`、`run.Run.CheckRelease`、`run.Run.Done` | `blocked-release` |
| M05-S12 | 隔离目录键冲突、外部目录零写入 | `transport.Open` | `access.py`：`home-conflict`、`tmp-conflict`、`isolated-normal` |

## 写集

- 传输：`internal/mcp/transport/cleanup.go`、`cleanup_test.go`。
- 面板合同：`internal/mcp/run/`。不改 `internal/mcp/panel/`。
- 应用：`internal/app/mcp.go`、`mcp_test.go`。不改 `cmd/kitmesh/`。
- 对端：`script/mcp/m05/`。不改 `script/mcp/m03/`。
