# HTTP MCP 授权

每个服务器用同一个资源 URL、私有锁路径和安全存储创建 Session。跨进程共享这三项。凭据存储按服务器隔离，原子替换完整记录。存储不可用时返回错误。禁止把凭据写入登记、宿主配置、日志或启动参数。

## 成员清单

- `discovery.go` 校验受保护资源和授权服务器元数据。调用方可传入 Bearer 挑战中的元数据地址。协议请求拒绝重定向。
- `login.go` 负责动态注册、自有客户端、PKCE 和回环回调。浏览器启动函数应立即返回。取消登录用调用方的 CancelFunc。只在换取令牌成功后保存完整授权。
- `session.go` 定义安全存储和授权生命周期。Access 在到期前一分钟内刷新，提前量最多为有效期的一半。收到 401 时传入遭拒的访问令牌。Logout 保留自有客户端，调用方按 RemoteMayRemainValid 提示远端令牌可能仍有效。Clear 清除整条授权。
- `lock_unix.go` 和 `lock_windows.go` 独占锁文件。刷新前持锁复读，轮换后连同新访问令牌一起保存。
- `login_test.go` 提供合成授权服务器和仅供测试的 MemoryStore。`refresh_test.go` 用临时目录和两个进程验证并发刷新。

用临时 HOME 运行 `go test -race -count=1 -v ./internal/mcp/oauth`。只使用本机回环和合成凭据。
