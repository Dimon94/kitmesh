package projection

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
)

var _ p.VerifyIndexQuery = (*Projection)(nil).VerifyIndexQuery

const (
	indexQueryTimeout  = 2 * time.Second
	indexQueryWait     = 250 * time.Millisecond
	indexQueryStdout   = 1 << 20
	indexQueryStderr   = 1024
	repairIndexQuery   = "请修复该宿主的索引后重新核对。"
	retryIndexQuery    = "请重新核对该宿主的索引。"
	reinstallIndexTool = "请重新安装 KitMesh 后重新核对。"
)

var errIndexQueryOutputLimit = errors.New("查询输出超过上限")

// VerifyIndexQuery 只供用户确认且索引写入完成后显式调用。健康检查只核对盘面。
func (s *Projection) VerifyIndexQuery(ctx context.Context, host p.Host) p.IndexQueryResult {
	t, err := s.indexTarget(host, p.CLIIndex)
	if err != nil {
		return indexQueryResult(p.Unchecked, s.locations.Home, err.Error(), "请选择受支持的宿主。")
	}
	if err := ctx.Err(); err != nil {
		return interruptedIndexQuery(t.IndexPath, err)
	}
	records, err := registry.New(s.locations).Load()
	if err != nil {
		var load *registry.LoadError
		path := s.locations.ConfigDir
		if errors.As(err, &load) {
			path = load.Path
		}
		reason, raw := registry.ErrorDetails(err)
		return p.IndexQueryResult{Outcome: p.Unchecked, Issue: p.Issue{Path: path, Reason: reason, RawErr: raw}, Next: "请恢复登记并重新读取后再核对。"}
	}
	if len(indexed(records, host)) == 0 {
		exists, err := directory(t.IndexPath)
		switch {
		case err != nil:
			return indexQueryResult(p.Unchecked, t.IndexPath, "无法确认零条按需技能的索引已撤下。"+err.Error(), repairIndexQuery)
		case exists:
			return indexQueryResult(p.Unchecked, t.IndexPath, "零条按需技能仍有索引残留。", repairIndexQuery)
		default:
			return indexQueryResult(p.NotApplicable, t.IndexPath, "零条按需技能，索引已撤下。", "添加按需技能后可重新核对。")
		}
	}
	if records.IndexModes[host] != cliMode {
		return indexQueryResult(p.NotApplicable, t.IndexPath, "当前登记选择静态索引。", "如需验证查询，请先确认切换到 CLI 索引。")
	}

	disk, err := readIndexFiles(t)
	if err != nil {
		return p.IndexQueryResult{Outcome: p.Unchecked, Issue: issue(t.IndexPath, err), Next: repairIndexQuery}
	}
	if !disk.exists {
		return indexQueryResult(p.Unchecked, t.IndexPath, "已登记按需技能，但索引目录缺失。", repairIndexQuery)
	}
	if len(disk.gaps) != 0 {
		return indexQueryResult(p.Unchecked, disk.gaps[0].path, "索引产物缺失。", repairIndexQuery)
	}
	if len(disk.rows) == 0 {
		return indexQueryResult(p.Unchecked, disk.file, "CLI 索引缺少可查询的行。", repairIndexQuery)
	}
	link := filepath.Join(t.IndexPath, "search")
	if !filepath.IsAbs(s.search) {
		return indexQueryResult(p.Unchecked, link, "无法定位应用内查询工具。", reinstallIndexTool)
	}
	info, err := os.Lstat(s.search)
	if err != nil {
		result := indexQueryResult(p.Unchecked, s.search, "无法读取应用内查询工具。", reinstallIndexTool)
		result.Issue.RawErr = err.Error()
		return result
	}
	if !searchExecutable(info, s.search) {
		return indexQueryResult(p.Unchecked, s.search, "应用内查询工具不可执行或不是普通文件。", reinstallIndexTool)
	}
	missing, err := (artifact{path: link, link: s.search}).missing()
	if err != nil {
		return p.IndexQueryResult{Outcome: p.Unchecked, Issue: issue(link, err), Next: repairIndexQuery}
	}
	if missing {
		return indexQueryResult(p.Unchecked, link, "索引缺少查询链接。", repairIndexQuery)
	}
	var probe indexRow
	for _, path := range slices.Sorted(maps.Keys(disk.rows)) {
		row := disk.rows[path]
		m, err := indexRowMarker(row, t)
		if err == nil {
			err = verifyRecordedRow(row.Path, m, records)
		}
		if err != nil {
			return p.IndexQueryResult{Outcome: p.Unchecked, Issue: issue(row.Path, err), Next: repairIndexQuery}
		}
		// 查询裁掉边缘空白及零宽空格，再做大小写折叠。折叠不会删掉这些字符。
		// 排除会被裁剪或不能传入进程的名称后，最小路径在完全匹配组排第一。
		if probe.Path == "" && row.Name != "" && !strings.ContainsRune(row.Name, 0) &&
			row.Name == strings.TrimFunc(row.Name, indexQuerySpace) {
			probe = row
		}
	}
	if probe.Path == "" {
		return indexQueryResult(p.Unchecked, disk.file, "本次无法自动核对：没有可构造完全匹配查询词的名称。", "请在索引目录用查询工具手动查询。")
	}

	dirID, err := discovery.DirectoryID(t.IndexPath)
	if err != nil {
		return indexQueryResult(p.Unchecked, t.IndexPath, err.Error(), retryIndexQuery)
	}
	out, result := s.runIndexQuery(ctx, t.IndexPath, probe.Name)
	if result.Outcome != p.Verified {
		return result
	}
	body, framed := strings.CutSuffix(out, "\n")
	paths := strings.Split(body, "\n")
	if !framed || paths[0] != probe.Path {
		return indexQueryResult(p.IndexQueryMismatch, probe.Path, "查询首行与预期路径不符。", repairIndexQuery)
	}
	if len(paths) > 5 {
		return indexQueryResult(p.IndexQueryMismatch, t.IndexPath, "查询返回超过五条路径。", reinstallIndexTool)
	}
	seen := make(map[string]bool, len(paths))
	for _, path := range paths {
		row, indexed := disk.rows[path]
		if !indexed {
			return indexQueryResult(p.IndexQueryMismatch, t.IndexPath, "查询返回索引外的路径。", repairIndexQuery)
		}
		if seen[path] {
			return indexQueryResult(p.IndexQueryMismatch, path, "查询返回重复路径。", reinstallIndexTool)
		}
		seen[path] = true
		err := verifyIndexQueryHit(ctx, row, t, records)
		if ctx.Err() != nil {
			return interruptedIndexQuery(t.IndexPath, ctx.Err())
		}
		if err != nil {
			return p.IndexQueryResult{Outcome: p.IndexQueryMismatch, Issue: issue(path, err), Next: "请恢复原件或受管入口后重新核对。"}
		}
	}
	err = s.recheckIndexQuery(t, disk, dirID)
	if ctx.Err() != nil {
		return interruptedIndexQuery(t.IndexPath, ctx.Err())
	}
	if err != nil {
		problem := issue(t.IndexPath, err)
		next := retryIndexQuery
		if problem.Path == link {
			next = repairIndexQuery
		}
		return p.IndexQueryResult{Outcome: p.IndexQueryMismatch, Issue: problem, Next: next}
	}
	return p.IndexQueryResult{Outcome: p.Verified}
}

func (s *Projection) recheckIndexQuery(t p.InstallTarget, before indexDisk, dirID p.FileID) error {
	after, err := s.readIndex(t)
	switch {
	case err != nil:
		return err
	case !after.exists:
		return blocked(t.IndexPath, "查询后索引目录缺失。")
	case len(after.gaps) != 0:
		return blocked(after.gaps[0].path, "查询后索引产物缺失。")
	case !bytes.Equal(before.ownerData, after.ownerData):
		return blocked(filepath.Join(t.IndexPath, markerName), "查询后索引归属标记已变化。")
	case !bytes.Equal(before.data, after.data):
		return blocked(after.file, "查询后索引数据已变化。")
	}
	afterID, err := discovery.DirectoryID(t.IndexPath)
	if err != nil || afterID != dirID {
		return blocked(t.IndexPath, "查询后无法核实索引仍在原目录。")
	}
	return nil
}

func indexQuerySpace(r rune) bool { return unicode.IsSpace(r) || r == '\u200b' }

func verifyIndexQueryHit(ctx context.Context, row indexRow, t p.InstallTarget, records p.Records) error {
	path := row.Path
	owner, err := indexRowMarker(row, t)
	if err == nil {
		err = verifyRecordedRow(path, owner, records)
	}
	if err != nil {
		return blocked(filepath.Join(filepath.Dir(path), markerName), "无法核实查询命中技能的归属标记与按需登记一致。")
	}
	m, _ := managed(records, p.SkillID{Source: owner.Source, RelativeDir: *owner.Relative})
	o, ok := originalIn(records, m)
	if !ok {
		return blocked(path, "查询命中的正文缺少登记原件。")
	}
	scan := discovery.ScanContext(ctx, nil, []p.Original{o})
	if scan.Outcome != p.Complete {
		return issueError(scan.Issues[0])
	}
	entry := scan.Entries[0]
	doc, err := discovery.ReadScannedText(entry.Dir, entry.DirectoryID, "SKILL.md")
	if err != nil {
		return err
	}
	want, err := render(doc.Text, entry.Description, p.Indexed)
	if err != nil {
		return blocked(doc.Path, err.Error())
	}
	actual, err := readRegular(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(actual, want) || (owner.BodyHash != "" && owner.BodyHash != bodyHash(actual)) {
		return blocked(path, "查询命中的正文与登记原件生成的受管正文不符。")
	}
	return nil
}

func (s *Projection) runIndexQuery(ctx context.Context, dir, keyword string) (string, p.IndexQueryResult) {
	timed, stop := context.WithTimeout(ctx, indexQueryTimeout)
	defer stop()
	run, cancel := context.WithCancelCause(timed)
	defer cancel(nil)
	stdout := indexQueryCapture{limit: indexQueryStdout, cancel: cancel}
	stderr := indexQueryCapture{limit: indexQueryStderr, cancel: cancel}
	// 只启动应用提供的绝对路径。索引中的 search 链接只用来核对宿主入口。
	cmd := exec.CommandContext(run, s.search, keyword)
	cmd.Dir, cmd.Env = dir, []string{}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// 进程退出后，有界等待管道关闭。
	cmd.WaitDelay = indexQueryWait
	err := cmd.Run()
	switch {
	case errors.Is(context.Cause(run), errIndexQueryOutputLimit):
		return "", indexQueryResult(p.IndexQueryMismatch, dir, "查询输出超过上限。", reinstallIndexTool)
	case timed.Err() != nil:
		return "", interruptedIndexQuery(dir, timed.Err())
	}
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		result := indexQueryResult(p.IndexQueryExit, dir, "查询程序非零退出。", repairIndexQuery)
		result.Issue.RawErr = stderr.buffer.String()
		result.ExitCode = exit.ExitCode()
		return "", result
	case errors.Is(err, exec.ErrWaitDelay):
		return "", indexQueryResult(p.IndexQueryMismatch, dir, "查询进程退出后，输出管道未关闭。", reinstallIndexTool)
	case err != nil:
		result := indexQueryResult(p.Unchecked, s.search, "无法启动查询程序。", reinstallIndexTool)
		result.Issue.RawErr = err.Error()
		return "", result
	default:
		return stdout.buffer.String(), p.IndexQueryResult{Outcome: p.Verified}
	}
}

type indexQueryCapture struct {
	buffer bytes.Buffer
	limit  int
	cancel context.CancelCauseFunc
}

func (c *indexQueryCapture) Write(data []byte) (int, error) {
	room := c.limit - c.buffer.Len()
	if len(data) > room {
		c.cancel(errIndexQueryOutputLimit)
		return 0, errIndexQueryOutputLimit
	}
	return c.buffer.Write(data)
}

func interruptedIndexQuery(path string, err error) p.IndexQueryResult {
	if errors.Is(err, context.DeadlineExceeded) {
		return indexQueryResult(p.IndexQueryTimeout, path, "查询超时。", retryIndexQuery)
	}
	return indexQueryResult(p.IndexQueryCanceled, path, "查询已取消。", retryIndexQuery)
}

func indexQueryResult(outcome p.Verification, path, reason, next string) p.IndexQueryResult {
	return p.IndexQueryResult{Outcome: outcome, Issue: p.Issue{Path: path, Reason: reason}, Next: next}
}
