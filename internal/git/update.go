package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/Dimon94/kitmesh/internal/eligibility"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

var ErrUpToDate = errors.New("检出已达到确认版本，无需更新")

// UpdateError 只向界面提供原因和恢复动作。调用者可用 errors.Is 检查取消和底层错误。
type UpdateError struct {
	FailureReason    p.UpdateFailure
	Reason, Recovery string
	cause            error
}

func (e *UpdateError) Error() string { return e.Reason }
func (e *UpdateError) Unwrap() error { return e.cause }

func failure(kind p.UpdateFailure, reason, recovery string, err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		msg := strings.ToLower(string(exit.Stderr))
		switch {
		case strings.Contains(msg, ".lock") && strings.Contains(msg, "file exists"):
			kind, reason, recovery = p.LockBusy, "Git 锁已被占用。", "等待其他 Git 操作结束后重新检查。"
		case kind == p.CommandFailure && strings.Contains(msg, "not possible to fast-forward"):
			kind, reason, recovery = p.FFRejected, "Git 拒绝快进。", "核对本地与上游分叉后重新检查。"
		}
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		kind, reason, recovery = p.InterruptedUnknown, "更新已中断，结果未核实。", "重新扫描并核对实际版本。"
	}
	return &UpdateError{kind, reason, recovery, err}
}

func (g *Git) inspectPlan(ctx context.Context, plan p.CheckoutPlan) (p.Facts, error) {
	c := plan.Candidate
	t := c.Target
	root := string(t.Checkout.Root)
	changed := func(err error) error {
		return failure(p.IdentityChanged, "检出目录已变化。", "重新扫描并核对目录。", err)
	}
	actual, err := filepath.EvalSymlinks(root)
	if err != nil || actual != root || t.Identity.CheckoutRoot != t.Checkout.Root {
		return p.Facts{}, changed(err)
	}
	meta := filepath.Join(root, ".git")
	info, err := os.Lstat(meta)
	if err != nil || info.Mode()&os.ModeSymlink != 0 {
		return p.Facts{}, changed(err)
	}
	if info.IsDir() {
		id, err := directoryID(meta)
		if err != nil || id != t.Identity.CommonDirID {
			return p.Facts{}, changed(err)
		}
	}
	f, err := g.Inspect(ctx, t.Checkout)
	if err != nil {
		return f, failure(p.CommandFailure, "无法读取检出状态。", "核对仓库后重新扫描。", err)
	}
	id := f.Identity
	if id.CommonDirID != t.Identity.CommonDirID || id.CheckoutRoot != t.Identity.CheckoutRoot {
		return f, changed(nil)
	}
	if id != t.Identity || f.Upstream != t.Upstream || id.NormalizedRemoteURL != string(t.Checkout.Source) {
		return f, failure(p.PreconditionChanged, "分支或上游已变化。", "重新扫描并核对来源。", nil)
	}
	if f.TrackingSHA == "" || f.TrackingSHA != c.Tip {
		return f, failure(p.TipChanged, "跟踪提交已变化。", "重新检查并确认目标版本。", nil)
	}
	// 只用本次读到的跟踪提交判定位置，不保存观察。
	a := eligibility.Evaluate(t.Checkout, f, &p.Observation{
		CheckoutRoot: id.CheckoutRoot, CommonDirID: id.CommonDirID,
		NormalizedRemoteURL: id.NormalizedRemoteURL, Branch: id.Branch, UpstreamRef: id.UpstreamRef,
		RemoteTipSHA: f.TrackingSHA, Succeeded: true,
	})
	if a.State == p.UpToDate && f.Head == c.Tip {
		return f, ErrUpToDate
	}
	if a.State != p.UpdateAvailable {
		return f, failure(p.PreconditionChanged, a.Name+"。"+a.Reason, a.Recovery, nil)
	}
	if f.Head != c.Head || f.Position.Behind != plan.Behind || len(c.Skills) == 0 {
		return f, failure(p.PreconditionChanged, "原提交、落后数或成员已变化。", "重新扫描并确认更新范围。", nil)
	}
	return f, nil
}

// FastForward 仅对确认的完整提交执行一次快进。ErrUpToDate 不授权刷新。
// 命令即使失败也返回实读状态，取消后不再启动进程。
func (g *Git) FastForward(ctx context.Context, plan p.CheckoutPlan) (p.Facts, error) {
	f, err := g.inspectPlan(ctx, plan)
	if err != nil {
		return f, err
	}
	c := plan.Candidate
	fetchErr := g.Fetch(ctx, c.Target)
	if ctx.Err() != nil {
		return p.Facts{InspectionError: ctx.Err()}, failure(p.InterruptedUnknown, "", "", ctx.Err())
	}
	f, err = g.inspectPlan(ctx, plan)
	if fetchErr != nil {
		return f, failure(p.FetchFailure, "无法取回指定上游。", "核对上游和访问权限后重新检查。", fetchErr)
	}
	if err != nil {
		return f, err
	}
	if err := g.CheckMembers(ctx, c); err != nil {
		return f, err
	}
	r := repository{dir: string(c.Target.Checkout.Root)}
	_, mergeErr := r.run(ctx, local, "merge", "--ff-only", c.Tip)
	if ctx.Err() != nil {
		return p.Facts{InspectionError: ctx.Err()}, failure(p.InterruptedUnknown, "", "", ctx.Err())
	}
	after, check := g.inspectPlan(ctx, plan)
	if mergeErr != nil {
		return after, failure(p.CommandFailure, "执行快进失败。", "核对当前提交和工作树后重新检查。", mergeErr)
	}
	if !errors.Is(check, ErrUpToDate) {
		return after, failure(p.UpdateVerificationFailed, "快进后未能核实目标版本和检出状态。", "重新扫描并核对实际提交和本地改动。", check)
	}
	return after, nil
}

// CheckMembers 在核对与快进写点都按精确目标提交检查全部已知成员。
func (g *Git) CheckMembers(ctx context.Context, c p.Candidate) error {
	r := repository{dir: string(c.Target.Checkout.Root)}
	entries, err := r.run(ctx, local, "ls-tree", "-rz", c.Tip)
	if err != nil {
		return failure(p.CommandFailure, "无法读取目标成员。", "核对目标提交后重新检查。", err)
	}
	files := make(map[string]bool)
	for entry := range strings.SplitSeq(entries, "\x00") {
		meta, file, _ := strings.Cut(entry, "\t")
		if path.Base(file) == "SKILL.md" && (strings.HasPrefix(meta, "100644 blob ") || strings.HasPrefix(meta, "100755 blob ")) {
			files[file] = true
		}
	}
	for _, skill := range c.Skills {
		file := path.Join(skill.RelativeDir, "SKILL.md")
		if skill.Source != c.Target.Checkout.Source || !files[file] {
			return failure(p.PreconditionChanged, fmt.Sprintf("目标缺少成员 %s。", file), "保留当前检出，核对上游成员。", nil)
		}
	}
	return nil
}
