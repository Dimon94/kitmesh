package projection

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	"github.com/Dimon94/kitmesh/internal/identity"
	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

type Projection struct {
	locations p.Locations
	search    string
}

// New 接收会话的用户目录和已打包查询工具的绝对路径。静态表不需要查询工具。
func New(locations p.Locations, search string) *Projection {
	return &Projection{locations: locations, search: search}
}

var (
	_ p.PreviewInstallation = (*Projection)(nil).PreviewInstallation
	_ p.Install             = (*Projection)(nil).Install
	_ p.InspectInstallation = (*Projection)(nil).InspectInstallation
)

type issueError p.Issue

func (e issueError) Error() string { return e.Path + "：" + p.Issue(e).Detail() }

func blocked(path, reason string) error { return issueError{Path: path, Reason: reason} }

func issue(path string, err error) p.Issue {
	var e issueError
	if errors.As(err, &e) {
		return p.Issue(e)
	}
	var disk *os.PathError
	if errors.As(err, &disk) {
		path = disk.Path
	}
	return p.Issue{Path: path, Reason: "无法处理此位置。请检查文件类型与权限，恢复后重新确认。", RawErr: err.Error()}
}

func choice(claim p.Claim, original p.Original, root p.CanonicalPath, slug string, profile p.Profile, mode string) p.InstallTarget {
	index := filepath.Join(profile.Root, indexName)
	t := p.InstallTarget{
		Claim: claim, Original: original, Root: root, Path: filepath.Join(profile.Root, slug),
		IndexPath: index, IndexMode: cmp.Or(mode, catalogMode),
	}
	if claim.Level == p.Indexed && profile.RulePath != "" {
		t.RulePath = profile.RulePath
		t.Guidance = "需要为当前任务查找已有技能时，先读取" + filepath.Join(index, "SKILL.md") + "，再按索引查找。"
		t.Undo = "撤销时只移除此指引的 KitMesh 受管段，保留个人正文。"
	}
	return t
}

func safeSlug(slug string) bool {
	return slug != "." && filepath.IsLocal(slug) && filepath.Base(slug) == slug &&
		!strings.ContainsAny(slug, "\\:\x00") && !strings.EqualFold(slug, indexName)
}

func managed(records p.Records, id p.SkillID) (p.ManagedSkill, bool) {
	i := slices.IndexFunc(records.Managed, func(item p.ManagedSkill) bool { return item.ID == id })
	if i < 0 {
		return p.ManagedSkill{}, false
	}
	return records.Managed[i], true
}

func claimFor(records p.Records, id p.SkillID, host p.Host) (p.Claim, bool) {
	i := slices.IndexFunc(records.Claims, func(claim p.Claim) bool { return claim.ID == id && claim.Host == host })
	if i < 0 {
		return p.Claim{}, false
	}
	return records.Claims[i], true
}

func sameOriginal(a, b p.Original) bool {
	return pathmatch.Directory(string(a.Path), string(b.Path)) &&
		(a.Anchor == nil && b.Anchor == nil || a.Anchor != nil && b.Anchor != nil && *a.Anchor == *b.Anchor)
}

type sources struct {
	ctx context.Context
	git map[p.CanonicalPath]p.ScanResult
}

func (s *sources) entry(o p.Original, root p.CanonicalPath, id p.SkillID) (p.Entry, error) {
	var scan p.ScanResult
	if o.Anchor != nil {
		if root != o.Path || id != (p.SkillID{Source: p.SourceKey(o.Path)}) {
			return p.Entry{}, blocked(string(o.Path), "本机原件与安装身份不符。请重新选择原件。")
		}
		scan = discovery.ScanContext(s.ctx, nil, []p.Original{o})
	} else {
		if !filepath.IsAbs(string(root)) || filepath.Join(string(root), filepath.FromSlash(id.RelativeDir)) != string(o.Path) {
			return p.Entry{}, blocked(string(o.Path), "原件不在所选物理检出中。请重新选择原件。")
		}
		var found bool
		scan, found = s.git[root]
		if !found {
			scan = discovery.ScanSourceContext(s.ctx, root)
			s.git[root] = scan
		}
		if scan.Outcome == p.Complete {
			catalog := identity.Resolve(scan, p.Records{}, p.LocalEvidence{})
			if !slices.Contains(catalog.Checkouts, p.Checkout{Root: root, Source: id.Source}) {
				return p.Entry{}, blocked(string(root), "检出来源已变化。请重新扫描后选择。")
			}
		}
	}
	if scan.Outcome != p.Complete && len(scan.Issues) != 0 {
		return p.Entry{}, issueError(scan.Issues[0])
	}
	for _, entry := range scan.Entries {
		if entry.Dir == o.Path && entry.Original && entry.WorktreeRoot == gitRoot(o, root) {
			return entry, nil
		}
	}
	return p.Entry{}, blocked(string(o.Path), "无法核实所选原件。请恢复实际目录后重新确认。")
}

func gitRoot(o p.Original, root p.CanonicalPath) p.CanonicalPath {
	if o.Anchor == nil {
		return root
	}
	return ""
}

func (s *Projection) profiles() map[p.Host]p.Profile {
	return profilesByHost(hostprofile.Available(s.locations))
}

func profilesByHost(available []p.Profile) map[p.Host]p.Profile {
	profiles := make(map[p.Host]p.Profile)
	for _, profile := range available {
		profiles[profile.Host] = profile
	}
	return profiles
}

// PreviewInstallation 只读本次目标。任一入口冲突都使整批影响不可执行。
func (s *Projection) PreviewInstallation(selected []p.Registration, catalog p.Catalog, records p.Records) (p.Impact, error) {
	return s.PreviewInstallationContext(context.Background(), selected, catalog, records)
}

// PreviewInstallationContext 的 Git 子进程随本轮上下文结束。仅入库不扫描，仍返回取消错误。
func (s *Projection) PreviewInstallationContext(ctx context.Context, selected []p.Registration, catalog p.Catalog, records p.Records) (p.Impact, error) {
	var impact p.Impact
	if !slices.ContainsFunc(selected, func(item p.Registration) bool { return item.Install != nil }) {
		return impact, ctx.Err()
	}
	var conflicts []error
	profiles := s.profiles()
	scan := discovery.ScanContext(ctx, discovery.Roots(s.locations.Home), nil)
	origins := sources{ctx, make(map[p.CanonicalPath]p.ScanResult)}
	seen := make(map[string]bool)
	batch := make(map[p.SkillID]p.FirstInstall)
	var selectedRoots []p.CanonicalPath
	for _, item := range selected {
		selectedRoots = append(selectedRoots, item.Original.Path)
		if item.Install != nil {
			selectedRoots = append(selectedRoots, item.Install.Root)
		}
	}
	for _, item := range selected {
		in := item.Install
		if in == nil {
			continue
		}
		if !safeSlug(in.Slug) || len(in.Targets) == 0 {
			conflicts = append(conflicts, blocked(string(item.Original.Path), "安装目录名或目标无效。请选择有效宿主，或仅入库。"))
			continue
		}
		if other, ok := batch[in.ID]; ok && (other.Root != in.Root || other.Slug != in.Slug) {
			conflicts = append(conflicts, blocked(string(in.Root), "同一技能选中了不同安装根或目录。请选择一份实际原件。"))
			continue
		}
		batch[in.ID] = *in
		entry, err := origins.entry(item.Original, in.Root, in.ID)
		if err != nil {
			conflicts = append(conflicts, err)
			continue
		}
		m, owned := managed(records, in.ID)
		if owned && (!pathmatch.Directory(string(m.CheckoutRoot), string(in.Root)) || m.DirectorySlug != in.Slug) {
			conflicts = append(conflicts, blocked(string(m.CheckoutRoot), "已登记另一安装根或目录。请从原关联重新选择。"))
			continue
		}
		for _, host := range slices.Sorted(maps.Keys(in.Targets)) {
			level := in.Targets[host]
			profile, available := profiles[host]
			claim, existing := claimFor(records, in.ID, host)
			if !available || !slices.Contains(profile.Levels, level) {
				conflicts = append(conflicts, blocked(s.hostRoot(host), fmt.Sprintf("%s 当前不可用或档位不适用。请重选宿主和启用档位。", host)))
				continue
			}
			if !existing {
				claim = p.Claim{ID: in.ID, Host: host, Level: level}
			}
			t := choice(claim, item.Original, in.Root, in.Slug, profile, records.IndexModes[host])
			if existing && (!owned || claim.Level != level) {
				conflicts = append(conflicts, blocked(t.Path, "该宿主的原主张不授予此档位的首装。请保留原档位并重选。"))
				continue
			}
			key := strings.ToLower(t.Path)
			if seen[key] {
				conflicts = append(conflicts, blocked(t.Path, "本批多个技能使用同一目标。请改选。"))
				continue
			}
			seen[key] = true
			if err := outsideSources(t, records, catalog, selectedRoots...); err != nil {
				conflicts = append(conflicts, err)
				continue
			}
			files, err := filesFor(t, entry)
			if err == nil {
				var missing []artifact
				missing, err = files.inspect(t, existing)
				for _, file := range missing {
					t.Work.EntryFiles = append(t.Work.EntryFiles, file.path)
				}
			}
			if err == nil {
				t.Preserved, err = entrances(t, entry.Name, profiles, scan, catalog, false)
			}
			if err != nil {
				conflicts = append(conflicts, err)
				continue
			}
			s.previewIndex(&t, rowFor(t, entry), records)
			if t.RulePath != "" {
				_, found, err := ruleRead(t.RulePath, t.Guidance)
				if err != nil {
					t.Work.RuleIssue = new(issue(t.RulePath, err))
				} else {
					t.Work.AppendRule = !found
				}
			}
			impact.Targets = append(impact.Targets, t)
		}
	}
	if ctx.Err() != nil {
		return p.Impact{}, errors.New(canceledReason)
	}
	if len(conflicts) != 0 {
		return p.Impact{}, errors.Join(conflicts...)
	}
	return impact, nil
}

func (s *Projection) hostRoot(host p.Host) string {
	for _, root := range discovery.Roots(s.locations.Home) {
		if len(root.Hosts) == 1 && root.Hosts[0] == host {
			return root.Path
		}
	}
	return s.locations.Home
}

func inside(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && filepath.IsLocal(rel)
}

func outsideSources(t p.InstallTarget, records p.Records, catalog p.Catalog, selectedRoots ...p.CanonicalPath) error {
	paths := []string{t.Path, t.IndexPath}
	if t.RulePath != "" {
		paths = append(paths, t.RulePath)
	}
	var roots []p.CanonicalPath
	roots = append(roots, t.Root)
	roots = append(roots, selectedRoots...)
	for _, o := range records.Originals {
		roots = append(roots, o.Path)
	}
	for _, root := range records.ProjectRoots {
		roots = append(roots, root.Path)
	}
	for root := range catalog.Projects {
		roots = append(roots, root)
	}
	for _, m := range records.Managed {
		if m.ID != t.Claim.ID && strings.EqualFold(m.DirectorySlug, filepath.Base(t.Path)) {
			if _, reserved := claimFor(records, m.ID, t.Claim.Host); reserved {
				return blocked(t.Path, "此宿主目标已登记给另一原件。请改选目录或宿主。")
			}
		}
		roots = append(roots, m.CheckoutRoot)
	}
	for _, checkout := range catalog.Checkouts {
		roots = append(roots, checkout.Root)
	}
	for _, path := range paths {
		for _, root := range roots {
			if inside(string(root), path) || inside(path, string(root)) {
				return blocked(path, "写入位置与原件或项目范围重叠。请选择其他宿主或仅入库。")
			}
		}
	}
	return nil
}

// entrances 列出目标外的同技能入口。keepShared 为真时，共享根里指向同一原件的入口按保留处理，
// 不阻断本宿主的专属入口；首装仍阻断，避免同一宿主读两份。
func entrances(t p.InstallTarget, name string, profiles map[p.Host]p.Profile, scan p.ScanResult, catalog p.Catalog, keepShared bool) ([]p.Installation, error) {
	profile := profiles[t.Claim.Host]
	conflict := func(path, reason string, readers []p.Host) error {
		var names []string
		for _, host := range readers {
			names = append(names, host.DisplayName())
		}
		message := fmt.Sprintf(reason, strings.Join(names, "、"))
		for host := range profiles {
			if !slices.Contains(readers, host) {
				message += "，或改选其他 AI"
				break
			}
		}
		return blocked(path, message+"。")
	}
	related := make(map[p.RowID]bool)
	for _, skill := range catalog.Skills {
		if skill.ID == t.Claim.ID || strings.EqualFold(skill.Name, name) {
			related[skill.RowID] = true
		}
	}
	for _, row := range catalog.Unattributed {
		if row.Dir == t.Original.Path || strings.EqualFold(row.Name, name) {
			related[row.RowID] = true
		}
	}
	var preserved []p.Installation
	fromCatalog := make(map[string]p.Installation)
	for _, entry := range catalog.Installations {
		fromCatalog[entry.AsFound] = entry
		if entry.Workspace != "" && (related[entry.RowID] || entry.Dir == t.Original.Path || strings.EqualFold(filepath.Base(entry.AsFound), filepath.Base(t.Path))) {
			preserved = append(preserved, entry)
		}
	}
	for _, entry := range scan.Entries {
		if entry.AsFound == t.Path {
			continue
		}
		if entry.Dir != t.Original.Path && !strings.EqualFold(entry.Name, name) &&
			!strings.EqualFold(filepath.Base(entry.AsFound), filepath.Base(t.Path)) &&
			(entry.Projection == nil || entry.Projection.ID != t.Claim.ID) && !related[fromCatalog[entry.AsFound].RowID] {
			continue
		}
		sameShared := keepShared && pathmatch.Directory(string(entry.Dir), string(t.Original.Path)) &&
			slices.ContainsFunc(profile.SharedRoots, func(r p.PersonalRoot) bool { return r.Path == entry.Root })
		if slices.Contains(entry.Hosts, t.Claim.Host) && !sameShared {
			return nil, conflict(entry.AsFound, "该个人入口已由 %s 读取。请先处理原入口", entry.Hosts)
		}
		preserved = append(preserved, p.Installation{
			Root: entry.Root, AsFound: entry.AsFound, Dir: entry.Dir, RowID: fromCatalog[entry.AsFound].RowID, Hosts: entry.Hosts,
		})
	}
	for _, shared := range profile.SharedRoots {
		path := filepath.Join(shared.Path, filepath.Base(t.Path))
		kept := slices.ContainsFunc(preserved, func(i p.Installation) bool { return i.AsFound == path && i.Workspace == "" })
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) && !(keepShared && kept) {
			return nil, conflict(path, "共享位置已有入口或无法核实，读者为 %s。请先处理该位置", shared.Hosts)
		}
	}
	for _, problem := range scan.Issues {
		if problem.Path == t.Path || inside(t.Path, problem.Path) {
			continue
		}
		for _, root := range append([]p.PersonalRoot{{Path: profile.Root, Hosts: []p.Host{profile.Host}}}, profile.SharedRoots...) {
			if inside(root.Path, problem.Path) && (problem.Path == root.Path ||
				strings.EqualFold(filepath.Base(filepath.Dir(problem.Path)), filepath.Base(t.Path)) ||
				strings.EqualFold(filepath.Base(problem.Path), filepath.Base(t.Path))) {
				problem.Reason = fmt.Sprintf("无法核实 %v 读取的个人入口。%s", root.Hosts, problem.Reason)
				return nil, issueError(problem)
			}
		}
	}
	return preserved, nil
}
