package main

import (
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type indexCut struct {
	host  p.Host
	table string
	rows  []string
	// deleted 非空表示整份索引随本批退场。
	deleted []string
}

// indexCuts 按索引表汇总整批冻结计划。退场标记只落在同宿主末位目标上，不能逐目标判断索引去留。
func indexCuts(targets []p.InstallTarget) []indexCut {
	var cuts []indexCut
	for _, t := range targets {
		if classifyTargetConflict(t) == targetBlockedBeforeCommit {
			continue
		}
		var tables, deleted []string
		switch {
		case t.Claim.Level == p.Disabled:
			tables = t.Work.IndexFiles
		case t.Work.IndexExit != nil && len(t.Work.IndexFiles) > 0:
			tables = []string{indexFile(t)}
			if t.Work.IndexExit.Retire {
				deleted = t.Work.IndexFiles
			}
		}
		for _, table := range tables {
			i := slices.IndexFunc(cuts, func(c indexCut) bool { return c.table == table })
			if i < 0 {
				i = len(cuts)
				cuts = append(cuts, indexCut{host: t.Claim.Host, table: table})
			}
			cuts[i].rows = append(cuts[i].rows, filepath.Join(t.Path, "SKILL.md"))
			cuts[i].deleted = append(cuts[i].deleted, deleted...)
		}
	}
	return cuts
}

func renderIndexCuts(targets []p.InstallTarget) {
	for _, c := range indexCuts(targets) {
		ui.Text("撤下按需索引行 · " + hostNames([]p.Host{c.host})).Style(s.FontWeight(s.Semibold))
		readable("索引表　" + c.table)
		for _, row := range c.rows {
			readable("待撤下索引行　" + row)
		}
		if len(c.deleted) == 0 {
			ui.Text("索引表保留，只撤下以上技能行。").Style(muted)
			continue
		}
		ui.Text("没有其他技能再使用这份索引，以下索引文件将一并删除。")
		for _, path := range c.deleted {
			readable("待删除索引文件　" + path)
		}
	}
}

func renderEntryFiles(t p.InstallTarget) {
	for _, path := range t.Work.EntryFiles {
		label := "待写入入口或资源　"
		if t.Claim.Level == p.Disabled {
			label = "待撤下入口或资源　"
		} else if slices.Contains(t.Work.RemoveEntryFiles, path) {
			label = "待删除入口或资源　"
		}
		readable(label + path)
	}
}
