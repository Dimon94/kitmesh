# HTTP MCP 授权

每个服务器用同一个资源 URL、私有锁路径和安全存储创建 Session。跨进程共享这三项。凭据存储按服务器隔离，原子替换完整记录。存储不可用时返回错误。禁止把凭据写入登记、宿主配置、日志或启动参数。

## 成员清单

- `discovery.go` 校验受保护资源和授权服务器元数据。调用方可传入 Bearer 挑战中的元数据地址。按 MCP Authorization 2025-11-25，授权服务器必须在 code_challenge_methods_supported 中声明 S256。协议请求拒绝重定向，JSON 响应上限为 1 MiB。
- `login.go` 负责动态注册、自有客户端、PKCE 和回环回调。缺少、重复或不匹配的 state 返回 400 并继续等待。浏览器启动函数应立即返回。取消登录用调用方的 CancelFunc。只在换取令牌成功后保存完整授权。
- `session.go` 定义安全存储和授权生命周期。Access 在到期前一分钟内刷新，提前量最多为有效期的一半。收到 401 时传入遭拒的访问令牌。刷新发起者取消后，有效等待者接手。轮换或授权失效后，即使调用方取消也要写回。Logout 保留自有客户端，调用方按 RemoteMayRemainValid 提示远端令牌可能仍有效。Clear 清除整条授权。
- `lock_unix.go` 和 `lock_windows.go` 独占锁文件。刷新前持锁复读，轮换后连同新访问令牌一起保存。
- `login_test.go` 提供合成授权服务器和仅供测试的 MemoryStore。`refresh_test.go` 用临时目录和两个进程验证并发刷新。

用临时 HOME 运行 `go test -race -count=1 -v ./internal/mcp/oauth`。只使用本机回环和合成凭据。

## 系统凭据和删除授权

- `keychain_darwin.go` 通过 Security.framework 在指定钥匙串按授权目标读写通用密码。Replace 原子更新 JSON，零值删除。禁止弹窗，锁定或拒绝返回 ErrStore。`keychain_darwin_test.go` 用 SecKeychainCreate 创建临时钥匙串，显式限定读写范围，结束时删除。
- `keychain_stub.go` 用于非 macOS 或关闭 cgo 的构建。读写均包装 ErrStore，不落明文。`keychain_stub_test.go` 可在临时 HOME 下用 `CGO_ENABLED=0 go test ./internal/mcp/oauth -run TestUnavailableStore` 运行。
- `session.go` 的 RevokeAndClear 在同一把刷新锁内先尝试远端撤销，再删除全部凭据。删服和改源使用此入口。Logout 仍保留自有客户端。`discovery.go` 的超限错误可通过 errors.Is 匹配 ErrProtocol。

## 本机登录状态

- `session.go` 的 `Session.LocalStatus` 只加载一次本地原子记录。返回未登录、已退出并保留自有客户端、本地已登录或本地令牌已过期。读取失败返回零值和 `ErrStore`。不返回配置或凭据，不联网、不续期、不写入。远端是否接受授权由实际请求判断。
- `login_test.go` 的 `TestLocalStatus` 用合成凭据、请求计数和写入计数验证本地读回、两类退出与存储错误。
