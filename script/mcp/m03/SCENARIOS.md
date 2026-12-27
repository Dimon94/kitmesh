# #278 M03 合同与场景索引

## 三个独立接手点

| 后续票 | 写入目录 | 接手入口 |
| --- | --- | --- |
| #281 | `internal/mcp/definition/` | `Parse` 产出规范化 `Definition`，`Convert` 在两种 `DraftInput` 之间转换。两者共享单台服务器的输入校验。 |
| #282 | `internal/mcp/transport/` | `Open` 消费同一份已校验 `definition.Definition`。在同一次 `Session` 内使用 `ListTools`、`CallTool` 和 `Close`。 |
| #283 | `script/mcp/m03/` | `samples` 生成合成单服务器输入。`start` 接收一个样本及调用者提供的隔离目录。`Endpoint.server` 返回实际的环回地址或隔离命令配置，`events` 提供内存观察，`close` 释放端点。 |

每条调用路径使用新样本和新连接。`Endpoint.connection` 是本轮受控对端绑定的连接标识。`Event` 依次记录运行、连接、协议、列举、调用及结果。列举阶段汇总真实工具名，调用和结果用同一调用标识配对。调用方从实际收到的结果构造 `Stage.RESULT`，再传给 `judge_receipt` 核对。同一工具的多条路径各自产生回执。`Verdict` 只记录协议、阶段、匹配、次数和错误类别。合成变量值、挑战及原始响应留在内存。

## S1–S8 对应的签版观察

| 场景 | 需要观察的结果 | 后续票 |
| --- | --- | --- |
| S1 | stdio 空串、引号、Windows 路径、引用与等号逐项保留。改名重开核对身份、分配、备注、毫秒超时与零启动。 | #281、#282、#287、#288、#290 |
| S2 | HTTP 分别返回 JSON 与事件流。核对引用头、会话、唯一目标工具和两条新连接各自的挑战。 | #281、#282、#283、#287、#288、#290 |
| S3 | 旧版 SSE 使用相对消息地址，两次请求验头，原流返回本轮结果。切换后保留身份与分配。 | #281、#282、#283、#287、#288、#290 |
| S4 | 非法输入定位且保留原文。取消后核对原定义与宿主配置，以及零待办、启动和连接。 | #281、#282、#287、#290 |
| S5 | 重名、占位、漂移与中断各自区分，核对写入次数及旧键和邻项。 | #287、#288、#290 |
| S6 | 嵌套大整数原值保留，备注和暂停零宿主写入，旧稿无法恢复已撤回的分配。 | #281、#287、#288、#290 |
| S7 | 分阶段记录负向结果。拒绝错连接、错调用和旧挑战，修正后分别核对新会话与 stdio。 | #282、#283、#290 |
| S8 | 不兼容时首写前指出宿主与字段，兼容后两端读回，无分配切换清掉旧分支字段。 | #281、#287、#288、#290 |

仓库根目录运行 `go test -v ./internal/mcp/definition/... ./internal/mcp/transport/...` 和 `python3 -I -B -m unittest discover -s script/mcp/m03 -p check_contract.py -v`，将 HOME、配置和临时工作目录指向隔离目录。Python 检查通过环回连接和受控 stdio 子进程读取合成回执。

## 原生编辑与调用分开验收

在同一干净提交上使用正式自动化主窗。设置 `window` 为该平台的窗口路径，`out` 为工作树外的脱敏证据目录，`scratch` 为用户目录外的隔离临时目录。使用隔离测试账号和只允许合成端点的环境。Claude Code 由 PATH 提供，禁止个人配置、钥匙串与外部服务。

```sh
for n in 1 2 3 4 5 6 7 8; do
  python3 -BS script/verify_mcp.py run "M03-S$n" "$out" --binary "$window" --scratch "$scratch"
  python3 -BS script/verify_mcp.py readback "M03-S$n" "$out" --binary "$window" --scratch "$scratch"
done
```

`journey.py` 通过可访问控件编辑，按 screen 事件中的文件名回查逐屏 PNG、控件和焦点。S5 用共用 Panel 入口在真实替换后停止，再从窗口按回执处理。S6 用另一窗口撤回分配。S2、S3、S7 每条路径都另起端点，保存和重开期间须零连接。`probe/main.go` 从 Library.Read 的受管定义调用 Open。Claude Code 自行加载个人配置，受控模型只发请求。`calls.py` 用实际返回值和本轮端点事件核对唯一列举、调用次数及挑战。只保留阶段、类别和计数。缺任一路或只运行窗口模式时调用结论为 Unknown。

诊断端点时，可在隔离环境单独构建 `go build -o "$probe" ./script/mcp/m03/probe`，从仓库根执行以下命令。它通过 Library.Save 准备全新的合成登记，不计作窗口证据。

```sh
PYTHONPATH=script python3 -BS - "$probe" <<'PYTHON'
from pathlib import Path
import sys
from mcp.m03.calls import isolated
for client in ("go", "claude"):
    for scene in ("S2", "S3", "S7"):
        isolated(Path(sys.argv[1]).resolve(), scene, client)
PYTHON
```
