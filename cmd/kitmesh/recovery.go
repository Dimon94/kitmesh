package main

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func recoveryView(a *app.App) {
	ui.ScrollView().Style(s.Grow(1), s.Padding(3, 3, 20)).Children(func() {
		ui.Column().Style(card, s.Padding(20), s.Gap(14)).Children(func() {
			ui.Dynamic(func() {
				m := a.Model()
				var e *registry.LoadError
				if !errors.As(m.Blocked, &e) {
					ui.Text("登记保存结果需要核对").Role(ui.RoleAlert).Style(s.FontWeight(s.Bold))
					readable(m.Blocked.Error())
					ui.Text("本次没有写入宿主。处理后请重新读取登记，再选择要安装的技能。")
					ui.PrimaryButton("重新读取登记").Key("recover-install").OnClick(a.Rescan)
					return
				}
				if m.ConfirmReset {
					resetDisclosure(a, e.Path)
					return
				}
				ui.Text("无法读取登记").Role(ui.RoleAlert).Style(s.FontSize(21), s.FontWeight(s.Bold))
				blockedShownInUnlisted := false
				if m.ExposureReport != nil && m.ExposureReport.UnlistedErr != nil {
					unlisted := unlistedFailures(m.ExposureReport.UnlistedErr)
					blockedItems := unlistedFailures(m.Blocked)
					if len(blockedItems) > 0 {
						blockedShownInUnlisted = true
						for _, b := range blockedItems {
							if !slices.Contains(unlisted, b) {
								blockedShownInUnlisted = false
								break
							}
						}
					}
				}
				if !blockedShownInUnlisted {
					readable(m.Blocked.Error())
				}
				ui.Text("项目范围、个人原件、来源映射、上次检查和接管设置暂时不可用。技能文件和宿主设置仍留在原处。")
				if m.ResetError != nil {
					ui.Text("重置未完成").Role(ui.RoleAlert).Style(s.FontWeight(s.Bold))
					if m.Preserved != "" && errors.Is(m.ResetError, fs.ErrPermission) {
						ui.Text("没有权限替换登记文件。请检查文件锁定状态和目录权限。")
					} else {
						readable(m.ResetError.Error())
					}
					if m.Preserved != "" {
						ui.Text("原文件保留在")
						readable(m.Preserved)
						ui.Text("未能确认写入空登记。请检查目录权限和磁盘空间，核对以下位置后重新扫描。")
						readable(e.Path)
					}
				}
				if rep := m.ExposureReport; rep != nil && rep.UnlistedErr != nil {
					ui.Text("本次操作失败详情").Style(s.FontSize(13), s.FontWeight(s.Semibold))
					renderUnlistedErrors(rep.UnlistedErr, "copy-recovery-unlisted")
				}
				ui.Row().Style(line, s.Wrap(true), s.Justify(s.End)).Children(func() {
					ui.Button("退出自行修复").Key("quit-recovery").OnClick(mygo.App.Quit)
					if m.CanReset() {
						ui.Button("重置为空登记…").Key("reset").OnClick(a.RequestReset)
					}
					ui.PrimaryButton("修复后重新扫描").Key("recover").OnClick(a.Rescan)
				})
			})
		})
	})
}

func resetDisclosure(a *app.App, path string) {
	ui.Text("确认重置为空登记？").Style(s.FontSize(20), s.FontWeight(s.Bold))
	ui.Text("原文件会先保留在同一目录。重置后会显示保留位置。")
	readable(path)
	ui.Text("需要手工重建").Style(s.FontWeight(s.Semibold))
	ui.Text("手动添加的项目根、原件登记、来源映射、接管登记和宿主可见性设置都会清空。索引偏好也需要重新选择。")
	ui.Text("可以重新检查").Style(s.FontWeight(s.Semibold))
	ui.Text("每个检出目录的上次检查结果都会清空。可以重新检查更新。")
	ui.Text("仍会保留").Style(s.FontWeight(s.Semibold))
	ui.Text("技能原件和安装、宿主配置、索引文件、Git 工作树、操作记录、接管进度和备份。")
	ui.Row().Style(line, s.Justify(s.End)).Children(func() {
		ui.Button("取消").Key("cancel-reset").AutoFocus().OnClick(func() { a.ResetRegistry(false) })
		ui.PrimaryButton("重置为空登记").Key("confirm-reset").OnClick(func() { a.ResetRegistry(true) })
	})
}

func maintenance(a *app.App) {
	ui.Show(func() bool { r := a.Model().Residue; return !r.Empty() || r.Failure != nil }, func() {
		ui.Column().Style(card, s.Padding(14), s.Gap(10)).Children(func() {
			opened := func() bool { return a.Model().Residue.Open }
			ui.Row().Style(line).Children(func() {
				ui.Text("发现旧版文件").Style(s.FontWeight(s.Semibold), s.Grow(1))
				ui.Button(func() string {
					if opened() {
						return "收起"
					}
					return "查看旧残留"
				}).Key("residue").Expanded(opened).OnClick(a.ToggleResidue)
			})
			ui.Show(opened, func() {
				ui.Dynamic(func() {
					r := a.Model().Residue
					if r.Failure != nil {
						ui.Text(r.Failure.Error()).Style(s.BreakAll(true)).Role(ui.RoleAlert).Selectable()
						ui.Text(fmt.Sprintf("已移除 %d 个文件。请核对剩余项。", len(r.Failure.Removed)))
						for _, path := range r.Failure.Removed {
							readable(path)
						}
					}
					if len(r.VerifiedPiArtifacts) > 0 {
						if r.NeedsReload() {
							ui.Text("登记已失效，旧扩展已保留。请重新扫描以读取登记。").Role(ui.RoleAlert)
						} else {
							ui.Text("Pi · 可卸载旧扩展").Style(s.FontWeight(s.Semibold))
						}
						ui.Text(fmt.Sprintf("已核实以下 %d 个文件由旧版 KitMesh 独占。卸载会移除这些文件。", len(r.VerifiedPiArtifacts)))
						for _, f := range r.VerifiedPiArtifacts {
							readable(f.Path)
						}
						ui.Button("卸载旧扩展").Key("uninstall").Style(s.AlignSelf(s.Start), disabledButton()).Disabled(!a.Model().CanUninstall()).OnClick(a.UninstallLegacyPi)
					}
					entry := func(host p.Host, title, path, steps string) {
						ui.Text(hostNames([]p.Host{host})+" · "+title).Style(s.FontWeight(s.Semibold), s.MarginTop(6))
						readable(path)
						ui.Text(steps).Style(muted)
					}
					for _, h := range r.UnverifiedPi {
						entry(h.Host, "归属不明，已保留", h.Path, h.Steps)
					}
					for _, h := range r.SharedConfigHints {
						entry(h.Host, "手动核对共享设置", h.Path, h.Steps+"共享设置和备份都会保留。")
					}
					for _, e := range r.Issues {
						entry(e.Host, "未能完成检查", e.Path, e.Reason+e.Recovery)
					}
				})
				ui.Row().Style(line).Children(func() {
					ui.Text("重新检查只读取文件。").Style(muted, s.Grow(1))
					ui.Button("重新检查").Key("recheck").OnClick(a.RecheckResidue)
				})
			})
		})
	})
}
