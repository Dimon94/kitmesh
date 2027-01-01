# KitMesh

**One toolkit. Every agent.**

![KitMesh Logo](docs/product/assets/brand/kitmesh-logo-rounded.png)

KitMesh 统一管理 Codex、Claude Code、Pi 和 Antigravity 的 Skill 与个人 MCP 服务器配置。你可以查看技能来源、控制各宿主的可见性、在更新前核对本地修改，并在资源库中编辑与按宿主分配 MCP 服务器。CLI 管理仍在规划中。

## 从旧版迁移

首次启动 KitMesh 前，退出 Reefward 和 KitMesh，先运行 `python3 script/migrate_to_kitmesh.py` 查看受影响的文件和链接。确认后执行 `python3 script/migrate_to_kitmesh.py --apply`。如果目标已存在，脚本会停止，不会合并两套数据。

迁移会移动应用支持目录，更新受管技能的标记、资源软链和宿主索引。使用 CLI 索引时，请将 KitMesh.app 放在旧应用所在目录，或在迁移后从应用内修复索引。迁移完成后只启动 KitMesh。

## 产品与架构

- [产品愿景](docs/product/vision.md)：产品动机、目标用户、目标体验与品牌方向。
- [统一语言](GLOSSARY.md)：项目使用的 canonical term。
- [当前系统地图](docs/architecture/current-system-map.md)：当前实现、系统边界与产品不变量。

## 本地运行

当前桌面应用基于 Go（版本见 `go.mod`）与 MyGo Native UI（`cmd/kitmesh/`、`internal/`），配套技能搜索 CLI 位于 `cmd/skill-search/`。

构建桌面应用（输出至 `.build/desktop/<目标>/kitmesh`，Windows 为 `kitmesh.exe`）：

```bash
script/build_desktop.sh darwin/arm64
```

另支持 `windows/amd64` 与 `linux/amd64` 目标；构建完成后运行输出的二进制启动应用。

## 验证

日常代码检查与整包测试（跳过会打开真实 macOS 窗口的 `TestDesktopTray`）：

```bash
go vet ./...
go test -skip '^TestDesktopTray$' ./...
```

`cmd/kitmesh/desktop_test.go` 中的 `TestDesktopTray` 会启动真实 macOS 窗口并驱动系统状态栏菜单，日常整包测试须用 `-skip '^TestDesktopTray$'` 跳过；仅在改动托盘、窗口隐藏/恢复或退出生命周期时，于有图形桌面的 macOS 单独运行：

```bash
go test -v -tags mygo_nowebview -run '^TestDesktopTray$' ./cmd/kitmesh
```

### 旧版 SwiftUI 对照代码

仓内保留的 `KitMesh/`、`KitMesh.xcodeproj` 与 `script/build_and_run.sh` 为第一版 macOS SwiftUI 实现，当前仅作对照参照，不再作为功能开发基线。如需对照运行或验证旧版工程，要求 macOS 14+ 与兼容的 Swift 6 / Xcode 工具链，入口见 `script/build_and_run.sh` 与 `.github/workflows/ci.yml`。

### 本地钩子与卫生检查

启用仓库共享 pre-commit 钩子（`.githooks/pre-commit`）：

```bash
bash tools/install-hooks.sh
```

手动运行与 `.github/workflows/hygiene.yml` 对应的本地检查：

```bash
python3 -B tools/check-governance.py
bash tools/check-git.sh
bash tools/check-structure.sh
bash tools/check-git.test.sh
bash tools/check-skills.test.sh
bash tools/check-structure.test.sh
bash tools/install-hooks.test.sh
python3 -B tools/check-governance.test.py
```

## License

MIT

## 远程状态

代码、Issues 与 GitHub Actions（`.github/workflows/desktop.yml`、`.github/workflows/mcp.yml`、`.github/workflows/mcp-panel.yml`、`.github/workflows/comment-lint.yml`、`.github/workflows/hygiene.yml`，以及旧版 Swift 对照的 `.github/workflows/ci.yml`）托管于公开仓库 `Dimon94/kitmesh`。
