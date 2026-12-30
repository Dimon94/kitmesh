package personal

import "context"

// VerifyIndexQuery 供用户确认切换或修复且写入完成后调用。执行一次查询探测，核对本次命中的路径和正文。
// 索引完整性由 InspectIndex 核对。
type VerifyIndexQuery func(ctx context.Context, host Host) IndexQueryResult

const (
	IndexQueryTimeout  Verification = "query-timeout"
	IndexQueryCanceled Verification = "query-canceled"
	IndexQueryExit     Verification = "query-exit"
	IndexQueryMismatch Verification = "query-mismatch"
)

// IndexQueryResult 的 Unchecked 表示未执行，Verified 表示查询与正文通过。ExitCode 仅在 IndexQueryExit 有效。
type IndexQueryResult struct {
	Outcome  Verification
	Issue    Issue
	Next     string
	ExitCode int
}
