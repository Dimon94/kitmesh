package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/identity"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
)

// Destination 是确认后的预计根。候选始终指向本轮实际读取的位置。
type SourcePreview struct {
	Input             string
	Profiles          []p.Profile
	BlockedHosts      []p.BlockedHost
	Selected          []p.SkillID
	Targets           map[p.Host]p.ExposureLevel
	Reviewing, Saving bool
	Review            *InstallReview
	Result            *InstallResult
	Retry             *p.InstallTarget
	digest            p.Digest
	rootInfo          os.FileInfo
	Retained, Reading bool
	Err               error
	Candidates        []p.SourceCandidate
	Preselected       []p.SkillID
	Branch            string
	Destination       p.CanonicalPath
	stage             *git.StagedCheckout
	cancel            context.CancelFunc
}

func (v *SourcePreview) discard() {
	if v == nil {
		return
	}
	if v.cancel != nil {
		v.cancel()
	}
	if v.stage != nil {
		if err := v.stage.Discard(); err != nil {
			log.Printf("无法清理来源暂存 %s。请检查目录权限。%v", v.stage.Checkout().Root, err)
		}
	}
}

// EditSource 在第一次改动时撤销旧候选，空字符串打开添加入口。
func (a *App) EditSource(input string) {
	a.replacePreview(&SourcePreview{Input: input})
}

func (a *App) CancelPreview() {
	a.replacePreview(nil)
}

func (a *App) replacePreview(next *SourcePreview) bool {
	m := a.model.Peek()
	if (m.MagpiePane != nil && m.MagpiePane.Working != "") || (m.Preview != nil && m.Preview.Saving) || (m.ExposurePreview != nil && m.ExposurePreview.Saving) {
		return false
	}
	if next != nil && (m.Loading || m.Blocked != nil || m.Reader != nil || m.Activity != nil || a.exiting) {
		return false
	}
	m.Preview.discard()
	m.MagpiePane = nil
	m.Preview = next
	m.ExposurePreview = nil
	a.model.Set(m)
	return true
}

func (a *App) PreviewSource(input string) {
	a.readPreview(input, nil, nil)
}

// PreviewRetained 只接受当前行与已登记的实际技能目录，不从名称或展示顺序推断位置。
func (a *App) PreviewRetained(row p.RowID, dir p.CanonicalPath) {
	a.readPreview(string(dir), &row, nil)
}

func (a *App) readPreview(input string, row *p.RowID, retry *p.InstallTarget) {
	ctx, cancel := context.WithCancel(context.Background())
	var mu sync.Mutex
	var ready *SourcePreview
	take := func() *SourcePreview {
		mu.Lock()
		defer mu.Unlock()
		result := ready
		ready = nil
		return result
	}
	request := &SourcePreview{Input: input, Retained: row != nil, Reading: true, cancel: func() {
		cancel()
		take().discard()
	}}
	if !a.replacePreview(request) {
		cancel()
		return
	}
	m := a.model.Peek()
	run := func() {
		defer cancel()
		result := &SourcePreview{Input: input, Retained: request.Retained}
		var err error
		if request.Retained {
			err = a.readRetained(ctx, result, m, *row)
		} else {
			err = a.readSource(ctx, result)
		}
		if err == nil {
			result.initChoices(a.locations, retry)
		} else {
			result.discard()
			result = &SourcePreview{Input: input, Retained: request.Retained, Err: err}
		}
		mu.Lock()
		if ctx.Err() == nil {
			ready, result = result, nil
		}
		mu.Unlock()
		result.discard()
		a.previewReads.Done()
		// 检查回传可以先更新 Signal。只替换本次请求，不回写旧浏览或检查状态。
		publish := func() {
			current := a.model.Peek()
			if current.Preview != request || a.exiting {
				return
			}
			current.Preview = take()
			a.model.Set(current)
		}
		if a.post == nil {
			publish()
			return
		}
		a.post(publish)
	}
	a.previewReads.Add(1)
	if a.post == nil {
		run()
		return
	}
	go run()
}

func localPath(home, input string) (string, error) {
	switch {
	case filepath.IsAbs(input):
		return input, nil
	case input == "~":
		return home, nil
	case strings.HasPrefix(filepath.ToSlash(input), "~/"):
		return home + input[1:], nil
	case strings.HasPrefix(strings.ToLower(input), "file:"):
		u, err := url.Parse(input)
		if err == nil && u.User == nil && (u.Host == "" || strings.EqualFold(u.Host, "localhost")) && !strings.ContainsAny(input, "?#") {
			path := u.Path
			if runtime.GOOS == "windows" && strings.HasPrefix(path, "/") {
				path = path[1:]
			}
			if filepath.IsAbs(path) {
				return filepath.FromSlash(path), nil
			}
		}
		return "", errors.New("无法读取文件地址。请选择本机文件夹或输入完整路径。")
	}
	return "", nil
}

func (a *App) readSource(ctx context.Context, v *SourcePreview) error {
	input := strings.TrimSpace(v.Input)
	path, err := localPath(a.locations.Home, input)
	if err != nil {
		return err
	}
	if path != "" {
		return v.collect(ctx, discovery.ScanLocalSourceContext(ctx, a.locations.Home, path), nil, p.Facts{}, "", "")
	}
	src, err := git.ParsePublic(input)
	if err != nil {
		return err
	}
	storage := filepath.Join(a.locations.ConfigDir, "com.dimon.kitmesh")
	if err := os.MkdirAll(storage, 0700); err != nil {
		return fmt.Errorf("无法暂存来源。请检查目录权限。%w", err)
	}
	storage, err = filepath.EvalSymlinks(storage)
	if err != nil {
		return fmt.Errorf("无法定位暂存目录。请检查目录后重试。%w", err)
	}
	stage, err := a.git.StagePublic(ctx, src, storage)
	if err != nil {
		return fmt.Errorf("读取 %s 失败。%w", src.Source, err)
	}
	v.stage, v.Destination = &stage, stage.Destination()
	checkout := stage.Checkout()
	return v.collect(ctx, discovery.ScanSourceContext(ctx, checkout.Root), &checkout, stage.Facts, src.Subpath, "")
}

func (a *App) readRetained(ctx context.Context, v *SourcePreview, m SkillReadModel, row p.RowID) error {
	for _, o := range readmodel.Retained(m.Catalog, m.Records.Originals, row) {
		if o.Path != p.CanonicalPath(v.Input) {
			continue
		}
		scan := discovery.ScanContext(ctx, nil, []p.Original{o})
		if err := scanError(scan); err != nil {
			return err
		}
		e := scan.Entries[0]
		if o.Anchor != nil {
			return v.collect(ctx, discovery.ScanLocalSourceContext(ctx, a.locations.Home, string(e.Dir)), nil, p.Facts{}, "", row)
		}
		if e.WorktreeRoot == "" {
			break
		}
		verified := identity.Resolve(scan, p.Records{}, p.LocalEvidence{})
		if len(verified.Skills) != 1 || verified.Skills[0].RowID != row {
			break
		}
		checkout := p.Checkout{Source: verified.Skills[0].ID.Source, Root: e.WorktreeRoot}
		facts, err := a.git.Inspect(ctx, checkout)
		if err != nil {
			return fmt.Errorf("无法读取 %s 的版本。请核对仓库后重试。%w", checkout.Root, err)
		}
		if facts.Dirty || facts.Identity.CheckoutRoot != checkout.Root || facts.Identity.NormalizedRemoteURL != string(checkout.Source) {
			return fmt.Errorf("%s 的来源或文件已变化。请检查工作树后重新扫描。", checkout.Root)
		}
		return v.collect(ctx, discovery.ScanSourceContext(ctx, checkout.Root), &checkout, facts, "", row)
	}
	return fmt.Errorf("找不到此条目在 %s 的原件。请重新扫描后选择。", v.Input)
}

func scanError(scan p.ScanResult) error {
	if scan.Outcome == p.Complete {
		return nil
	}
	issue := scan.Issues[0]
	return fmt.Errorf("%s　%s", issue.Path, issue.Detail())
}

func (v *SourcePreview) collect(ctx context.Context, scan p.ScanResult, checkout *p.Checkout, facts p.Facts, subpath string, row p.RowID) error {
	if err := scanError(scan); err != nil {
		return err
	}
	catalog := identity.Resolve(scan, p.Records{}, p.LocalEvidence{})
	fingerprints := make(map[p.CanonicalPath]string, len(scan.Entries))
	for _, entry := range scan.Entries {
		fingerprints[entry.Dir] = entry.Fingerprint
	}
	if checkout != nil {
		info, err := os.Stat(string(checkout.Root))
		if err != nil {
			return err
		}
		v.rootInfo, v.digest = info, facts.Identity
	}
	v.Branch = facts.Identity.Branch
	for _, s := range catalog.Skills {
		if err := ctx.Err(); err != nil {
			return err
		}
		if v.Retained && (s.RowID != row || string(s.Dir) != v.Input) {
			continue
		}
		o, err := discovery.OriginalAt(s.Dir)
		if err != nil {
			return err
		}
		v.Candidates = append(v.Candidates, p.SourceCandidate{ID: s.ID, Original: o, Checkout: checkout, Head: facts.Head, Fingerprint: fingerprints[s.Dir], Name: s.Name, Description: s.Description})
		if v.Retained || subpath != "" && (s.ID.RelativeDir == subpath || strings.HasPrefix(s.ID.RelativeDir, subpath+"/")) {
			v.Preselected = append(v.Preselected, s.ID)
		}
	}
	if len(v.Candidates) == 0 {
		return fmt.Errorf("未在 %s 找到所选原件。请重新扫描后选择。", v.Input)
	}
	return nil
}
