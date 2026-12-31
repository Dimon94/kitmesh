package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type structuredFailure struct {
	subject string
	status  string
	path    string
	reason  string
	rawErr  string
}

type failureKey struct {
	path   string
	reason string
	rawErr string
}

func unlistedFailures(err error) []structuredFailure {
	if err == nil {
		return nil
	}
	var out []structuredFailure
	seen := map[failureKey]bool{}
	var walk func(error)
	walk = func(e error) {
		if e == nil {
			return
		}
		if multi, ok := e.(interface{ Unwrap() []error }); ok {
			for _, sub := range multi.Unwrap() {
				walk(sub)
			}
			return
		}
		var path string
		var loadErr *registry.LoadError
		if errors.As(e, &loadErr) {
			path = loadErr.Path
		} else {
			var pathErr *os.PathError
			if errors.As(e, &pathErr) {
				path = pathErr.Path
			}
		}
		reason, raw := registry.ErrorDetails(e)
		if strings.TrimSpace(reason) == "" && strings.TrimSpace(raw) == "" {
			return
		}
		k := failureKey{path: path, reason: reason, rawErr: raw}
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, structuredFailure{path: path, reason: reason, rawErr: raw})
	}
	walk(err)
	return out
}

func extraOutcomeErrors(o app.ExposureTargetOutcome) []structuredFailure {
	if o.Err == nil {
		return nil
	}
	if len(o.Readback.Issues) == 0 {
		return unlistedFailures(o.Err)
	}
	coveredKeys := map[failureKey]bool{}
	coveredText := map[string]bool{}
	for _, iss := range o.Readback.Issues {
		coveredKeys[failureKey{path: iss.Path, reason: iss.Reason, rawErr: iss.RawErr}] = true
		if iss.Reason != "" {
			coveredText[iss.Reason] = true
		}
		if d := iss.Detail(); d != "" {
			coveredText[d] = true
			if iss.Path != "" {
				coveredText[iss.Path+"："+d] = true
				coveredText[iss.Path+"　"+d] = true
			}
		}
	}
	var out []structuredFailure
	seen := map[failureKey]bool{}
	var walk func(error)
	walk = func(e error) {
		if e == nil {
			return
		}
		if multi, ok := e.(interface{ Unwrap() []error }); ok {
			for _, sub := range multi.Unwrap() {
				walk(sub)
			}
			return
		}
		var commitErr *registry.CommitError
		var loadErr *registry.LoadError
		if errors.As(e, &commitErr) || errors.As(e, &loadErr) {
			return
		}
		for _, f := range unlistedFailures(e) {
			k := failureKey{path: f.path, reason: f.reason, rawErr: f.rawErr}
			if seen[k] || coveredKeys[k] || (f.rawErr == "" && coveredText[f.reason]) {
				continue
			}
			seen[k] = true
			out = append(out, f)
		}
	}
	walk(o.Err)
	return out
}

func formatStructuredFailureCopy(f structuredFailure) string {
	var lines []string
	if strings.TrimSpace(f.reason) != "" {
		lines = append(lines, f.reason)
	}
	if strings.TrimSpace(f.path) != "" && !strings.Contains(f.reason, f.path) {
		lines = append(lines, "路径："+f.path)
	}
	if strings.TrimSpace(f.rawErr) != "" {
		lines = append(lines, "原文："+f.rawErr)
	}
	return strings.Join(lines, "\n")
}

type failureCardData struct {
	statusLabel string
	subject     string
	chips       string
	reason      string
	paths       []string
	rawErrors   []string
	completed   []string
	pending     []string
	copyKey     string
	inspect     func()
}

func isPathBoundaryBefore(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("：:（(「\"'，,。；;", r)
}

func isPathBoundaryAfter(r rune) bool {
	return unicode.IsSpace(r) || strings.ContainsRune("：:）)」\"'，,。；;！!？?", r)
}

func removeStandalonePath(text, path string) string {
	var b strings.Builder
	i := 0
	for i < len(text) {
		rel := strings.Index(text[i:], path)
		if rel < 0 {
			b.WriteString(text[i:])
			break
		}
		start := i + rel
		end := start + len(path)
		beforeOK := start == 0
		var prevRune rune
		var prevSize int
		if !beforeOK {
			prevRune, prevSize = utf8.DecodeLastRuneInString(text[:start])
			beforeOK = isPathBoundaryBefore(prevRune)
		}
		afterOK := end == len(text)
		var nextRune rune
		var nextSize int
		if !afterOK {
			nextRune, nextSize = utf8.DecodeRuneInString(text[end:])
			afterOK = isPathBoundaryAfter(nextRune)
		}
		if !beforeOK || !afterOK {
			b.WriteString(text[i : start+1])
			i = start + 1
			continue
		}
		prefixEnd := start
		if !beforeOK {
			prefixEnd = start
		} else if start > i && prevRune == ' ' {
			prefixEnd = start - prevSize
		}
		b.WriteString(text[i:prefixEnd])
		advance := end
		switch {
		case end < len(text) && nextRune == ' ' && start > 0 && prevRune == ' ':
			advance = end + nextSize
		case end < len(text) && (nextRune == '：' || nextRune == ':'):
			advance = end + nextSize
			if advance < len(text) && text[advance] == ' ' {
				advance++
			}
		case end < len(text) && nextRune == ' ' && prefixEnd == 0:
			advance = end + nextSize
		}
		i = advance
	}
	return b.String()
}

func dedupFailureReason(reason string, paths []string) string {
	out := strings.TrimSpace(reason)
	if out == "" || len(paths) == 0 {
		return out
	}
	for _, raw := range paths {
		path := strings.TrimSpace(raw)
		if path == "" || !strings.Contains(out, path) {
			continue
		}
		out = removeStandalonePath(out, path)
	}
	for strings.Contains(out, "  ") {
		out = strings.ReplaceAll(out, "  ", " ")
	}
	return strings.TrimSpace(out)
}

func buildFailureCopyText(d failureCardData) string {
	var lines []string
	head := strings.Join(nonEmpty(d.subject, d.statusLabel), " · ")
	if d.chips != "" {
		head += "（" + d.chips + "）"
	}
	if head != "" {
		lines = append(lines, head)
	}
	if reason := dedupFailureReason(d.reason, d.paths); reason != "" {
		lines = append(lines, reason)
	}
	for _, path := range d.paths {
		if strings.TrimSpace(path) != "" {
			lines = append(lines, "路径："+path)
		}
	}
	for _, raw := range d.rawErrors {
		if strings.TrimSpace(raw) != "" {
			lines = append(lines, "原文："+raw)
		}
	}
	for _, done := range d.completed {
		if strings.TrimSpace(done) != "" {
			lines = append(lines, "已完成："+done)
		}
	}
	for _, pend := range d.pending {
		if strings.TrimSpace(pend) != "" {
			lines = append(lines, "未执行："+pend)
		}
	}
	return strings.Join(lines, "\n")
}

func failureCardFromOutcome(o app.ExposureTargetOutcome, copyKey string, inspect func()) failureCardData {
	registryUnknown := o.Readback.RegistryUnknown
	claimSaved := !registryUnknown && o.Level != p.Disabled && o.ClaimSaved && o.Err != nil
	hostReadUnconfirmed := claimSaved
	for _, iss := range o.Readback.Issues {
		if iss.HostReadUnconfirmed {
			hostReadUnconfirmed = true
			break
		}
	}

	statusLabel := "未完成"
	var chipParts []string
	switch {
	case registryUnknown:
		statusLabel = "登记状态未知"
		chipParts = append(chipParts, "登记状态：未知（请重新读取后核对）")
		if hostReadUnconfirmed {
			chipParts = append(chipParts, "宿主实际读取：未确认")
		}
	case claimSaved:
		statusLabel = "已登记、未生效"
		chipParts = append(chipParts,
			"登记："+levelNames[o.Level],
			"宿主实际读取：未确认",
			"入口 "+verificationText(o.Readback.Entry),
			"索引 "+verificationText(o.Readback.Index),
			"规则 "+verificationText(o.Readback.Rule),
		)
	default:
		if hostReadUnconfirmed {
			chipParts = append(chipParts, "宿主实际读取：未确认")
		}
	}
	chips := strings.Join(chipParts, " · ")

	var paths, rawErrors, reasons []string
	seenIssue := map[failureKey]bool{}
	addPath := func(path string) {
		if strings.TrimSpace(path) == "" || slices.Contains(paths, path) {
			return
		}
		paths = append(paths, path)
	}
	addRaw := func(raw string) {
		if strings.TrimSpace(raw) == "" || slices.Contains(rawErrors, raw) {
			return
		}
		rawErrors = append(rawErrors, raw)
	}
	addReason := func(text string) {
		if strings.TrimSpace(text) == "" || slices.Contains(reasons, text) {
			return
		}
		reasons = append(reasons, text)
	}
	for _, iss := range o.Readback.Issues {
		k := failureKey{path: iss.Path, reason: iss.Reason, rawErr: iss.RawErr}
		if seenIssue[k] {
			continue
		}
		seenIssue[k] = true
		addPath(iss.Path)
		addReason(iss.Reason)
		addRaw(iss.RawErr)
	}
	if strings.TrimSpace(o.MigrationPath) != "" {
		addPath(o.MigrationPath)
	}
	for _, f := range extraOutcomeErrors(o) {
		addPath(f.path)
		addReason(f.reason)
		addRaw(f.rawErr)
	}
	if len(paths) == 0 {
		if o.Readback.Entry == p.VerificationFailed && o.Target.Path != "" {
			addPath(o.Target.Path)
		}
		if o.Readback.Index == p.VerificationFailed && o.Target.IndexPath != "" {
			addPath(o.Target.IndexPath)
		}
		if o.Readback.Rule == p.VerificationFailed && o.Target.RulePath != "" {
			addPath(o.Target.RulePath)
		}
		if o.Readback.RegistryUnknown {
			addPath(o.RegistryPath)
			addPath(string(o.Dir))
		}
	}
	return failureCardData{
		statusLabel: statusLabel,
		subject:     o.Name + " · " + hostNames([]p.Host{o.Host}),
		chips:       chips,
		reason:      joinDetailSections(reasons...),
		paths:       paths,
		rawErrors:   rawErrors,
		completed:   uniqueNonEmpty(o.Readback.EntryCompleted),
		pending:     uniqueNonEmpty(o.Readback.EntryPending),
		copyKey:     copyKey,
		inspect:     inspect,
	}
}

func failureCardFromExitItem(item app.ExitItem, copyKey string, inspect func()) failureCardData {
	var paths, rawErrors []string
	if strings.TrimSpace(item.FailedPath) != "" {
		if strings.TrimSpace(item.Path) != "" && item.FailedPath != item.Path && !strings.HasPrefix(item.FailedPath, item.Path+string(os.PathSeparator)) {
			paths = append(paths, item.Path)
		}
		paths = append(paths, item.FailedPath)
	} else if strings.TrimSpace(item.Path) != "" {
		paths = append(paths, item.Path)
	}
	if strings.TrimSpace(item.RawErr) != "" {
		rawErrors = append(rawErrors, item.RawErr)
	}
	return failureCardData{
		statusLabel: "失败",
		subject:     exitItemTitle(item),
		reason:      item.Reason,
		paths:       paths,
		rawErrors:   rawErrors,
		copyKey:     copyKey,
		inspect:     inspect,
	}
}

func renderUnlistedErrors(err error, keyPrefix string) {
	items := unlistedFailures(err)
	if len(items) == 0 {
		return
	}
	ctx := ui.Current()
	redFg := tone(s.Hex("#b42318"), s.Hex("#ff8078"))
	redBd := tone(s.Hex("#f0a8a3"), s.Hex("#70302d"))
	for i, item := range items {
		f := item
		key := fmt.Sprintf("%s:%d", keyPrefix, i)
		label := fmt.Sprintf("复制未列项详情 %d", i+1)
		copyText := formatStructuredFailureCopy(f)
		ui.Column().Style(s.Gap(4), s.Padding(8, 10), s.Radius(8), s.BorderWidth(1), s.BorderColor(redBd), s.Background(inset())).Children(func() {
			ui.Row().Style(s.Align(s.Start), s.Gap(8)).Children(func() {
				ui.Text(f.reason).Role(ui.RoleAlert).Style(s.FontSize(12), s.TextColor(redFg), s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
				ui.Button("复制详情").Key(key).Label(label).Style(s.FontSize(11), s.Padding(3, 8), s.Radius(6), s.NoShrink(true)).OnClick(func() {
					ctx.WriteClipboard(copyText)
					ctx.Announce("已复制")
				})
			})
			if strings.TrimSpace(f.path) != "" && !strings.Contains(f.reason, f.path) {
				ui.Row().Style(s.Align(s.Start), s.Gap(8)).Children(func() {
					ui.Text("路径").Style(muted, s.FontSize(11), s.Width(38), s.NoShrink(true))
					ui.Text(f.path).Style(s.FontSize(11), s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
				})
			}
			if strings.TrimSpace(f.rawErr) != "" {
				ui.Row().Style(s.Align(s.Start), s.Gap(8)).Children(func() {
					ui.Text("原文").Style(muted, s.FontSize(11), s.Width(38), s.NoShrink(true))
					ui.Text(f.rawErr).Style(muted, s.FontSize(11), s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
				})
			}
		})
	}
}

func renderFailureCard(d failureCardData) {
	ctx := ui.Current()
	redFg := tone(s.Hex("#b42318"), s.Hex("#ff8078"))
	redBg := tone(s.Hex("#fff1f0"), s.Hex("#321a1a"))
	redBd := tone(s.Hex("#f0a8a3"), s.Hex("#70302d"))
	copyText := buildFailureCopyText(d)

	ui.Column().Style(card, s.Padding(8, 10), s.Gap(4), s.Radius(8), s.BorderWidth(1), s.BorderColor(redBd)).Children(func() {
		// 第一层：状态徽标 + 对象 + 关键状态（左侧自适应）+ 复制详情/使用位置（右侧不挤压）
		ui.Row().Style(s.Align(s.Start), s.Gap(8)).Children(func() {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
				ui.Row().Style(line, s.Wrap(true), s.Gap(8)).Children(func() {
					exitBadge(d.statusLabel, redFg, redBg, redBd)
					if d.subject != "" {
						ui.Text(d.subject).Role(ui.RoleAlert).Style(s.FontSize(13), s.FontWeight(s.Semibold))
					}
					if d.chips != "" {
						ui.Text(d.chips).Style(s.FontSize(11), muted)
					}
				})
			})
			ui.Row().Style(line, s.Gap(6), s.NoShrink(true)).Children(func() {
				if copyText != "" {
					btn := ui.Button("复制详情").Style(s.Radius(6)).OnClick(func() {
						ctx.WriteClipboard(copyText)
						ctx.Announce("已复制")
					})
					if d.copyKey != "" {
						btn.Key(d.copyKey)
					}
				}
				if d.inspect != nil {
					d.inspect()
				}
			})
		})

		// 第二层：原因与下一步（常规正文色，非整段红字）
		if reason := dedupFailureReason(d.reason, d.paths); reason != "" {
			ui.Text(reason).Style(s.FontSize(12)).Selectable()
		}

		// 第三层：完整路径、系统原文与进度（等宽次级色块，每路径一行）
		if len(d.paths) > 0 || len(d.rawErrors) > 0 || len(d.completed) > 0 || len(d.pending) > 0 {
			ui.Column().Style(s.Padding(6, 8), s.Gap(2), s.Radius(6), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(inset())).Children(func() {
				renderMonoField := func(label string, values []string) {
					if len(values) == 0 {
						return
					}
					ui.Row().Style(s.Align(s.Start), s.Gap(8)).Children(func() {
						ui.Text(label).Style(s.FontSize(11), s.FontWeight(s.Semibold), muted, s.Width(44), s.NoShrink(true))
						ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(2)).Children(func() {
							for _, val := range values {
								ui.Text(val).Style(s.FontSize(11), muted, s.BreakAll(true)).Selectable()
							}
						})
					})
				}
				renderMonoField("路径", d.paths)
				renderMonoField("原文", d.rawErrors)
				renderMonoField("已完成", d.completed)
				renderMonoField("未执行", d.pending)
			})
		}
	})
}
