package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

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

func buildFailureCopyText(d failureCardData) string {
	var lines []string
	head := strings.Join(nonEmpty(d.subject, d.statusLabel), " · ")
	if d.chips != "" {
		head += "（" + d.chips + "）"
	}
	if head != "" {
		lines = append(lines, head)
	}
	if strings.TrimSpace(d.reason) != "" {
		lines = append(lines, d.reason)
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
	covered := map[string]bool{}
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
		if strings.TrimSpace(text) == "" || covered[text] {
			return
		}
		covered[text] = true
		reasons = append(reasons, text)
	}
	for _, iss := range o.Readback.Issues {
		addPath(iss.Path)
		addReason(iss.Reason)
		addRaw(iss.RawErr)
		addStructuredIssueCovered(covered, iss.Path, iss.Reason)
		addStructuredIssueCovered(covered, iss.Path, iss.Detail())
	}
	if strings.TrimSpace(o.MigrationPath) != "" {
		addPath(o.MigrationPath)
	}
	reasons = appendUniqueErrorEntries(reasons, o.Err, covered)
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
	entries := errorEntries(err)
	if len(entries) == 0 {
		return
	}
	ctx := ui.Current()
	redFg := tone(s.Hex("#b42318"), s.Hex("#ff8078"))
	redBd := tone(s.Hex("#f0a8a3"), s.Hex("#70302d"))
	seen := map[string]bool{}
	idx := 0
	for _, msg := range entries {
		if seen[msg] {
			continue
		}
		seen[msg] = true
		text := msg
		key := fmt.Sprintf("%s:%d", keyPrefix, idx)
		idx++
		label := fmt.Sprintf("复制未列项详情 %d", idx)
		ui.Row().Style(s.Align(s.Start), s.Gap(8), s.Padding(8, 10), s.Radius(8), s.BorderWidth(1), s.BorderColor(redBd), s.Background(inset())).Children(func() {
			ui.Text(text).Role(ui.RoleAlert).Style(s.FontSize(12), s.TextColor(redFg), s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
			ui.Button("复制详情").Key(key).Label(label).Style(s.FontSize(11), s.Padding(3, 8), s.Radius(6), s.NoShrink(true)).OnClick(func() {
				ctx.WriteClipboard(text)
				ctx.Announce("已复制")
			})
		})
	}
}

func renderFailureCard(d failureCardData) {
	ctx := ui.Current()
	redFg := tone(s.Hex("#b42318"), s.Hex("#ff8078"))
	redBg := tone(s.Hex("#fff1f0"), s.Hex("#321a1a"))
	redBd := tone(s.Hex("#f0a8a3"), s.Hex("#70302d"))
	copyText := buildFailureCopyText(d)

	ui.Column().Style(card, s.Padding(10, 12), s.Gap(6), s.Radius(8), s.BorderWidth(1), s.BorderColor(redBd)).Children(func() {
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
		if strings.TrimSpace(d.reason) != "" {
			ui.Text(d.reason).Style(s.FontSize(12)).Selectable()
		}

		// 第三层：完整路径、系统原文与进度（等宽次级色块，每路径一行）
		if len(d.paths) > 0 || len(d.rawErrors) > 0 || len(d.completed) > 0 || len(d.pending) > 0 {
			ui.Column().Style(s.Padding(8, 10), s.Gap(4), s.Radius(6), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(inset())).Children(func() {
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
