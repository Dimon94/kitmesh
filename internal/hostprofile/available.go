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
	home := locations.Home
	roots := discovery.Roots(home)
	var profiles []p.Profile
	for _, root := range roots {
		if len(root.Hosts) != 1 {
			continue
		}
		host := root.Hosts[0]
		if !installed(home, host) || !writableRoot(home, root.Path) {
			continue
		}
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

func installed(home string, host p.Host) bool {
	commands := []string{string(host)}
	if host == p.Antigravity {
		commands = append(commands, "agy")
	}
	userHome, _ := os.UserHomeDir()
	for _, name := range commands {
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

// 专属路径不能借链接改指共享入口。缺少目录时只检查创建第一层所需的权限。
func writableRoot(home, root string) bool {
	relative, err := filepath.Rel(home, root)
	if err != nil {
		return false
	}
	dir := home
	for part := range strings.SplitSeq(relative, string(filepath.Separator)) {
		next := filepath.Join(dir, part)
		info, err := os.Lstat(next)
		if errors.Is(err, os.ErrNotExist) {
			break
		}
		if err != nil || !info.IsDir() {
			return false
		}
		dir = next
	}
	return canCreateDirectory(dir)
}
