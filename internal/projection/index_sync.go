package projection

import (
	"bytes"
	"cmp"
	"encoding/json/v2"
	"errors"
	"os"
	"path/filepath"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

// SyncIndex 按已提交登记的模式和按需主张生成、切换或修复该宿主的个人索引，再只读读回。
// 只改带本宿主归属标记的索引目录和 KitMesh 受管规则段。外来占位、无法归属的行、
// 普通文件占用的查询入口和冲突规则保持原状，并报告原因。
func (s *Projection) SyncIndex(host p.Host, committed p.Records) p.IndexHealth {
	mode := p.IndexMode(cmp.Or(committed.IndexModes[host], catalogMode))
	t, err := s.indexTarget(host, mode)
	if err == nil {
		err = s.syncIndex(t, committed)
	}
	h := s.inspectIndex(host, mode, committed)
	if err != nil {
		h.Issues = append(flatten(err), h.Issues...)
		h.State = p.IndexFailed
	}
	return h
}

func flatten(err error) []p.Issue {
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var out []p.Issue
		for _, e := range joined.Unwrap() {
			out = append(out, flatten(e)...)
		}
		return out
	}
	return []p.Issue{issue("", err)}
}

// wantedRows 从本宿主专属根内已安装的按需入口取名称和描述。无法表示的路径和缺失入口各报一条错误，不进表。
func (s *Projection) wantedRows(t p.InstallTarget, records p.Records) (map[string]indexRow, error) {
	root := filepath.Dir(t.IndexPath)
	scan := discovery.Scan(discovery.Roots(s.locations.Home), nil)
	rows := make(map[string]indexRow)
	var errs []error
	for _, m := range indexed(records, t.Claim.Host) {
		target := t
		target.Path = filepath.Join(root, m.DirectorySlug)
		path := filepath.Join(target.Path, "SKILL.md")
		if !validIndexPath(path) {
			errs = append(errs, invalidIndexPath(path))
			continue
		}
		found := false
		for _, e := range scan.Entries {
			if e.Root == root && filepath.Base(string(e.Dir)) == m.DirectorySlug {
				row := rowFor(target, e)
				if _, err := indexRowOwner(row, target); err != nil {
					break
				}
				rows[path], found = row, true
				break
			}
		}
		if !found {
			errs = append(errs, blocked(path, "按需技能的受管入口缺失或无法核实。请先补齐安装后再修复索引。"))
		}
	}
	return rows, errors.Join(errs...)
}

// checkOwned 核对现有索引目录全部属于本宿主且可重建。损坏到无法解码的数据文件可以重写；
// 能解码但含无法归属的行时整表保留。
func (s *Projection) checkOwned(t p.InstallTarget, preserveUnknown bool) (map[string][]byte, error) {
	files := make(map[string][]byte)
	ownerFile := filepath.Join(t.IndexPath, markerName)
	if got, err := readMarker(ownerFile); err != nil || got != indexOwner(t.Claim.Host) {
		return nil, blocked(ownerFile, "无法核实该索引的宿主及归属。请保留现有内容，移走占位或恢复原标记。")
	}
	entry := filepath.Join(t.IndexPath, "SKILL.md")
	body, err := readRegular(entry)
	if err == nil {
		if mode, _ := entryMode(body); mode == "" {
			return nil, blocked(entry, "索引正文已修改。请保留修改并恢复受管正文后重新确认。")
		}
		files[entry] = body
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, mode := range []string{catalogMode, cliMode} {
		name, _ := dataFiles(mode)
		path := filepath.Join(t.IndexPath, name)
		data, err := readRegular(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files[path] = data
		disk := indexDisk{rows: make(map[string]indexRow), data: data, file: path}
		if err := decodeRows(&disk, mode); err != nil {
			if preserveUnknown {
				return nil, issueError{Path: path, Reason: issue(path, err).Reason, RawErr: string(data)}
			}
			continue
		}
		target := t
		target.IndexMode = mode
		for _, row := range disk.rows {
			if _, err := indexRowOwner(row, target); err != nil {
				if preserveUnknown {
					return nil, issueError{Path: path, Reason: "索引含无法归属的行，整表保留。请核对 " + row.Path + " 后重新修复。", RawErr: string(data)}
				}
				return nil, blocked(path, "索引含无法归属的行，整表保留。请核对该行后重新修复。")
			}
		}
	}
	link := filepath.Join(t.IndexPath, "search")
	if info, err := os.Lstat(link); err == nil && info.Mode()&os.ModeSymlink == 0 {
		return nil, blocked(link, "查询入口被普通文件占用。请移走占位后重新修复。")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return files, nil
}

func (s *Projection) syncIndex(t p.InstallTarget, records p.Records) error {
	rows, rowErr := s.wantedRows(t, records)
	return errors.Join(rowErr, s.writeIndexRows(t, rows, rowErr == nil, false))
}

// allowEmpty 仅在没有跳过项时授权撤下零行索引。preserveUnknown 用于显式索引操作。
func (s *Projection) writeIndexRows(t p.InstallTarget, rows map[string]indexRow, allowEmpty, preserveUnknown bool) error {
	exists, err := directory(t.IndexPath)
	if err != nil {
		return err
	}
	var files map[string][]byte
	if exists {
		if files, err = s.checkOwned(t, preserveUnknown); err != nil {
			return err
		}
	}
	if len(rows) == 0 {
		if !allowEmpty {
			return nil
		}
		var artifacts []string
		if exists {
			owned := t
			if mode, _ := entryMode(files[filepath.Join(t.IndexPath, "SKILL.md")]); mode != "" {
				owned.IndexMode = string(mode)
			}
			artifacts, err = s.indexWithdrawalPaths(owned)
			if err != nil {
				return err
			}
		}
		if t.RulePath != "" {
			if err := removeRule(t.RulePath, t.Guidance); err != nil {
				return err
			}
		}
		if !exists {
			return nil
		}
		return withdrawIndex(t.IndexPath, artifacts)
	}
	link := filepath.Join(t.IndexPath, "search")
	if t.IndexMode == cliMode {
		info, err := os.Stat(s.search)
		if !filepath.IsAbs(s.search) || err != nil || !searchExecutable(info, s.search) {
			return blocked(s.search, "应用内查询工具缺失或不可执行。请重新安装 KitMesh，本程序不修改其权限。")
		}
	}
	if !exists {
		if err := os.Mkdir(t.IndexPath, 0o755); err != nil {
			return err
		}
		owner, err := json.Marshal(indexOwner(t.Claim.Host))
		if err == nil {
			err = writeArtifact(artifact{path: filepath.Join(t.IndexPath, markerName), data: owner})
		}
		if err != nil {
			return err
		}
	}
	data, err := encodeRows(rows, t.IndexMode)
	if err != nil {
		return err
	}
	name, alternate := dataFiles(t.IndexMode)
	for path, after := range map[string][]byte{
		filepath.Join(t.IndexPath, "SKILL.md"): indexEntry(t.IndexMode, false),
		filepath.Join(t.IndexPath, name):       data,
	} {
		if err := putFile(path, files[path], after); err != nil {
			return err
		}
	}
	if err := removeIfExists(filepath.Join(t.IndexPath, alternate)); err != nil {
		return err
	}
	if t.IndexMode == cliMode {
		if target, err := os.Readlink(link); err != nil || target != s.search {
			if err := removeIfExists(link); err != nil {
				return err
			}
			if err := writeArtifact(artifact{path: link, link: s.search}); err != nil {
				return err
			}
		}
	} else if err := removeIfExists(link); err != nil {
		return err
	}
	if t.RulePath != "" {
		if err := updateRule(t); err != nil {
			return err
		}
	}
	return nil
}

func putFile(path string, before, after []byte) error {
	switch {
	case before == nil:
		return writeArtifact(artifact{path: path, data: after})
	case bytes.Equal(before, after):
		return nil
	}
	return extendIndex(path, before, after)
}

func removeIfExists(path string) error {
	if err := os.Remove(path); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// indexWithdrawalPaths 在目录和内容核对后筛出待撤产物。查询名必须是 CLI 模式的已知工具链接。
func (s *Projection) indexWithdrawalPaths(t p.InstallTarget) ([]string, error) {
	name, _ := dataFiles(t.IndexMode)
	entries, err := os.ReadDir(t.IndexPath)
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, e := range entries {
		path := filepath.Join(t.IndexPath, e.Name())
		switch e.Name() {
		case name, "SKILL.md", markerName:
			if e.Type().IsRegular() {
				paths = append(paths, path)
				continue
			}
		case "search":
			if link, err := os.Readlink(path); t.IndexMode == cliMode && err == nil && link == s.search {
				paths = append(paths, path)
				continue
			}
		}
		return nil, blocked(path, "索引目录还有非 KitMesh 内容，整目录保留。请移走后重新撤回。")
	}
	return paths, nil
}

func withdrawIndex(dir string, paths []string) error {
	for _, path := range paths {
		if err := removeIfExists(path); err != nil {
			return err
		}
	}
	return os.Remove(dir)
}
