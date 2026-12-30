package projection

// 个人档位的预览、调和与撤回。
// 预览只读，逐项核对身份、物理根、档位、宿主、路径与读者；不合格项进 Skipped，不阻断其他项。
// 调和只消费成功提交且与磁盘登记一致的 Records：先写或改档入口，再逐宿主交 SyncIndex，
// 最后才撤停用目标的入口。撤回按宿主依次处理规则、索引行和入口，失败后同宿主其余项不执行。

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	"github.com/Dimon94/kitmesh/internal/pathmatch"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

var (
	_ p.PreviewExposure = (*Projection)(nil).PreviewExposure
	_ p.Reconcile       = (*Projection)(nil).Reconcile
	_ p.Withdraw        = (*Projection)(nil).Withdraw
)

var personalScope = p.SurfaceScope{}

type exposureRun struct {
	s           *Projection
	profiles    map[p.Host]p.Profile
	unavailable []p.BlockedHost
	scan        p.ScanResult
	origins     sources
}

func (s *Projection) run() *exposureRun { return s.runContext(context.Background()) }

func (s *Projection) runContext(ctx context.Context) *exposureRun {
	available, unavailable := hostprofile.InstallOptions(s.locations)
	return &exposureRun{
		s: s, profiles: profilesByHost(available), unavailable: unavailable, scan: discovery.ScanContext(ctx, discovery.Roots(s.locations.Home), nil),
		origins: sources{ctx, make(map[p.CanonicalPath]p.ScanResult)},
	}
}

// PreviewExposure 只读。个人档位与停用逐项生成目标；解除按现有主张列出待撤入口；
// 选择或修复索引列出该宿主全部按需目标。项目范围交由项目调和处理。
func (s *Projection) PreviewExposure(selection p.SelectionSet, catalog p.Catalog, records p.Records) (p.Impact, error) {
	return s.PreviewExposureContext(context.Background(), selection, catalog, records)
}

func (s *Projection) PreviewExposureContext(ctx context.Context, selection p.SelectionSet, catalog p.Catalog, records p.Records) (p.Impact, error) {
	impact := p.Impact{Scope: selection.Scope, Operation: selection.Operation}
	if selection.Scope.Workspace != "" {
		return impact, blocked(string(selection.Scope.Workspace), "项目档位不经个人调和。请从项目设置调整。")
	}
	x := s.runContext(ctx)
	switch selection.Operation {
	case UpdateExisting:
		return x.previewUpdate(selection, catalog, records), ctx.Err()
	case p.SelectIndexMode, p.RepairIndex:
		profile, ok := x.profiles[selection.Scope.Host]
		if !ok {
			return impact, blocked(s.hostRoot(selection.Scope.Host), "宿主已不可用。请重新检测并选择宿主。")
		}
		mode := string(cmp.Or(selection.Mode, p.IndexMode(records.IndexModes[profile.Host])))
		for _, m := range indexed(records, profile.Host) {
			c, _ := claimFor(records, m.ID, profile.Host)
			o, found := originalIn(records, m)
			if !found {
				impact.Skipped = append(impact.Skipped, p.Skip{Host: profile.Host, Issue: p.Issue{Path: string(m.CheckoutRoot), Reason: "受管原件未登记。请重新读取登记。"}})
				continue
			}
			t := choice(c, o, m.CheckoutRoot, m.DirectorySlug, profile, mode)
			if entry, err := x.origins.entry(o, m.CheckoutRoot, m.ID); err != nil {
				impact.Skipped = append(impact.Skipped, p.Skip{Host: profile.Host, Issue: issue(t.Path, err)})
				continue
			} else if t.Preserved, err = entrances(t, entry.Name, profile, x.scan, catalog, true); err != nil {
				impact.Skipped = append(impact.Skipped, p.Skip{Host: profile.Host, Issue: issue(t.Path, err)})
				continue
			} else if files, err := filesFor(t, entry); err != nil {
				impact.Skipped = append(impact.Skipped, p.Skip{Host: profile.Host, Issue: issue(t.Path, err)})
				continue
			} else if plan, err := planEntry(t, files, entry); err != nil {
				impact.Skipped = append(impact.Skipped, p.Skip{Host: profile.Host, Issue: issue(t.Path, err)})
				continue
			} else {
				t.Work.EntryFiles = plan.paths()
				t.Work.EntryDigest = plan.digest()
				s.previewIndex(&t, rowFor(t, entry), records)
			}
			impact.Targets = append(impact.Targets, t)
		}
		return impact, nil
	case p.ReleaseManaged:
		for _, item := range selection.Items {
			x.previewRelease(&impact, item, records)
		}
		return impact, nil
	}
	seen := make(map[string]bool)
	for _, item := range selection.Items {
		if item.Level == p.Unselected {
			continue
		}
		t, err := x.levelTarget(item, catalog, records)
		if err == nil && seen[strings.ToLower(t.Path)] {
			err = blocked(t.Path, "本批多项选中同一目标。请只保留一项后重新确认。")
		}
		if err != nil {
			impact.Skipped = append(impact.Skipped, p.Skip{Location: item.Location, Host: item.Host, Issue: issue(string(item.Location.Dir), err)})
			continue
		}
		seen[strings.ToLower(t.Path)] = true
		impact.Targets = append(impact.Targets, t)
	}
	return impact, nil
}

func originalIn(records p.Records, m p.ManagedSkill) (p.Original, bool) {
	path := p.CanonicalPath(filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(m.ID.RelativeDir)))
	for _, o := range records.Originals {
		if pathmatch.Directory(string(o.Path), string(path)) || o.Anchor != nil && o.Path == m.CheckoutRoot {
			return o, true
		}
	}
	return p.Original{}, false
}

// levelTarget 核对所选行仍是该身份在受管检出里的原件，档位受该宿主个人范围支持，
// 并只读核对目标入口能否按新档位写入或撤回。
func (x *exposureRun) levelTarget(item p.Selection, catalog p.Catalog, records p.Records) (p.InstallTarget, error) {
	if slices.ContainsFunc(catalog.Unattributed, func(r p.Row) bool { return r.RowID == item.Location.RowID }) {
		return p.InstallTarget{}, blocked(string(item.Location.Dir), "该行未归因到受管技能，不写入。请先接管后再调整。")
	}
	i := slices.IndexFunc(catalog.Skills, func(k p.Skill) bool { return k.RowID == item.Location.RowID })
	if i < 0 || catalog.Skills[i].ID != item.ID || catalog.Skills[i].Dir != item.Location.Dir || catalog.Skills[i].DirectoryID != item.Location.DirectoryID {
		return p.InstallTarget{}, blocked(string(item.Location.Dir), "所选行与当前目录不符。请重新扫描后选择。")
	}
	m, owned := managed(records, item.ID)
	if !owned || !pathmatch.Directory(string(item.Location.Dir), string(item.Original.Path)) ||
		!slices.ContainsFunc(records.Originals, func(o p.Original) bool { return sameOriginal(o, item.Original) }) {
		return p.InstallTarget{}, blocked(string(item.Location.Dir), "所选原件不是已接管的登记原件。请选择受管原件。")
	}
	profile, ok := x.profiles[item.Host]
	if !ok {
		for _, host := range x.unavailable {
			if host.Host == item.Host {
				return p.InstallTarget{}, blocked(host.Path, host.Reason)
			}
		}
	}
	if !ok || !slices.Contains(hostprofile.Support(profile, personalScope).Levels, item.Level) {
		return p.InstallTarget{}, blocked(x.s.hostRoot(item.Host), "宿主不可用或不支持该档位。请重选宿主和档位。")
	}
	claim, has := claimFor(records, item.ID, item.Host)
	if !has && item.Level == p.Disabled {
		return p.InstallTarget{}, blocked(string(item.Location.Dir), "该宿主尚未启用此技能，无需停用。")
	}
	claim.ID, claim.Host, claim.Level = item.ID, item.Host, item.Level
	entry, err := x.origins.entry(item.Original, m.CheckoutRoot, item.ID)
	if err != nil {
		return p.InstallTarget{}, err
	}
	t := choice(claim, item.Original, m.CheckoutRoot, m.DirectorySlug, profile, records.IndexModes[item.Host])
	if err := outsideSources(t, records, catalog); err != nil {
		return t, err
	}
	if t.Preserved, err = entrances(t, entry.Name, profile, x.scan, catalog, true); err != nil {
		return t, err
	}
	if t.Claim.Level == p.Disabled {
		for _, kept := range t.Preserved {
			if kept.Workspace == "" && kept.AsFound != t.Path && slices.Contains(kept.Hosts, t.Claim.Host) {
				return t, blocked(kept.AsFound, "共享入口仍供该宿主读取，停用不能切断它。请先处理共享入口。")
			}
		}
		t.Work.EntryFiles, err = removeEntry(t, false)
		return t, err
	}
	files, err := filesFor(t, entry)
	if err != nil {
		return t, err
	}
	plan, err := planEntry(t, files, entry)
	if err != nil {
		return t, err
	}
	t.Work.EntryFiles = plan.paths()
	t.Work.EntryDigest = plan.digest()
	if t.Claim.Level == p.Indexed {
		x.s.previewIndex(&t, rowFor(t, entry), records)
	}
	if t.RulePath != "" {
		if _, found, err := ruleRead(t.RulePath, t.Guidance); err != nil {
			t.Work.RuleIssue = new(issue(t.RulePath, err))
		} else {
			t.Work.AppendRule = !found
		}
	}
	return t, nil
}

// previewRelease 按每条现有主张列出仍需撤回的入口、索引行与规则。原件失联时不读原件，
// 只凭受管标记判定可撤范围；全部缺失时不列目标，即零写计划。
func (x *exposureRun) previewRelease(impact *p.Impact, item p.Selection, records p.Records) {
	m, owned := managed(records, item.ID)
	if !owned {
		impact.Skipped = append(impact.Skipped, p.Skip{Location: item.Location, Issue: p.Issue{Path: string(item.Location.Dir), Reason: "该技能未接管，无需解除。"}})
		return
	}
	o, found := originalIn(records, m)
	if !found {
		o = p.Original{RegisteredRoot: p.RegisteredRoot{Path: p.CanonicalPath(filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(m.ID.RelativeDir)))}}
	}
	for _, c := range records.Claims {
		if c.ID != item.ID {
			continue
		}
		t, residue, err := x.s.releaseTarget(c, o, m, records)
		switch {
		case err != nil:
			impact.Skipped = append(impact.Skipped, p.Skip{Location: item.Location, Host: c.Host, Issue: *err})
		case !residue:
			impact.Skipped = append(impact.Skipped, p.Skip{Location: item.Location, Host: c.Host, Issue: p.Issue{Path: t.Path, Reason: "入口、索引行与规则均已确认缺失，无需撤回。"}})
		default:
			impact.Targets = append(impact.Targets, t)
		}
	}
}

// releaseTarget 按实物核对一个主张撤下后的残留：入口文件、索引行，以及末位按需消费者撤后的规则。
// 预览与 Withdraw 的执行点共用此核对，后者据此发现预览之后才出现的残留。
func (s *Projection) releaseTarget(c p.Claim, o p.Original, m p.ManagedSkill, records p.Records) (p.InstallTarget, bool, *p.Issue) {
	profile := p.Profile{Host: c.Host, Root: s.hostRoot(c.Host)}
	if c.Host == p.Antigravity {
		profile.RulePath = filepath.Join(s.locations.Home, ".gemini/GEMINI.md")
	}
	t := choice(c, o, m.CheckoutRoot, m.DirectorySlug, profile, records.IndexModes[c.Host])
	files, err := removeEntry(t, false)
	if err != nil {
		return t, true, new(issue(t.Path, err))
	}
	disk, err := s.readIndex(t)
	if err != nil {
		return t, true, new(issue(t.IndexPath, err))
	}
	_, hasRow := disk.rows[filepath.Join(t.Path, "SKILL.md")]
	hasRule := false
	// 规则按宿主判定：本技能撤后该宿主再无按需消费者时，残留规则须一并撤回，不看本条现档位。
	others := slices.ContainsFunc(indexed(records, c.Host), func(o p.ManagedSkill) bool { return o.ID != m.ID })
	if profile.RulePath != "" && !others {
		on := c
		on.Level = p.Indexed
		ruled := choice(on, o, m.CheckoutRoot, m.DirectorySlug, profile, records.IndexModes[c.Host])
		t.RulePath, t.Guidance, t.Undo = ruled.RulePath, ruled.Guidance, ruled.Undo
		if _, hasRule, err = ruleRead(t.RulePath, t.Guidance); err != nil {
			// 规则不明也列为目标，使失联原件不能只去登记。
			t.Work.RuleIssue = new(issue(t.RulePath, err))
			hasRule = true
		}
	}
	t.Work.EntryFiles = files
	t.Work.AddIndexRow = hasRow
	t.Work.AppendRule = hasRule
	return t, len(files) > 0 || hasRow || hasRule, nil
}

type entryPlan struct {
	write  []artifact
	remove []string
}

func (e entryPlan) paths() []string {
	var out []string
	for _, a := range e.write {
		out = append(out, a.path)
	}
	out = append(out, e.remove...)
	slices.Sort(out)
	return out
}

// planEntry 返回把入口改到目标档位所需的写入。入口缺失或只缺产物时补齐；
// 入口完整属于另一档位时只改正文、标记和策略文件。其余差异原样报告，不改写。
func planEntry(t p.InstallTarget, files entryFiles, entry p.Entry) (entryPlan, error) {
	missing, err := files.inspect(t, true)
	if err == nil {
		return entryPlan{write: missing}, nil
	}
	for _, level := range []p.ExposureLevel{p.Direct, p.Indexed, p.ManualOnly} {
		if level == t.Claim.Level {
			continue
		}
		old := t
		old.Claim.Level = level
		before, e := filesFor(old, entry)
		if e != nil {
			continue
		}
		if gaps, e := before.inspect(old, true); e != nil || len(gaps) != 0 {
			continue
		}
		var plan entryPlan
		for _, a := range files.files {
			i := slices.IndexFunc(before.files, func(b artifact) bool { return b.path == a.path })
			if i < 0 || !bytes.Equal(before.files[i].data, a.data) || before.files[i].link != a.link {
				plan.write = append(plan.write, a)
			}
		}
		for _, b := range before.files {
			if !slices.ContainsFunc(files.files, func(a artifact) bool { return a.path == b.path }) {
				plan.remove = append(plan.remove, b.path)
			}
		}
		// 标记最后写，中途失败时旧标记仍描述磁盘上的旧档位以外的产物，复核会拒绝继续。
		slices.SortStableFunc(plan.write, func(a, b artifact) int {
			return cmp.Compare(boolInt(filepath.Base(a.path) == markerName), boolInt(filepath.Base(b.path) == markerName))
		})
		return plan, nil
	}
	return entryPlan{}, err
}

// digest 覆盖入口会写出的全部内容：生成文件的字节、待删项、每个链接的指向及其原件项的类型、可执行位、字节或链接目标。
func (e entryPlan) digest() string {
	var b bytes.Buffer
	for _, a := range e.write {
		b.WriteString(a.path + "\x00" + a.link + "\x00" + a.source + "\x00")
		b.Write(a.data)
		b.WriteByte(0)
	}
	for _, r := range e.remove {
		b.WriteString(r + "\x00")
	}
	return bodyHash(b.Bytes())
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func applyPlan(ctx context.Context, t p.InstallTarget, plan entryPlan) error {
	exists, err := directory(t.Path)
	if err != nil {
		return err
	}
	if !exists {
		if len(plan.write) == 0 {
			return nil
		}
		return installEntry(t.Path, plan.write)
	}
	for _, a := range plan.write {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := replaceArtifact(a); err != nil {
			return err
		}
	}
	for _, path := range plan.remove {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := removeIfExists(path); err != nil {
			return err
		}
	}
	return nil
}

func replaceArtifact(a artifact) error {
	if _, err := os.Lstat(a.path); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(a.path), 0o755); err != nil {
			return err
		}
		return writeArtifact(a)
	}
	temp := a.path + ".kitmesh-new"
	if err := writeArtifact(artifact{path: temp, data: a.data, link: a.link}); err != nil {
		return err
	}
	if err := os.Rename(temp, a.path); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return nil
}

// removeEntry 核对入口只含本身份的受管产物：标记、摘要一致的正文、指向原件的资源链接、
// agents 下指向原件的链接和隔离策略。apply 为假时只返回待删路径；任一外来内容整处保留。
func removeEntry(t p.InstallTarget, apply bool) ([]string, error) {
	exists, err := directory(t.Path)
	if err != nil || !exists {
		return nil, err
	}
	ownerPath := filepath.Join(t.Path, markerName)
	owner, err := readMarker(ownerPath)
	if err != nil || !owner.matches(t) {
		return nil, blocked(ownerPath, "无法核实该入口的宿主、原件或所有权，整处保留。请恢复原标记或手动处理。")
	}
	linksTo := func(path, dir string) bool {
		target, err := os.Readlink(path)
		return err == nil && filepath.Base(target) == filepath.Base(path) && pathmatch.Directory(filepath.Dir(target), dir)
	}
	var files, dirs []string
	names, err := os.ReadDir(t.Path)
	if err != nil {
		return nil, err
	}
	for _, e := range names {
		path := filepath.Join(t.Path, e.Name())
		switch e.Name() {
		case markerName:
			continue
		case "SKILL.md":
			body, err := readRegular(path)
			if err != nil || owner.BodyHash == "" || bodyHash(body) != owner.BodyHash {
				return nil, blocked(path, "入口正文已修改，整处保留。请保留修改或恢复受管正文后重新撤回。")
			}
		case "agents":
			if info, err := os.Lstat(path); err != nil || !info.IsDir() {
				return nil, blocked(path, "入口含非受管内容，整处保留。请移走后重新撤回。")
			}
			children, err := os.ReadDir(path)
			if err != nil {
				return nil, err
			}
			for _, c := range children {
				child := filepath.Join(path, c.Name())
				data, readErr := readRegular(child)
				policy := c.Name() == "openai.yaml" && readErr == nil && string(data) == isolationPolicy
				if !policy && !linksTo(child, filepath.Join(string(t.Original.Path), "agents")) {
					return nil, blocked(child, "入口含非受管内容，整处保留。请移走后重新撤回。")
				}
				files = append(files, child)
			}
			dirs = append(dirs, path)
			continue
		default:
			if !linksTo(path, string(t.Original.Path)) {
				return nil, blocked(path, "入口含非受管内容，整处保留。请移走后重新撤回。")
			}
		}
		files = append(files, path)
	}
	files = append(files, ownerPath)
	if !apply {
		return append(files, dirs...), nil
	}
	for _, path := range files[:len(files)-1] {
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	for _, dir := range dirs {
		if err := os.Remove(dir); err != nil {
			return nil, err
		}
	}
	if err := os.Remove(ownerPath); err != nil {
		return nil, err
	}
	return append(files, dirs...), os.Remove(t.Path)
}

// stable 核对调用方交来的 Records 与磁盘登记一致，未持久化的选择不能授权写入。
func (s *Projection) stable(committed p.Records) error {
	loaded, err := registry.New(s.locations).Load()
	if err != nil {
		return err
	}
	if committed.SchemaVersion != 3 || !reflect.DeepEqual(loaded.Claims, committed.Claims) ||
		!reflect.DeepEqual(loaded.Managed, committed.Managed) || !maps.EqualFunc(loaded.IndexModes, committed.IndexModes, func(a, b string) bool { return a == b }) {
		return blocked(filepath.Join(s.locations.ConfigDir, "com.dimon.kitmesh", "registry.json"), "登记尚未稳定提交或已被外部改动。请重新读取登记后确认。")
	}
	return nil
}

func (x *exposureRun) committedTarget(t p.InstallTarget, committed p.Records) (p.Profile, error) {
	profile, ok := x.profiles[t.Claim.Host]
	if !ok {
		return profile, blocked(x.s.hostRoot(t.Claim.Host), "宿主已不可用。请重新检测并选择宿主。")
	}
	m, owned := managed(committed, t.Claim.ID)
	c, has := claimFor(committed, t.Claim.ID, t.Claim.Host)
	if !owned || !has || c.Level != t.Claim.Level || !pathmatch.Directory(string(m.CheckoutRoot), string(t.Root)) ||
		!slices.Contains(hostprofile.Support(profile, personalScope).Levels, c.Level) ||
		!slices.ContainsFunc(committed.Originals, func(o p.Original) bool { return sameOriginal(o, t.Original) }) {
		return profile, blocked(t.Path, "已确认目标与已提交登记不一致。请重新读取登记并确认。")
	}
	if !sameTarget(t, choice(t.Claim, t.Original, t.Root, m.DirectorySlug, profile, committed.IndexModes[c.Host])) {
		return profile, blocked(t.Path, "入口、索引或规则范围已变化。请重新预览后确认。")
	}
	return profile, outsideSources(t, committed, p.Catalog{})
}

// sameReaders 只比较个人入口及其读者。读者增减时旧选择失效。
func sameReaders(a, b []p.Installation) bool {
	key := func(list []p.Installation) []string {
		var out []string
		for _, i := range list {
			if i.Workspace == "" {
				out = append(out, i.AsFound+"\x00"+strings.Join(slices.Sorted(slices.Values(hostNames(i.Hosts))), ","))
			}
		}
		slices.Sort(out)
		return out
	}
	return slices.Equal(key(a), key(b))
}

func hostNames(hosts []p.Host) []string {
	out := make([]string, len(hosts))
	for i, h := range hosts {
		out[i] = string(h)
	}
	return out
}

// Reconcile 只消费已确认影响与成功提交的 Records。按需目标先写入口，再按宿主交 SyncIndex；
// 其他档位须等该宿主的索引行撤回后才去掉隔离或删除入口，索引失败时入口保持原样。实物一致时零写。
// 项目范围不经此入口，非空 Scope.Workspace 整批拒绝且零写入。
func (s *Projection) Reconcile(approved p.Impact, committed p.Records) []p.Readback {
	return s.ReconcileContext(context.Background(), approved, committed)
}

func (s *Projection) ReconcileContext(ctx context.Context, approved p.Impact, committed p.Records) []p.Readback {
	if approved.Scope.Workspace != "" {
		return rejectAll(approved.Targets, fmt.Sprintf("%s 是项目范围，不经个人调和。请从项目设置调整。", approved.Scope.Workspace))
	}
	x := s.runContext(ctx)
	updating := approved.Operation == UpdateExisting
	results := make([]p.Readback, len(approved.Targets))
	rows := make([]indexRow, len(results))
	pending := make([]func() error, len(results))
	var hosts []p.Host
	if (approved.Operation == p.SelectIndexMode || approved.Operation == p.RepairIndex) && approved.Scope.Host != "" {
		hosts = append(hosts, approved.Scope.Host)
	}
	unstable := s.stable(committed)
	for i, t := range approved.Targets {
		r := readback(t)
		if !slices.Contains(hosts, t.Claim.Host) {
			hosts = append(hosts, t.Claim.Host)
		}
		row, apply, err := x.reconcileEntry(t, committed, unstable, updating)
		if ctx.Err() != nil {
			return results
		}
		if err == nil && (updating || t.Claim.Level == p.Indexed) {
			err, apply = apply(), nil
		}
		if err != nil {
			fail(&r, &r.Entry, t.Path, err)
		} else if apply == nil {
			r.Entry = p.Verified
		}
		rows[i], pending[i], results[i] = row, apply, r
	}
	if updating {
		for _, host := range hosts {
			if ctx.Err() != nil {
				return results
			}
			x.refreshRows(host, committed, rows, results)
		}
		return results
	}
	// 入口复核失败的目标不改档：索引按磁盘现状保留其旧行，其余目标照新主张同步。
	synced := committed
	synced.Claims = slices.Clone(committed.Claims)
	for _, r := range results {
		if r.Entry != p.VerificationFailed {
			continue
		}
		t := r.Target
		j := slices.IndexFunc(synced.Claims, func(c p.Claim) bool { return c.ID == t.Claim.ID && c.Host == t.Claim.Host })
		if j < 0 {
			continue
		}
		disk, err := s.readIndex(t)
		_, kept := disk.rows[filepath.Join(t.Path, "SKILL.md")]
		synced.Claims[j].Level = p.Disabled
		if err == nil && kept {
			synced.Claims[j].Level = p.Indexed
		}
	}
	for _, host := range hosts {
		health := p.IndexHealth{State: p.IndexFailed}
		if ctx.Err() != nil {
			return results
		}
		if unstable == nil {
			health = s.SyncIndex(host, synced)
		}
		for i := range results {
			r := &results[i]
			t := r.Target
			if t.Claim.Host != host {
				continue
			}
			if r.Entry == p.VerificationFailed {
				fail(r, &r.Index, t.IndexPath, blocked(t.Path, "入口未完成，未核对索引。请处理入口后重新确认。"))
				if t.RulePath != "" {
					checkRule(r, nil)
				}
				continue
			}
			disk, err := s.readIndex(t)
			checkIndex(r, rows[i], disk, err)
			if r.Index == p.Verified && t.IndexMode == cliMode && health.Command != p.Verified {
				fail(r, &r.Index, filepath.Join(t.IndexPath, "search"), blocked(filepath.Join(t.IndexPath, "search"), "索引行已就位，但查询入口不可用。请修复索引后再确认。"))
			}
			if r.Index == p.VerificationFailed {
				r.Issues = append(r.Issues, health.Issues...)
			}
			if t.RulePath != "" {
				checkRule(r, inspectRule(t))
			}
			if pending[i] == nil {
				continue
			}
			if health.State == p.IndexFailed {
				if r.Index != p.VerificationFailed {
					r.Issues = append(r.Issues, health.Issues...)
				}
				fail(r, &r.Entry, t.Path, blocked(t.Path, "索引同步失败，无法确认旧行已撤回，入口保持原档位。请修复索引后重新确认。"))
			} else if r.Index != p.NotApplicable {
				fail(r, &r.Entry, t.Path, blocked(t.Path, "索引行未撤回，入口保持原档位。请修复索引后重新确认。"))
			} else if err := pending[i](); err != nil {
				fail(r, &r.Entry, t.Path, err)
			} else {
				r.Entry = p.Verified
			}
		}
	}
	return results
}

// reconcileEntry 复核目标并返回待执行的入口写入；复核失败时不返回写入。
func (x *exposureRun) reconcileEntry(t p.InstallTarget, committed p.Records, unstable error, updating bool) (indexRow, func() error, error) {
	if unstable != nil {
		return indexRow{}, nil, unstable
	}
	profile, err := x.committedTarget(t, committed)
	if err != nil {
		return indexRow{}, nil, err
	}
	entry, err := x.origins.entry(t.Original, t.Root, t.Claim.ID)
	if err != nil {
		return indexRow{}, nil, err
	}
	row := rowFor(t, entry)
	preserved, err := entrances(t, entry.Name, profile, x.scan, p.Catalog{}, true)
	before := t.Preserved
	if updating {
		// 另一宿主的专属入口手改只影响它自己的刷新。
		unrelated := func(i p.Installation) bool { return !slices.Contains(i.Hosts, t.Claim.Host) }
		preserved = slices.DeleteFunc(preserved, unrelated)
		before = slices.DeleteFunc(slices.Clone(before), unrelated)
	}
	if err == nil && !sameReaders(preserved, before) {
		err = blocked(t.Path, "共享入口或读者已变化。请重新预览后确认。")
	}
	if err != nil {
		return row, nil, err
	}
	if t.Claim.Level == p.Disabled {
		files, err := removeEntry(t, false)
		if err == nil && !slices.Equal(files, t.Work.EntryFiles) {
			err = blocked(t.Path, "入口在确认后已变化。请重新预览后确认。")
		}
		return indexRow{Path: filepath.Join(t.Path, "SKILL.md")}, func() error { _, err := removeEntry(t, true); return err }, err
	}
	files, err := filesFor(t, entry)
	if err != nil {
		return row, nil, err
	}
	var plan entryPlan
	if updating {
		plan, err = updatePlan(t, files)
	} else {
		plan, err = planEntry(t, files, entry)
		if err == nil && (t.Work.EntryDigest != plan.digest() || !slices.Equal(plan.paths(), t.Work.EntryFiles)) {
			err = blocked(t.Path, "入口或原件在确认后已变化。请重新预览后确认。")
		}
	}
	if err != nil {
		return row, nil, err
	}
	return row, func() error {
		if err := applyPlan(x.origins.ctx, t, plan); err != nil {
			return err
		}
		return entryReadback(t, files)
	}, nil
}

// currentClaims 核对已确认的主张仍与登记一致；解除还须覆盖该技能的全部主张。
func currentClaims(records p.Records, approved p.ExitScope) bool {
	var owned []p.Claim
	for _, c := range records.Claims {
		if c.ID == approved.ID {
			owned = append(owned, c)
		}
	}
	for _, a := range approved.Claims {
		if !slices.Contains(owned, a) {
			return false
		}
	}
	return !approved.Release || len(owned) == len(approved.Claims)
}

// Withdraw 按已确认的旧范围逐宿主撤回：先按撤后主张重建该宿主索引并在末位消费者时撤规则，
// 再删入口。该宿主任一步失败后，余下入口记为未执行；重查时按实物重新核对，不沿用旧观察。
// 项目范围不经此入口，非空 Scope.Workspace 全部记为未执行且零写入。
func (s *Projection) Withdraw(approved p.ExitScope) p.Withdrawal {
	var w p.Withdrawal
	for _, kept := range approved.Preserved {
		w.Preserved = append(w.Preserved, kept.Path)
	}
	failed := filepath.Join(s.locations.ConfigDir, "com.dimon.kitmesh", "registry.json")
	var records p.Records
	var err error
	if approved.Scope.Workspace != "" {
		failed, err = string(approved.Scope.Workspace), errors.New("这是项目范围，不经个人撤回。请从项目设置调整。")
	} else if records, err = registry.New(s.locations).Load(); err == nil && !currentClaims(records, approved) {
		err = errors.New("主张在确认后已变化。未执行撤回，请重新预览后确认。")
	}
	if err != nil {
		w.Failed = append(w.Failed, issue(failed, err))
		for _, t := range approved.Targets {
			w.NotRun = append(w.NotRun, t.Path)
		}
		return w
	}
	after := records
	after.Claims = slices.Clone(records.Claims)
	for i, c := range after.Claims {
		if c.ID == approved.ID && slices.ContainsFunc(approved.Claims, func(a p.Claim) bool { return a.Host == c.Host }) {
			after.Claims[i].Level = p.Disabled
		}
	}
	var hosts []p.Host
	for _, t := range approved.Targets {
		if !slices.Contains(hosts, t.Claim.Host) {
			hosts = append(hosts, t.Claim.Host)
		}
	}
	for _, host := range hosts {
		group := slices.DeleteFunc(slices.Clone(approved.Targets), func(t p.InstallTarget) bool { return t.Claim.Host != host })
		it, err := s.indexTarget(host, p.IndexMode(cmp.Or(records.IndexModes[host], catalogMode)))
		hadRule := false
		if err == nil && it.RulePath != "" {
			_, hadRule, err = ruleRead(it.RulePath, it.Guidance)
		}
		if err == nil {
			err = s.syncIndex(it, after)
		}
		if err != nil {
			w.Failed = append(w.Failed, flatten(err)...)
			for _, t := range group {
				w.NotRun = append(w.NotRun, t.Path)
			}
			continue
		}
		if hadRule && len(indexed(after, host)) == 0 {
			w.Removed = append(w.Removed, it.RulePath)
		}
		stopped := false
		for _, t := range group {
			if stopped {
				w.NotRun = append(w.NotRun, t.Path)
				continue
			}
			files, err := removeEntry(t, true)
			switch {
			case err != nil:
				w.Failed = append(w.Failed, issue(t.Path, err))
				stopped = true
			case len(files) == 0:
				w.Missing = append(w.Missing, t.Path)
			default:
				w.Removed = append(w.Removed, t.Path)
			}
		}
	}
	if len(w.Failed)+len(w.NotRun) == 0 {
		s.recheck(&w, approved, after)
	}
	return w
}

// recheck 在退出执行点按撤后主张核对残留，解除时覆盖所有宿主，不沿用预览。
// 未列入确认范围的入口、索引行或规则，或核对失败，都记为失败并写明位置与原因；只读，不补撤。
func (s *Projection) recheck(w *p.Withdrawal, approved p.ExitScope, after p.Records) {
	m, owned := managed(after, approved.ID)
	if !owned {
		w.Failed = append(w.Failed, p.Issue{Path: string(approved.ID.Source), Reason: "该技能未接管或已解除。请重新预览后确认。"})
		return
	}
	o, found := originalIn(after, m)
	if !found {
		o = p.Original{RegisteredRoot: p.RegisteredRoot{Path: p.CanonicalPath(filepath.Join(string(m.CheckoutRoot), filepath.FromSlash(m.ID.RelativeDir)))}}
	}
	for _, entry := range approved.Entries(discovery.Roots(s.locations.Home), m.DirectorySlug) {
		c := p.Claim{ID: entry.ID, Host: entry.Host, Level: p.Disabled}
		t, residue, issue := s.releaseTarget(c, o, m, after)
		switch {
		case issue != nil:
			w.Failed = append(w.Failed, *issue)
		case t.Work.AppendRule:
			w.Failed = append(w.Failed, p.Issue{Path: t.RulePath, Reason: "撤回后规则仍在，未列入本次确认。请重新预览后确认。"})
		case t.Work.AddIndexRow:
			w.Failed = append(w.Failed, p.Issue{Path: t.IndexPath, Reason: "撤回后索引行仍在，未列入本次确认。请重新预览后确认。"})
		case residue:
			w.Failed = append(w.Failed, p.Issue{Path: t.Path, Reason: "撤回后入口仍在，未列入本次确认。请重新预览后确认。"})
		default:
			w.Verified = append(w.Verified, entry)
			if !slices.Contains(w.Removed, t.Path) && !slices.Contains(w.Missing, t.Path) {
				w.Missing = append(w.Missing, t.Path)
			}
		}
	}
}
