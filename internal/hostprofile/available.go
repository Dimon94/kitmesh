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

// Available 只读本次可选的宿主。Levels 首项为默认档位，SharedRoots 的读者不授予安装权。
func Available(locations p.Locations) []p.Profile {
	profiles, _ := InstallOptions(locations)
	return profiles
}

var _ p.InstallOptions = InstallOptions

func InstallOptions(locations p.Locations) ([]p.Profile, []p.BlockedHost) {
	var profiles []p.Profile
	var blocked []p.BlockedHost
	for _, status := range Inspect(locations) {
		if status.Program == "" {
			continue
		}
		if status.RootIssue.Path != "" {
			blocked = append(blocked, p.BlockedHost{Host: status.Profile.Host, Issue: status.RootIssue})
			continue
		}
		profiles = append(profiles, status.Profile)
	}
	return profiles, blocked
}

type Status struct {
	Profile                 p.Profile
	Program                 string
	ProgramIssue, RootIssue p.Issue
}

// Inspect 分开查询可执行程序和专属根权限。所有宿主均可查阅，首装只用 InstallOptions。
func Inspect(locations p.Locations) []Status {
	home := locations.Home
	profiles := profilesAt(home)
	statuses := make([]Status, 0, len(profiles))
	for _, profile := range profiles {
		path, issue := program(home, profile.Host)
		statuses = append(statuses, Status{
			Profile: profile, Program: path, ProgramIssue: issue, RootIssue: rootIssue(home, profile.Root),
		})
	}
	return statuses
}

// ProfileFor 提供已知宿主的路径供磁盘读回，查询不要求程序当前可用。
func ProfileFor(home string, host p.Host) p.Profile {
	for _, profile := range profilesAt(home) {
		if profile.Host == host {
			return profile
		}
	}
	return p.Profile{}
}

func profilesAt(home string) []p.Profile {
	roots := discovery.Roots(home)
	var profiles []p.Profile
	for _, root := range roots {
		if len(root.Hosts) != 1 {
			continue
		}
		host := root.Hosts[0]
		profile := p.Profile{Host: host, Root: root.Path, Levels: p.InstallLevels()}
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

func program(home string, host p.Host) (string, p.Issue) {
	commands := []string{string(host)}
	if host == p.Antigravity {
		commands = append(commands, "agy")
	}
	var issue p.Issue
	look := func(name string) string {
		path, err := exec.LookPath(name)
		if err == nil && canExecuteFile(path) {
			return path
		}
		if issue.Path == "" {
			if path != "" {
				issue = executionIssue(path)
			} else if filepath.IsAbs(name) {
				if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
					issue = executionIssue(name)
				}
			}
		}
		return ""
	}
	userHome, _ := os.UserHomeDir()
	for _, name := range commands {
		if path := look(name); path != "" {
			return path, p.Issue{}
		}
		// LookPath 搜索失败时不会保留不可执行的同名位置。
		for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
			if issue.Path != "" {
				break
			}
			if candidate := filepath.Join(dir, name); filepath.IsAbs(candidate) {
				if _, err := os.Lstat(candidate); !errors.Is(err, os.ErrNotExist) {
					issue = executionIssue(candidate)
				}
			}
		}
		if path := look(filepath.Join(home, ".local/bin", name)); path != "" {
			return path, p.Issue{}
		}
		if runtime.GOOS == "darwin" && home == userHome {
			for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
				if path := look(filepath.Join(dir, name)); path != "" {
					return path, p.Issue{}
				}
			}
		}
	}
	if runtime.GOOS == "darwin" {
		app := map[p.Host]string{p.Codex: "Codex.app", p.Antigravity: "Antigravity.app"}[host]
		if app != "" {
			folders := []string{filepath.Join(home, "Applications")}
			if home == userHome {
				folders = append(folders, "/Applications")
			}
			for _, folder := range folders {
				if name := applicationExecutable(filepath.Join(folder, app)); name != "" {
					if path := look(name); path != "" {
						return path, p.Issue{}
					}
				}
			}
		}
	}
	if issue.Path == "" {
		issue = p.Issue{Path: filepath.Join(home, ".local/bin", commands[0]), Reason: "未找到可执行的宿主程序。请安装宿主或将其命令加入 PATH 后重新检测。"}
	}
	return "", issue
}

func executionIssue(path string) p.Issue {
	return p.Issue{Path: path, Reason: "此位置无法执行。请恢复有效的宿主程序和执行权限后重新检测。"}
}

func applicationExecutable(bundle string) string {
	contents := filepath.Join(bundle, "Contents")
	plist := filepath.Join(contents, "Info.plist")
	if _, err := os.Stat(plist); err != nil {
		return ""
	}
	out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleExecutable", "raw", "-o", "-", plist).Output()
	name := strings.TrimSpace(string(out))
	if err != nil || !filepath.IsLocal(name) || filepath.Base(name) != name {
		return ""
	}
	return filepath.Join(contents, "MacOS", name)
}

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
			return p.Issue{Path: next, Reason: "无法读取此位置。请恢复目录的访问权限后重新检测。"}
		}
		if !info.IsDir() {
			return p.Issue{Path: next, Reason: "此位置需要实际目录。请移走占位或恢复目录后重新检测。"}
		}
		dir = next
	}
	if !canCreateDirectory(dir) {
		return p.Issue{Path: dir, Reason: "此目录无法写入。请恢复目录的写入权限后重新检测。"}
	}
	return p.Issue{}
}
