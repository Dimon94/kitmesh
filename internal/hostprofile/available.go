package hostprofile

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Dimon94/kitmesh/internal/discovery"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

var _ p.Available = Available

// Installed 按列表顺序返回已安装的宿主。技能目录是否可写由 InstallOptions 判断。
func Installed(locations p.Locations) []p.Host {
	var hosts []p.Host
	for _, root := range discovery.Roots(locations.Home) {
		if len(root.Hosts) == 1 && installed(locations.Home, root.Hosts[0]) {
			hosts = append(hosts, root.Hosts[0])
		}
	}
	return hosts
}

// Available 只读本次可选的宿主。Levels 首项为默认档位，SharedRoots 的读者不授予安装权。
func Available(locations p.Locations) []p.Profile {
	profiles, _ := InstallOptions(locations)
	return profiles
}

func InstallOptions(locations p.Locations) ([]p.Profile, []p.BlockedHost) {
	home := locations.Home
	var profiles []p.Profile
	var blocked []p.BlockedHost
	for _, profile := range Routes(home) {
		host := profile.Host
		if !installed(home, host) {
			if path := unexecutable(home, host); path != "" {
				blocked = append(blocked, p.BlockedHost{Host: host, Issue: p.Issue{Path: path, Reason: "此程序没有执行权限。请恢复执行权限后重新检测。"}})
			}
			continue
		}
		if issue := rootIssue(home, profile.Root); issue.Path != "" {
			blocked = append(blocked, p.BlockedHost{Host: host, Issue: issue})
			continue
		}
		profiles = append(profiles, profile)
	}
	return profiles, blocked
}

// Routes 按宿主读取路由列出全部宿主，不检查程序与写权限。只读核对用它枚举读者，写资格另由 InstallOptions 判定。
func Routes(home string) []p.Profile {
	roots := discovery.Roots(home)
	var profiles []p.Profile
	for _, root := range roots {
		if len(root.Hosts) != 1 {
			continue
		}
		host := root.Hosts[0]
		profile := p.Profile{
			Host: host, Root: root.Path,
			Levels: []p.ExposureLevel{p.Indexed, p.Direct, p.ManualOnly},
		}
		for _, shared := range roots {
			if len(shared.Hosts) > 1 && slices.Contains(shared.Hosts, host) {
				profile.SharedRoots = append(profile.SharedRoots, shared)
			}
		}
		if host == p.Antigravity {
			profile.RulePath = filepath.Join(home, ".gemini/GEMINI.md")
		}
		profiles = append(profiles, profile)
	}
	return profiles
}

func commands(host p.Host) []string {
	if host == p.Antigravity {
		return []string{string(host), "agy"}
	}
	return []string{string(host)}
}

// unexecutable 返回未通过执行检查、但在命令位置存在的普通文件，供说明原因。
func unexecutable(home string, host p.Host) string {
	if runtime.GOOS == "windows" {
		return ""
	}
	dirs := append(filepath.SplitList(os.Getenv("PATH")), filepath.Join(home, ".local/bin"))
	for _, name := range commands(host) {
		for _, dir := range dirs {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				return path
			}
		}
	}
	return ""
}

func installed(home string, host p.Host) bool {
	userHome, _ := os.UserHomeDir()
	for _, name := range commands(host) {
		if executable(name) || executable(filepath.Join(home, ".local/bin", name)) {
			return true
		}
		if runtime.GOOS == "darwin" && home == userHome &&
			(executable(filepath.Join("/opt/homebrew/bin", name)) || executable(filepath.Join("/usr/local/bin", name))) {
			return true
		}
	}
	if runtime.GOOS != "darwin" {
		return false
	}
	var app string
	switch host {
	case p.Codex:
		app = "Codex.app"
	case p.Antigravity:
		app = "Antigravity.app"
	default:
		return false
	}
	return application(filepath.Join(home, "Applications", app)) ||
		home == userHome && application(filepath.Join("/Applications", app))
}

func executable(name string) bool {
	path, err := exec.LookPath(name)
	if err != nil {
		return false
	}
	return canExecuteFile(path)
}

func application(bundle string) bool {
	contents := filepath.Join(bundle, "Contents")
	plist := filepath.Join(contents, "Info.plist")
	if _, err := os.Stat(plist); err != nil {
		return false
	}
	out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleExecutable", "raw", "-o", "-", plist).Output()
	name := strings.TrimSpace(string(out))
	return err == nil && filepath.IsLocal(name) && filepath.Base(name) == name &&
		executable(filepath.Join(contents, "MacOS", name))
}

const (
	RootUnreadable   = "无法读取此位置。请恢复目录的访问权限后重新检测。"
	RootNotDirectory = "此位置需要实际目录。请移走占位或恢复目录后重新检测。"
)

// 专属路径不能借链接改指共享入口。缺少目录时只检查创建第一层所需的权限。
func rootIssue(home, root string) p.Issue {
	relative, err := filepath.Rel(home, root)
	if err != nil {
		return p.Issue{Path: root, Reason: "无法定位宿主目录。请核对用户主目录后重新检测。"}
	}
	dir := home
	for part := range strings.SplitSeq(relative, string(filepath.Separator)) {
		next := filepath.Join(dir, part)
		info, err := os.Lstat(next)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil {
			return p.Issue{Path: next, Reason: RootUnreadable}
		}
		if !info.IsDir() {
			return p.Issue{Path: next, Reason: RootNotDirectory}
		}
		dir = next
	}
	if !canCreateDirectory(dir) {
		return p.Issue{Path: dir, Reason: "此目录无法写入。请恢复目录的写入权限后重新检测。"}
	}
	return p.Issue{}
}
