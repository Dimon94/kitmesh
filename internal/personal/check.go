package personal

import "context"

type Inspect func(ctx context.Context, c Checkout) (Facts, error)
type Fetch func(ctx context.Context, t Target) error
type ReadHistory func(ctx context.Context, repository string) (History, error)

// Digest 的五项对应 Observation。HEAD、脏状态和跟踪提交不参与身份比较。
type Digest struct {
	CheckoutRoot        CanonicalPath
	CommonDirID         string
	NormalizedRemoteURL string
	Branch              string
	UpstreamRef         string
}

// GitUpstream 描述当前分支的远程。Digest.UpstreamRef 沿用 origin/main 形式。
type GitUpstream struct {
	RemoteName          string
	NormalizedRemoteURL string
}

type Position struct {
	Ahead, Behind int
}

// Position 为空表示无法度量。读取失败时把 Inspect 的错误带给 Evaluate。
type Facts struct {
	Identity        Digest
	CommonDir       CanonicalPath
	Head            string
	Upstream        GitUpstream
	TrackingSHA     string
	Position        *Position
	Dirty           bool
	SiblingConflict bool
	InspectionError error
}

type Target struct {
	Checkout Checkout
	Identity Digest
	Upstream GitUpstream
}

type Evaluate func(c Checkout, facts Facts, last *Observation) Assessment
type Candidates func(scan ScanOutcome, catalog Catalog, byRoot map[CanonicalPath]Assessment) []Candidate

type CheckoutState string

const (
	InspectionFailed CheckoutState = "inspection-failed"
	NoRemote         CheckoutState = "no-remote"
	Detached         CheckoutState = "detached"
	NoUpstream       CheckoutState = "no-upstream"
	UpstreamMismatch CheckoutState = "upstream-mismatch"
	SiblingConflict  CheckoutState = "sibling-conflict"
	CheckUnknown     CheckoutState = "check-unknown"
	Dirty            CheckoutState = "dirty"
	Diverged         CheckoutState = "diverged"
	AheadOnly        CheckoutState = "ahead-only"
	UpdateAvailable  CheckoutState = "update-available"
	UpToDate         CheckoutState = "up-to-date"
)

type Assessment struct {
	Facts                  Facts
	Last                   *Observation
	State                  CheckoutState
	Name, Reason, Recovery string
}

type Candidate struct {
	Target    Target
	Skills    []SkillID
	Head, Tip string
}

type CompareCopies func(records []ManagedSkill, evidence LocalEvidence, history History) []CopyAssessment

type TreeVersion struct {
	Commit, Tree string
}

// 每个仓库按相对目录索引完整树，仓库根用空串。Current 只含有普通文件 SKILL.md 的目录。
// 取回失败时保留错误，不能据此判定技能已删除。
type History struct {
	Repository string
	Current    map[string]TreeVersion
	Previous   map[string][]TreeVersion
	Err        error
}

type CopyState string

const (
	CopyCurrent         CopyState = "current"
	CopyUpdateAvailable CopyState = "update-available"
	CopyModified        CopyState = "modified"
	CopyAmbiguous       CopyState = "ambiguous"
	CopyDeleted         CopyState = "deleted"
	CopyCheckFailed     CopyState = "check-failed"
)

type CopyAssessment struct {
	Dir              CanonicalPath
	Source           SkillID
	State            CopyState
	Base, Tip        TreeVersion
	Reason, Recovery string
}

type Check func(ctx context.Context, scope Scope, publish func(Event))
type RecordCheckRun func(summary Summary) error

type Scope struct {
	Scan    ScanOutcome
	Catalog Catalog
	Records Records
}

type CheckResult string

const (
	CheckSucceeded CheckResult = "succeeded"
	CheckFailed    CheckResult = "failed"
	CheckSkipped   CheckResult = "skipped"
)

// 逐项事件只带已保存的观察。终态事件带 Summary，Err 此时仅报告历史追加失败。
type Event struct {
	Total       int
	Checkout    Checkout
	Result      CheckResult
	Assessment  Assessment
	Observation *Observation
	Summary     *Summary
	Err         error
}

type Outcome string

const (
	RunComplete Outcome = "complete"
	RunPartial  Outcome = "partial"
	RunFailed   Outcome = "failed"
)

// 应查数为 Succeeded + Failed，跳过项单列。
type Summary struct {
	Outcome                    Outcome
	Succeeded, Failed, Skipped int
}
