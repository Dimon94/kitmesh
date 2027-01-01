package main

import (
	"slices"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/readmodel"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func entryError(kind readmodel.EntryDifference) bool {
	switch kind {
	case readmodel.EntryMissing, readmodel.BrokenSymlink, readmodel.Unreadable, readmodel.ContentMismatch:
		return true
	}
	return false
}

func entryColors(danger bool) (func() s.Color, func() s.Color, func() s.Color) {
	if danger {
		return tone(s.Hex("#b42318"), s.Hex("#ff8078")), tone(s.Hex("#fff1f0"), s.Hex("#321a1a")), tone(s.Hex("#f0a8a3"), s.Hex("#70302d"))
	}
	return tone(s.Hex("#9a5b00"), s.Hex("#f5b851")), tone(s.Hex("#fff8eb"), s.Hex("#2e2414")), tone(s.Hex("#e8c07a"), s.Hex("#6b4f1d"))
}

func entryHint(d readmodel.EntryDiscrepancy) (string, string) {
	name := d.Host.DisplayName()
	registered := name + " 登记为「" + levelNames[d.Level] + "」，但"
	switch d.Kind {
	case readmodel.OldLinkReadable:
		return "仍有旧入口", name + " 仍可通过旧链接 " + d.Path + " 读取。若不希望继续读取，请手动移走该链接后重新扫描。"
	case readmodel.SharedEntryReadable:
		if d.Level == p.Unselected {
			return "共享入口仍可读", name + " 未登记，但仍可通过共享入口 " + d.Path + " 读取。若不希望继续共享，请手动移走该入口后重新扫描。"
		}
		return "共享入口仍可读", "档位已停用，但 " + name + " 仍可通过共享入口 " + d.Path + " 读取。若需彻底停用，请手动移走该共享入口后重新扫描。"
	case readmodel.EntryMissing:
		return "入口缺失", registered + "未找到入口 " + d.Path + "。请核对目录后重新扫描，或重新切换档位以重建入口。"
	case readmodel.BrokenSymlink:
		return "链接失效", registered + "链接 " + d.Path + " 指向的目标不存在。请修复链接指向后重新扫描。"
	case readmodel.Unreadable:
		return "读不到", registered + "无法读取 " + d.Path + "。请检查目录权限和文件能否打开，再重新扫描。"
	case readmodel.ContentMismatch:
		return "内容不符", registered + "入口 " + d.Path + " 与登记原件不一致。请核对实际内容后再决定是否重新切换档位。"
	case readmodel.IndexRowMissing:
		return "索引缺行", registered + "索引 " + d.Path + " 中缺少这一行。请在技能索引中修复 " + name + " 的索引。"
	}
	return "", ""
}

func rowDiscrepancies(a *app.App, r member, hints []readmodel.EntryDiscrepancy) {
	for _, d := range hints {
		badge, text := entryHint(d)
		fg, bg, bd := entryColors(entryError(d.Kind))
		hairline()
		ui.Row().Style(line, s.Padding(6, 9, 6, 47), s.Gap(8)).Children(func() {
			symbol("triangle-alert", 13).Style(s.TextColor(fg))
			exitBadge(badge, fg, bg, bd)
			ui.Text(text).Style(s.FontSize(12), s.Grow(1), s.Basis(0), s.BreakAll(true)).Selectable()
			key := "entry-hint:" + string(r.RowID) + ":" + string(d.Host) + ":" + d.Path
			if d.Kind == readmodel.IndexRowMissing {
				pill("去修复索引", false).Key(key).OnClick(func() { a.InspectSurface(p.SurfaceScope{}) })
			} else {
				inspectResultButton(a, key, r.id, r.Dir, "", d.Host, r.Name)
			}
		})
	}
}

// 扫描按入口连续列出全部读者。结果条只列仍在的读者，同一共享路径只显示一次。
func retainedReadersSummary(links, current []readmodel.EntryDiscrepancy) string {
	var summary string
	for len(links) > 0 {
		link := links[0]
		var readers []p.Host
		for len(links) > 0 && links[0].Path == link.Path {
			if slices.Contains(current, links[0]) {
				readers = append(readers, links[0].Host)
			}
			links = links[1:]
		}
		if len(readers) == 0 {
			continue
		}
		kind := "旧链接"
		if link.Kind == readmodel.SharedEntryReadable {
			kind = "共享入口"
		}
		summary += "另外，" + hostNames(readers) + " 仍可通过" + kind + " " + link.Path + " 读取（本次未改动）。"
	}
	return summary
}
