package personal

type ScanSource func(root CanonicalPath) ScanResult
type OriginalAt func(dir CanonicalPath) (Original, error)
type Available func(locations Locations) []Profile
type InstallOptions func(locations Locations) ([]Profile, []BlockedHost)
type RegisterOriginals[Change any] func(items []Registration) Change
type PreviewInstallation func(selected []Registration, catalog Catalog, records Records) (Impact, error)
type Install func(approved Impact, committed Records) []Readback
type InspectInstallation func(target InstallTarget) Readback

// ID 标识内容，选择还须绑定实际原件。本机非 Git 原件没有 Checkout 和 Head。
type SourceCandidate struct {
	ID                SkillID
	Original          Original
	Checkout          *Checkout
	Head, Fingerprint string
	Name, Description string
}

// Install 为 nil 表示明确选择仅入库。首装须指定物理根和至少一个启用目标。
type Registration struct {
	Original Original
	Install  *FirstInstall
}

type FirstInstall struct {
	ID      SkillID
	Root    CanonicalPath
	Slug    string
	Targets map[Host]ExposureLevel
}

// Root 是宿主专属写入根。SharedRoots 只说明已有入口的读者。
type Profile struct {
	Host        Host
	Root        string
	Levels      []ExposureLevel
	SharedRoots PersonalRoots
	RulePath    string
}

type BlockedHost struct {
	Host Host
	Issue
}

// 首装继续消费 Targets 中的 Work。Skipped 只记录未执行目标。
type Impact struct {
	Scope        SurfaceScope
	Operation    SurfaceOperation
	Targets      []InstallTarget
	IndexChanges []IndexChange
	Skipped      []Readback
	Exit         *ExitScope
}

// 每个目标只对应一个宿主主张。Preserved 和 Candidates 都只供披露。
type InstallTarget struct {
	Claim                    Claim
	Original                 Original
	Root                     CanonicalPath
	RowID                    RowID
	SelectedEntry            Entry
	Path                     string
	IndexPath, IndexMode     string
	RulePath, Guidance, Undo string
	Preserved                []Installation
	Candidates               []SourceCandidate
	Work                     InstallWork
}

// 零值无补写权。确认前缺项变化须重新预览，提交后发现的新缺项只读回。
type InstallWork struct {
	EntryFiles, IndexFiles  []string
	AddIndexRow, AppendRule bool
	IndexIssue, RuleIssue   *Issue
}

type Readback struct {
	Target             InstallTarget
	Entry, Index, Rule Verification
	Issues             []Issue
}

// 零值表示尚未核实。只有适用项全部通过才能报告磁盘安装完成。
type Verification string

const (
	Unchecked               Verification = ""
	Verified                Verification = "verified"
	NotApplicable           Verification = "not-applicable"
	VerificationFailed      Verification = "failed"
	VerificationNotExecuted Verification = "not-executed"
)
