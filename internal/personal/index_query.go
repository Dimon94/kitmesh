package personal

import "context"

// VerifyIndexQuery 供用户确认切换或修复且写入完成后调用，只执行一次查询探测。
// 首行须是预期的完全匹配路径。所有返回路径须在索引内、互不重复，且受管正文与登记原件一致。
// 后续命中的相关性、排序和整表内容的完整性需另行核对。
type VerifyIndexQuery func(ctx context.Context, host Host) IndexQueryResult

const (
	IndexQueryTimeout  Verification = "query-timeout"
	IndexQueryCanceled Verification = "query-canceled"
	IndexQueryExit     Verification = "query-exit"
	IndexQueryMismatch Verification = "query-mismatch"
)

// IndexQueryResult 的 Unchecked 表示未执行，Verified 表示本次查询探测通过。ExitCode 仅在 IndexQueryExit 有效。
type IndexQueryResult struct {
	Outcome  Verification
	Issue    Issue
	Next     string
	ExitCode int
}
