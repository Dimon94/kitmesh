# M05 场景索引

M05-S1 至 S12 来自 #304 Testing Decisions。本表只冻结编号、Go 落点与对端夹具；业务断言归后续票，同号 MyGo 主窗旅程在 #305 共享接入后补齐。

stdio 关闭先关标准输入，给服务端留出退出时间。Unix 只终止本次启动的进程组，Windows 只终止本次 Job Object。确认直接子进程已回收、组内无存活进程、管道和回收协程已结束后，才报告连接已关闭。超时保留清理凭据。已知限制：主动脱组或守护化的进程可能继续运行，KitMesh 不追踪或终止它们。

复跑：

- 签名与拒绝桩：`go test -v -run M05 ./internal/mcp/transport/ ./internal/mcp/run/ ./internal/app/`
- 对端夹具：`cd script/mcp/m05 && python3 -B check_fixtures.py -v`
- 访问哨点（S9、S10、S12）：`cd script/mcp/m05 && python3 -B check_access.py -v`；观察命令见 `access.py` 头注释。
- 仅列举对端（S1–S4、S8）：`cd script/mcp/m05 && python3 -B check_peer.py -v`
- 屏障（S5–S7、S11）：`cd script/mcp/m05 && python3 -B check_barrier.py -v`

| 编号 | 主题 | Go 落点 | 对端夹具 |
| --- | --- | --- | --- |
| M05-S1 | 隔离 stdio、两轮不同进程、零调用 | `transport.Open`、`run.Run.Start` | `wrong-connection`、`call-violation`；`peer.py`：`stdio-round-1`、`stdio-round-2` |
| M05-S2 | HTTP JSON 与事件流、旧 SSE、两页及空数组 | `transport.Session.ListTools` | `empty-tools`、`two-pages`；`peer.py`：`http-json-two-pages`、`http-stream-two-pages`、`http-empty`、`sse-relative` |
| M05-S3 | 配置、启动、连接、握手、列举、超时分类 | `transport.Failure`、`run.Row.Problem` | `missing-page`；`peer.py`：`refused`、`missing-endpoint`、`protocol-mismatch`、`repeat-cursor`、`list-timeout` |
| M05-S4 | 初始化或列举 401/403 | `run.Auth` | `peer.py`：`init-401`、`init-403`、`list-401`、`list-403` |
| M05-S5 | 六项全集、峰值三个名额、乱序归行 | `run.Selection.All`、`run.Run.Rows` | `barrier.py`：峰值、逐项补位、流/目录/后代分别延迟 |
| M05-S6 | 取消、旧轮不能覆盖新轮 | `run.Run.Cancel`、`run.Row.Target` | `wrong-round`；`barrier.py`：分阶段取消、排队零启动、迟到旧轮事件 |
| M05-S7 | 重新核对、切离、托盘隐藏、关窗与退出 | `app.App.HoldMCP`、`LeaveMCP`、`WaitMCP` | `barrier.py`：延迟后代、迟关流、迟删目录（不只数直接子进程） |
| M05-S8 | 工具描述与参数摘要文案 | `transport.Tool` | `peer.py`：`BOUNDARY` 边界工具 |
| M05-S9 | 暂停且分配、启用但仅入库 | `run.Target` | `access.py`：`paused-assigned`、`inventory-remote`、`assigned-confirmed` |
| M05-S10 | 开始时重读、清单变化需重选 | `run.Run.Start` | `access.py`：`stale-checklist` |
| M05-S11 | 清理受阻、重查、释放补位、Done 只完成一次 | `transport.Cleanup.Check`、`run.Run.CheckRelease`、`run.Run.Done` | `blocked-release`；`barrier.py`：握手失败与列举成功后分别延迟释放、受阻时取消 |
| M05-S12 | 隔离目录键冲突、外部目录零写入 | `transport.Open` | `access.py`：`home-conflict`、`tmp-conflict`、`isolated-normal` |

## 写集

- 传输：`internal/mcp/transport/cleanup.go`、`cleanup_test.go`。
- 面板合同：`internal/mcp/run/`。不改 `internal/mcp/panel/`。
- 应用：`internal/app/mcp.go`、`mcp_test.go`。不改 `cmd/kitmesh/`。
- 对端：`script/mcp/m05/`；可改 `script/mcp/m03/` 原夹具，`script/mcp/m03/check_contract.py` 须保持通过。
