package personal

type PersonalRoots []PersonalRoot

type PersonalRoot struct {
	Path  string
	Hosts []Host
}

type Roots func(home string) PersonalRoots
type Scan func(roots PersonalRoots, originals []Original) ScanResult
type ReadText func(dir CanonicalPath, name string) (Document, error)

type ScanOutcome string

const (
	Complete ScanOutcome = "complete"
	Partial  ScanOutcome = "partial"
	Failed   ScanOutcome = "failed"
)

// Project 的键是实际工作区。Representative 只选择浏览和搜索的展示位置。
type Project struct {
	Representative CanonicalPath
	Manual         bool
	Hosts          []Host
}

type ScanResult struct {
	Projects  map[CanonicalPath]Project
	Outcome   ScanOutcome
	Roots     []RootReport
	Entries   []Entry
	Worktrees []Worktree
	Issues    []Issue
}

type RootReport struct {
	Path    string
	Missing bool
	// LinkedHostRoot 只标记单宿主的专属技能根。扫描仍读取其目标。
	LinkedHostRoot bool
}

type Issue struct {
	Path                string
	Reason              string
	RawErr              string
	HostReadUnconfirmed bool
}

func (i Issue) Detail() string {
	detail := i.Reason + i.RawErr
	if i.HostReadUnconfirmed {
		detail += "（宿主实际读取档位未确认）"
	}
	return detail
}

// FileID 只比较物理对象。不同路径的硬链接可以共用一个 FileID。
type FileID string

type Entry struct {
	Workspace               CanonicalPath
	Root                    string
	AsFound                 string
	Dir                     CanonicalPath
	DirectoryID, MarkdownID FileID
	Hosts                   []Host
	Original                bool
	Name, Description       string
	WorktreeRoot            CanonicalPath
	LinkTarget              string
	Projection              *Projection
	// 空值表示没有完整目录指纹，不能据此合并安装。
	Fingerprint string
}

type Projection struct {
	ID           SkillID
	CheckoutRoot CanonicalPath
	Host         Host
}

type Worktree struct {
	Root   CanonicalPath
	Origin string
	// 读取失败时不能将空 Origin 解释为未配置 origin。
	OriginUnreadable bool
}

type Document struct {
	Path  string
	Text  string
	Files []string
}
