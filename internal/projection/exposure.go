package projection

// 个人档位的预览、调和与撤回。
// 预览只读，逐项核对身份、物理根、档位、宿主、路径与读者；不合格项进 Skipped，不阻断其他项。
// 调和只消费成功提交且与磁盘登记一致的 Records：先写或改档入口，再逐宿主交 SyncIndex，
// 最后才撤停用目标的入口。撤回按宿主依次处理规则、索引行和入口，失败后同宿主其余项不执行。

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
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

var errStopUnregisteredHost = errors.New("该宿主尚未启用此技能，无需停用。")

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
			} else if plan, err := planEntry(t, files, entry, false); err != nil {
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
	var rows []indexRow
	departing := make(map[indexBatchScope]map[string]indexRow)
	batch := len(selection.Items) > 1
	for _, item := range selection.Items {
		if item.Level == p.Unselected {
			continue
		}
		t, row, err := x.levelTarget(item, catalog, records)
		if err == nil && seen[strings.ToLower(t.Path)] {
			err = blocked(t.Path, "本批多项选中同一目标。请只保留一项后重新确认。")
		}
		if err != nil {
			path := string(item.Location.Dir)
			skip := p.Skip{Location: item.Location, Host: item.Host}
			if errors.Is(err, errStopUnregisteredHost) {
				skip.Unchanged = true
				skip.Issue = p.Issue{Path: path, Reason: errStopUnregisteredHost.Error()}
			} else {
				skip.Issue = issue(path, err)
			}
			impact.Skipped = append(impact.Skipped, skip)
			continue
		}
		seen[strings.ToLower(t.Path)] = true
		impact.Targets = append(impact.Targets, t)
		rows = append(rows, row)
		if leavesIndexed(records, t.Claim) {
			scope := indexScopeOf(t)
			if departing[scope] == nil {
				departing[scope] = make(map[string]indexRow)
			}
			departing[scope][row.Path] = row
		}
	}
	for i := range impact.Targets {
		t := &impact.Targets[i]
		if t.Claim.Level != p.Disabled {
			x.s.previewLevelIndex(t, rows[i], records, departing[indexScopeOf(*t)])
		}
	}
	s.previewExitBatch(impact.Targets, records)
	if batch {
		if slices.ContainsFunc(selection.Items, func(item p.Selection) bool {
			return item.Level != p.Unselected && item.Level != p.Disabled
		}) {
			omitSatisfiedTargets(&impact, selection.Items, records)
		}
	}
	s.discloseBatchIndex(&impact)
	return impact, nil
}

func omitSatisfiedTargets(impact *p.Impact, items []p.Selection, records p.Records) {
	impact.Targets = slices.DeleteFunc(impact.Targets, func(t p.InstallTarget) bool {
		old, found := claimFor(records, t.Claim.ID, t.Claim.Host)
		w := t.Work
		if !found || old.Level != t.Claim.Level || len(w.EntryFiles) != 0 || len(w.IndexFiles) != 0 ||
			w.AddIndexRow || w.AppendRule || w.RemoveRulePath != "" || w.IndexIssue != nil || w.RuleIssue != nil || w.ExitIssue != nil {
			return false
		}
		for _, item := range items {
			if item.ID == t.Claim.ID && item.Host == t.Claim.Host && item.Level == t.Claim.Level {
				impact.Skipped = append(impact.Skipped, p.Skip{Location: item.Location, Host: item.Host, Unchanged: true, Issue: p.Issue{
					Path: t.Path, Reason: "登记和入口已符合所选档位，无需再次执行。",
				}})
				break
			}
		}
		return true
	})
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
func (x *exposureRun) levelTarget(item p.Selection, catalog p.Catalog, records p.Records) (p.InstallTarget, indexRow, error) {
	if slices.ContainsFunc(catalog.Unattributed, func(r p.Row) bool { return r.RowID == item.Location.RowID }) {
		return p.InstallTarget{}, indexRow{}, blocked(string(item.Location.Dir), "该行未归因到受管技能，不写入。请先接管后再调整。")
	}
	i := slices.IndexFunc(catalog.Skills, func(k p.Skill) bool { return k.RowID == item.Location.RowID })
	if i < 0 || catalog.Skills[i].ID != item.ID || catalog.Skills[i].Dir != item.Location.Dir || catalog.Skills[i].DirectoryID != item.Location.DirectoryID {
		return p.InstallTarget{}, indexRow{}, blocked(string(item.Location.Dir), "所选行与当前目录不符。请重新扫描后选择。")
	}
	m, owned := managed(records, item.ID)
	if !owned || !pathmatch.Directory(string(item.Location.Dir), string(item.Original.Path)) ||
		!slices.ContainsFunc(records.Originals, func(o p.Original) bool { return sameOriginal(o, item.Original) }) {
		return p.InstallTarget{}, indexRow{}, blocked(string(item.Location.Dir), "所选原件不是已接管的登记原件。请选择受管原件。")
	}
	profile, ok := x.profiles[item.Host]
	if !ok {
		for _, host := range x.unavailable {
			if host.Host == item.Host {
				return p.InstallTarget{}, indexRow{}, blocked(host.Path, host.Reason)
			}
		}
	}
	if !ok || !slices.Contains(hostprofile.Support(profile, personalScope).Levels, item.Level) {
		return p.InstallTarget{}, indexRow{}, blocked(x.s.hostRoot(item.Host), "宿主不可用或不支持该档位。请重选宿主和档位。")
	}
	claim, has := claimFor(records, item.ID, item.Host)
	if !has && item.Level == p.Disabled {
		return p.InstallTarget{}, indexRow{}, errStopUnregisteredHost
	}
	claim.ID, claim.Host, claim.Level = item.ID, item.Host, item.Level
	entry, err := x.origins.entry(item.Original, m.CheckoutRoot, item.ID)
	if err != nil {
		return p.InstallTarget{}, indexRow{}, err
	}
	t := choice(claim, item.Original, m.CheckoutRoot, m.DirectorySlug, profile, records.IndexModes[item.Host])
	if err := outsideSources(t, records, catalog); err != nil {
		return t, indexRow{}, err
	}
	if t.Preserved, err = entrances(t, entry.Name, profile, x.scan, catalog, true); err != nil {
		return t, indexRow{}, err
	}
	if t.Claim.Level == p.Disabled {
		for _, kept := range t.Preserved {
			if kept.Workspace == "" && kept.AsFound != t.Path && slices.Contains(kept.Hosts, t.Claim.Host) {
				return t, indexRow{}, blocked(kept.AsFound, "共享入口仍供该宿主读取，停用不能切断它。请先处理共享入口。")
			}
		}
		if t.Work.OriginalDigest, err = exitOriginalDigest(t.Original.Path); err != nil {
			return t, indexRow{}, err
		}
		t.Work.EntryFiles, err = removeEntry(t, false)
		if err != nil {
			return t, indexRow{}, err
		}
		return t, indexRow{}, nil
	}
	files, err := filesFor(t, entry)
	if err != nil {
		return t, indexRow{}, err
	}
	plan, err := planEntry(t, files, entry, true)
	if err != nil {
		return t, indexRow{}, err
	}
	t.Work.EntryFiles = plan.paths()
	t.Work.EntryDigest = plan.digest()
	return t, rowFor(t, entry), nil
}

func leavesIndexed(records p.Records, next p.Claim) bool {
	old, ok := claimFor(records, next.ID, next.Host)
	return ok && old.Level == p.Indexed && next.Level != p.Indexed && next.Level != p.Disabled
}

func (s *Projection) previewLevelIndex(t *p.InstallTarget, row indexRow, records p.Records, departing map[string]indexRow) {
	disk, _, indexErr := s.readBatchIndex(*t, records, departing)
	t.Work.IndexDigest = new(exitFileDigest(disk.data))
	if _, withdrawing := departing[row.Path]; withdrawing {
		withdrawal, err := s.indexWithdrawal(*t, disk)
		t.Work.IndexExit = &withdrawal
		if indexErr == nil {
			indexErr = err
		}
	}
	previewIndexWork(t, row, disk, indexErr)
	if t.RulePath != "" {
		if _, found, err := ruleRead(t.RulePath, t.Guidance); err != nil {
			t.Work.RuleIssue = new(issue(t.RulePath, err))
		} else {
			t.Work.AppendRule = !found
		}
	}
}

// previewRelease 按每条现有主张列出仍需撤回的入口、索引行与规则。原件失联时不读原件，
// 只凭受管标记判定可撤范围；全部缺失时不列目标，即零写计划。
func (x *exposureRun) previewRelease(impact *p.Impact, item p.Selection, records p.Records) {
	m, owned := managed(records, item.ID)
	if !owned {
		impact.Skipped = append(impact.Skipped, p.Skip{Location: item.Location, Unchanged: true, Issue: p.Issue{Path: string(item.Location.Dir), Reason: "该技能未接管，无需解除。"}})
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
			impact.Skipped = append(impact.Skipped, p.Skip{Location: item.Location, Host: c.Host, Unchanged: true, Issue: p.Issue{Path: t.Path, Reason: "入口、索引行与规则均已确认缺失，无需撤回。"}})
		default:
			impact.Targets = append(impact.Targets, t)
		}
	}
}

// releaseTarget 按实物核对一个主张撤下后的残留。
func (s *Projection) releaseTarget(c p.Claim, o p.Original, m p.ManagedSkill, records p.Records) (p.InstallTarget, bool, *p.Issue) {
	t, _, err := s.prepareExitTarget(c, o, m, records, exitRuleCurrent)
	if err != nil {
		return t, true, new(issue(t.Path, err))
	}
	return t, len(t.Work.EntryFiles) > 0 || t.Work.AddIndexRow || t.Work.AppendRule, nil
}

type entryPlan struct {
	write     []artifact
	remove    []string
	completed []string
	before    map[string]artifact
	directory p.FileID
	agents    p.FileID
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

// planEntry 预览和发布复核共用同一入口计划。恢复只接纳能核实归属的旧档、新档与两者的合法中间产物。
func planEntry(t p.InstallTarget, files entryFiles, entry p.Entry, changingLevel bool) (entryPlan, error) {
	plan, err := entryDirectories(t.Path)
	if err != nil {
		return plan, err
	}
	if plan.directory == "" {
		plan.write = files.files
		return plan, nil
	}
	var recovery string
	if changingLevel {
		recovery = entryRecovery(t.Path) + "重新扫描后再次选择目标档位。"
	}
	markerPath := filepath.Join(t.Path, markerName)
	markerIssue := func(reason, ordinary string) error {
		if recovery == "" {
			return blocked(markerPath, ordinary)
		}
		return blocked(markerPath, reason+recovery)
	}
	owner, err := readMarker(markerPath)
	if err != nil || !owner.matches(t) {
		return plan, markerIssue("无法核实入口归属或标记的正文摘要。",
			"无法核实该入口的宿主、原件或所有权。请保留现有内容并改选，或恢复原标记。")
	}
	if owner.BodyHash == "" {
		return plan, markerIssue("无法核实入口归属或标记的正文摘要。",
			"标记缺少正文摘要，无法核实受管入口。请核对标记后重试索引操作。")
	}
	if owner.BodyHash == files.owner.BodyHash {
		missing, err := files.inspectOwned(t, owner, recovery)
		if err != nil {
			return plan, err
		}
		if err := inspectEntryNames(t.Path, expectedPaths(files.files), true); err != nil {
			return plan, err
		}
		plan.write = missing
		return plan, nil
	}
	old := t
	old.Claim.Level = p.Direct
	if t.Claim.Level == p.Direct {
		old.Claim.Level = p.ManualOnly
	}
	before, err := filesFor(old, entry)
	if err != nil {
		return plan, err
	}
	if owner.BodyHash != before.owner.BodyHash && changingLevel {
		for _, candidate := range []p.InstallTarget{old, t} {
			legacy, err := filesForFormat(candidate, entry, true)
			if err != nil {
				return plan, err
			}
			if owner.BodyHash == legacy.owner.BodyHash {
				before = legacy
				break
			}
		}
	}
	if owner.BodyHash != before.owner.BodyHash {
		return plan, markerIssue("标记的正文摘要与受管旧档或新档均不符。",
			"标记的正文摘要与原件不符。请核对原标记及正文后重新确认。")
	}
	err = planTransition(t.Path, before, files, &plan, recovery)
	return plan, err
}

// digest 绑定物理目录、已核实的待替换字节和每项待写产物。
func (e entryPlan) digest() string {
	var b bytes.Buffer
	b.WriteString(string(e.directory) + "\x00" + string(e.agents) + "\x00")
	for _, a := range e.write {
		b.WriteString(a.path + "\x00" + a.link + "\x00" + a.source + "\x00")
		b.Write(a.data)
		b.WriteByte(0)
	}
	for _, r := range e.remove {
		b.WriteString(r + "\x00")
	}
	for _, path := range slices.Sorted(maps.Keys(e.before)) {
		a := e.before[path]
		b.WriteString(path + "\x00" + a.link + "\x00")
		b.Write(a.data)
		b.WriteByte(0)
	}
	return bodyHash(b.Bytes())
}

// removeEntry 核对标记、正文摘要、资源链接与隔离策略，以摘要一致的正文头末行判断是否常驻。
// apply 为假时只返回待删路径。先撤资源和 agents，再撤正文，最后撤标记，供中断后核实档位与归属。
func removeEntry(t p.InstallTarget, apply bool) ([]string, error) {
	exists, err := directory(t.Path)
	if err != nil || !exists {
		return nil, err
	}
	ownerPath := filepath.Join(t.Path, markerName)
	recovery := entryRecovery(t.Path) + "移走后重新检查或重新预览，再确认。"
	badDigest := "入口标记的正文摘要格式无法识别，整处保留。" + recovery
	owner, err := readMarker(ownerPath)
	if errors.Is(err, os.ErrNotExist) {
		names, readErr := os.ReadDir(t.Path)
		if readErr != nil {
			return nil, readErr
		}
		if len(names) == 0 {
			files := []string{t.Path}
			if apply {
				return files, os.Remove(t.Path)
			}
			return files, nil
		}
	}
	var wrongType markerBodyHashTypeError
	if errors.As(err, &wrongType) {
		return nil, blocked(ownerPath, badDigest)
	}
	if accessErr := exitAccessError(err); accessErr != nil {
		return nil, accessErr
	}
	if err != nil || !owner.matches(t) {
		return nil, blocked(ownerPath, "无法核实该入口的宿主、原件或所有权，整处保留。请恢复原标记或手动处理。")
	}
	bodyPath := filepath.Join(t.Path, "SKILL.md")
	body, err := readRegular(bodyPath)
	bodyExists := err == nil
	if !bodyExists && !errors.Is(err, os.ErrNotExist) {
		if accessErr := exitAccessError(err); accessErr != nil {
			return nil, accessErr
		}
		return nil, err
	}
	if owner.BodyHash == "" {
		return nil, blocked(ownerPath, "入口标记缺少正文摘要，整处保留。"+recovery)
	}
	if digest, err := hex.DecodeString(owner.BodyHash); err != nil || len(digest) != sha256.Size {
		return nil, blocked(ownerPath, badDigest)
	}
	if bodyExists && !strings.EqualFold(bodyHash(body), owner.BodyHash) {
		return nil, blocked(bodyPath, "正文与标记记录不符，整处保留。"+recovery)
	}
	isolated := bodyExists && isolatedEntryBody(body)
	const foreign = "入口含非受管内容，整处保留。"
	checkLink := func(path, dir string) error {
		target, err := os.Readlink(path)
		if errors.Is(err, os.ErrPermission) {
			return exitAccessError(err)
		}
		if err != nil || filepath.Base(target) != filepath.Base(path) || !pathmatch.Directory(filepath.Dir(target), dir) {
			return blocked(path, foreign+"请移走后重新撤回。")
		}
		return nil
	}
	var files []string
	names, err := os.ReadDir(t.Path)
	if err != nil {
		return nil, err
	}
	for _, e := range names {
		path := filepath.Join(t.Path, e.Name())
		switch e.Name() {
		case markerName, "SKILL.md":
			continue
		case "agents":
			if info, err := os.Lstat(path); err != nil {
				return nil, err
			} else if !info.IsDir() {
				return nil, blocked(path, foreign+"请移走后重新撤回。")
			}
			children, err := os.ReadDir(path)
			if err != nil {
				return nil, err
			}
			for _, c := range children {
				child := filepath.Join(path, c.Name())
				switch {
				case c.Name() != "openai.yaml":
					if err := checkLink(child, filepath.Join(string(t.Original.Path), "agents")); err != nil {
						return nil, err
					}
				case !bodyExists:
					return nil, blocked(child, "入口缺少 SKILL.md，无法确认此文件的来源，整处保留。"+recovery)
				case !isolated:
					return nil, blocked(child, "常驻入口不应包含此文件，无法确认来源，整处保留。请移走此文件，重新检查或重新预览后再确认。")
				default:
					data, err := readRegular(child)
					if accessErr := exitAccessError(err); accessErr != nil {
						return nil, accessErr
					}
					if err != nil || string(data) != isolationPolicy {
						return nil, blocked(child, foreign+"请移走此文件，重新检查或重新预览后再确认。")
					}
				}
				files = append(files, child)
			}
			files = append(files, path)
		default:
			if err := checkLink(path, string(t.Original.Path)); err != nil {
				return nil, err
			}
			files = append(files, path)
		}
	}
	if bodyExists {
		files = append(files, bodyPath)
	}
	files = append(files, ownerPath)
	if !apply {
		return files, nil
	}
	for _, path := range files {
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	return files, os.Remove(t.Path)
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

func (x *exposureRun) committedTarget(t p.InstallTarget, committed p.Records, level p.ExposureLevel) (p.Profile, error) {
	profile, ok := x.profiles[t.Claim.Host]
	if !ok {
		return profile, blocked(x.s.hostRoot(t.Claim.Host), "宿主已不可用。请重新检测并选择宿主。")
	}
	m, owned := managed(committed, t.Claim.ID)
	c, has := claimFor(committed, t.Claim.ID, t.Claim.Host)
	if !owned || !has || c.Level != level || !pathmatch.Directory(string(m.CheckoutRoot), string(t.Root)) ||
		!slices.Contains(hostprofile.Support(profile, personalScope).Levels, t.Claim.Level) ||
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

// Reconcile 只消费已确认影响与成功提交的 Records。已受管个人技能离开按需时须先经 WithdrawIndexChange 撤回旧索引，
// 再提交新档位并由此入口发布。改入按需在提交后写入口与索引。实物一致时零写。
// 项目范围不经此入口，非空 Scope.Workspace 整批拒绝且零写入。
func (s *Projection) Reconcile(approved p.Impact, committed p.Records) []p.Readback {
	return s.ReconcileContext(context.Background(), approved, committed)
}

func (s *Projection) ReconcileContext(ctx context.Context, approved p.Impact, committed p.Records) []p.Readback {
	batch := NewExitBatch(committed, nil)
	batch.WatchIndex(approved.Targets)
	return s.reconcile(ctx, approved, committed, &batch)
}

// ReconcileBatch 核对已提交档位，只改确认的索引行，并承接本批已提交撤回写出的表字节。
func (s *Projection) ReconcileBatch(ctx context.Context, approved p.Impact, committed p.Records, batch *ExitBatch) []p.Readback {
	return s.reconcile(ctx, approved, committed, batch)
}

func (s *Projection) reconcile(ctx context.Context, approved p.Impact, committed p.Records, batch *ExitBatch) []p.Readback {
	if approved.Scope.Workspace != "" {
		return rejectAll(approved.Targets, fmt.Sprintf("%s 是项目范围，不经个人调和。请从项目设置调整。", approved.Scope.Workspace))
	}
	x := s.runContext(ctx)
	updating := approved.Operation == UpdateExisting
	results := make([]p.Readback, len(approved.Targets))
	rows := make([]indexRow, len(results))
	pending := make([]func(*p.Readback) error, len(results))
	var hosts []p.Host
	if (approved.Operation == p.SelectIndexMode || approved.Operation == p.RepairIndex) && approved.Scope.Host != "" {
		hosts = append(hosts, approved.Scope.Host)
	}
	unstable := s.stable(committed)
	if unstable == nil {
		for _, target := range approved.Targets {
			if target.Claim.Level != p.Disabled {
				continue
			}
			if err := checkEntryRemovalAccess(target); err != nil {
				for i, t := range approved.Targets {
					r := readback(t)
					fail(&r, &r.Entry, target.Path, err)
					results[i] = r
				}
				return results
			}
		}
	}
	for i, t := range approved.Targets {
		r := readback(t)
		c, saved := claimFor(committed, t.Claim.ID, t.Claim.Host)
		r.ClaimSaved = unstable == nil && saved && c.Level == t.Claim.Level && c.Level != p.Disabled
		if !slices.Contains(hosts, t.Claim.Host) {
			hosts = append(hosts, t.Claim.Host)
		}
		if unstable != nil {
			r.RegistryUnknown = true
			var problem issueError
			var load *registry.LoadError
			if errors.As(unstable, &load) {
				reason, raw := registry.ErrorDetails(load)
				problem = issueError{Path: load.Path, Reason: reason, RawErr: raw}
			} else {
				problem = issueError(issue(t.Path, unstable))
				problem.Reason = "登记状态未知。请重新读取后核对。" + problem.Reason
			}
			fail(&r, &r.Entry, t.Path, problem)
			results[i] = r
			continue
		}
		if batch != nil && t.Work.IndexDigest != nil && t.Work.IndexIssue != nil {
			r.Entry = p.VerificationFailed
			r.Issues = append(r.Issues, *t.Work.IndexIssue)
			results[i] = r
			continue
		}
		row, apply, err := x.reconcileEntry(t, committed, updating, t.Claim.Level)
		if ctx.Err() != nil {
			return results
		}
		if err == nil && t.Work.IndexDigest != nil && t.Claim.Level != p.Indexed {
			disk, readErr := s.readIndex(t)
			err = readErr
			if _, found := disk.rows[row.Path]; err == nil && found {
				err = blocked(disk.file, "旧索引行未撤回。请保留原行并核对归属。")
			}
		}
		if err == nil && (updating || t.Claim.Level == p.Indexed || t.Work.IndexDigest != nil) {
			err, apply = apply(&r), nil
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
		scoped := batch != nil && slices.ContainsFunc(approved.Targets, func(t p.InstallTarget) bool {
			return t.Claim.Host == host && t.Work.IndexDigest != nil
		})
		if unstable == nil {
			if !scoped {
				health = s.SyncIndex(host, synced)
			} else {
				health = s.syncBatchIndex(host, rows, results, batch)
			}
		}
		for i := range results {
			r := &results[i]
			t := r.Target
			if t.Claim.Host != host {
				continue
			}
			if r.Entry == p.VerificationFailed {
				if scoped && t.Claim.Level != p.Indexed {
					disk, err := s.readIndex(t)
					checkIndex(r, indexRow{Path: filepath.Join(t.Path, "SKILL.md")}, disk, err)
					continue
				}
				fail(r, &r.Index, t.IndexPath, blocked(t.Path, "入口未完成，未核对索引。请处理入口后重新确认。"))
				if t.RulePath != "" {
					checkRule(r, nil)
				}
				continue
			}
			disk, err := s.readIndex(t)
			checkIndex(r, rows[i], disk, err)
			if scoped && t.Claim.Level == p.Indexed && health.State == p.IndexFailed {
				r.Index = p.VerificationFailed
			}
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
				fail(r, &r.Entry, t.Path, blocked(t.Path, "索引同步失败，磁盘入口尚未写入。请修复索引后重新确认。"))
			} else if r.Index != p.NotApplicable {
				fail(r, &r.Entry, t.Path, blocked(t.Path, "索引行未撤回，磁盘入口尚未写入。请核对索引后重新确认。"))
			} else if err := pending[i](r); err != nil {
				fail(r, &r.Entry, t.Path, err)
			} else {
				r.Entry = p.Verified
			}
		}
	}
	return results
}

// reconcileEntry 复核目标并返回待执行的入口写入；复核失败时不返回写入。
func (x *exposureRun) reconcileEntry(t p.InstallTarget, committed p.Records, updating bool, level p.ExposureLevel) (indexRow, func(*p.Readback) error, error) {
	profile, err := x.committedTarget(t, committed, level)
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
		return indexRow{Path: filepath.Join(t.Path, "SKILL.md")}, func(*p.Readback) error { _, err := removeEntry(t, true); return err }, err
	}
	files, err := filesFor(t, entry)
	if err != nil {
		return row, nil, err
	}
	var plan entryPlan
	if updating {
		plan, err = updatePlan(t, files)
	} else {
		plan, err = planEntry(t, files, entry, t.Work.IndexDigest != nil)
		if err == nil && (t.Work.EntryDigest != plan.digest() || !slices.Equal(plan.paths(), t.Work.EntryFiles)) {
			err = blocked(t.Path, "入口或原件在确认后已变化。请重新预览后确认。")
		}
	}
	if err != nil {
		return row, nil, err
	}
	return row, func(r *p.Readback) error {
		err := publishEntry(x.origins.ctx, t, plan, r, func() error { return entryReadback(t, files) })
		if err != nil {
			return publicationFailure(t.Path, err)
		}
		return nil
	}, nil
}

func publicationFailure(path string, err error) error {
	problem := issue(path, err)
	problem.HostReadUnconfirmed = true
	return issueError(problem)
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

// Withdraw 按已确认的旧范围逐宿主撤回：只撤已核实的宿主索引行和独占规则段，
// 再删入口。该宿主任一步失败后，余下入口记为未执行；重查时按实物重新核对，不沿用旧观察。
// 项目范围不经此入口，非空 Scope.Workspace 全部记为未执行且零写入。
func (s *Projection) Withdraw(approved p.ExitScope) p.Withdrawal {
	return s.withdraw(approved, false, false, nil, nil)
}

// WithdrawReviewed 在同一退出确认中遇到失败即停止，保留其余宿主的未执行回执。
func (s *Projection) WithdrawReviewed(approved p.ExitScope, recordOnly bool) p.Withdrawal {
	return s.withdraw(approved, true, recordOnly, nil, nil)
}

func (s *Projection) withdraw(approved p.ExitScope, reviewed, recordOnly bool, batch *ExitBatch, written map[string]string) p.Withdrawal {
	var w p.Withdrawal
	for _, kept := range approved.Preserved {
		w.Preserved = append(w.Preserved, kept.Path)
	}
	failed := filepath.Join(s.locations.ConfigDir, "com.dimon.kitmesh", "registry.json")
	var records p.Records
	var err error
	if approved.Scope.Workspace != "" {
		failed, err = string(approved.Scope.Workspace), errors.New("这是项目范围，不经个人撤回。请从项目设置调整。")
	} else if records, err = registry.New(s.locations).Load(); err == nil &&
		(!currentClaims(records, approved) || batch != nil && !batch.matches(records)) {
		err = errors.New("主张在确认后已变化。未执行撤回，请重新预览后确认。")
	}
	if err != nil {
		w.Failed = append(w.Failed, issue(failed, err))
		for _, t := range approved.Targets {
			w.NotRun = append(w.NotRun, t.Path)
		}
		return w
	}
	if recordOnly {
		s.verifyRecordOnlyExit(&w, approved, records)
		return w
	}
	m, owned := managed(records, approved.ID)
	if !owned {
		w.Failed = append(w.Failed, p.Issue{Path: string(approved.ID.Source), Reason: "该技能未接管或已解除。请重新选择。"})
		return w
	}
	patches := make([]exitTargetPatch, len(approved.Targets))
	for i, t := range approved.Targets {
		if t.Work.ExitIssue != nil {
			w.Failed = append(w.Failed, *t.Work.ExitIssue)
			continue
		}
		rule := exitRuleCurrent
		if t.Work.KeepExitRule {
			rule = exitRuleKeep
		}
		now, patch, err := s.prepareExitTarget(t.Claim, t.Original, m, records, rule)
		if err == nil && t.Work.OriginalDigest != "" {
			digest, readErr := exitOriginalDigest(t.Original.Path)
			if readErr != nil {
				err = readErr
			} else if digest != t.Work.OriginalDigest {
				source := filepath.Join(string(t.Original.Path), "SKILL.md")
				err = blocked(source, "原件正文在确认后已变化。请重新预览后确认。")
			}
		}
		if err == nil && (t.Path != now.Path || t.Work.ExitDigest != "" &&
			(t.Work.ExitDigest != now.Work.ExitDigest || !slices.Equal(t.Work.EntryFiles, now.Work.EntryFiles))) {
			reason := "待撤索引行、指引或入口已变化。请重新预览后确认。"
			if batch != nil {
				reason = "待撤内容与确认时不同：同批其他技能未停用，或磁盘内容已变化。请重新预览后确认。"
			}
			err = blocked(t.Path, reason)
		}
		if err == nil {
			err = checkEntryRemovalAccess(now)
		}
		if err == nil && batch != nil {
			err = batch.trackPatch(now, patch, written)
		}
		if err != nil {
			w.Failed = append(w.Failed, issue(t.Path, err))
		}
		patches[i] = patch
	}
	if len(w.Failed) != 0 {
		for _, t := range approved.Targets {
			w.NotRun = append(w.NotRun, t.Path)
		}
		return w
	}
	for i, t := range approved.Targets {
		if reviewed && len(w.Failed) != 0 {
			w.NotRun = append(w.NotRun, t.Path)
			continue
		}
		if err := patches[i].apply(&w); err != nil {
			w.Failed = append(w.Failed, issue(t.Path, err))
			w.NotRun = append(w.NotRun, t.Path)
			continue
		}
		files, err := removeEntry(t, true)
		switch {
		case err != nil:
			w.Failed = append(w.Failed, issue(t.Path, err))
		case len(files) == 0:
			w.Missing = append(w.Missing, t.Path)
		default:
			w.Removed = append(w.Removed, t.Path)
		}
	}
	after := records
	after.Claims = slices.Clone(records.Claims)
	for i, c := range after.Claims {
		if slices.Contains(approved.Claims, c) {
			after.Claims[i].Level = p.Disabled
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
		rule := exitRuleCurrent
		if slices.ContainsFunc(approved.Targets, func(t p.InstallTarget) bool {
			return t.Claim.Host == entry.Host && t.Work.KeepExitRule
		}) {
			rule = exitRuleKeep
		}
		t, _, err := s.prepareExitTarget(c, o, m, after, rule)
		switch {
		case err != nil:
			w.Failed = append(w.Failed, issue(t.Path, err))
		case t.Work.AppendRule:
			w.Failed = append(w.Failed, p.Issue{Path: t.RulePath, Reason: "撤回后规则仍在，未列入本次确认。请重新预览后确认。"})
		case t.Work.AddIndexRow:
			w.Failed = append(w.Failed, p.Issue{Path: t.IndexPath, Reason: "撤回后索引行仍在，未列入本次确认。请重新预览后确认。"})
		case len(t.Work.EntryFiles) != 0:
			w.Failed = append(w.Failed, p.Issue{Path: t.Path, Reason: "撤回后入口仍在，未列入本次确认。请重新预览后确认。"})
		default:
			w.Verified = append(w.Verified, entry)
			if !slices.Contains(w.Removed, t.Path) && !slices.Contains(w.Missing, t.Path) {
				w.Missing = append(w.Missing, t.Path)
			}
		}
	}
}
