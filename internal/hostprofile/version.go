package hostprofile

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

// Version 只读指定运行形态的安装元数据。裸程序或无归属的包装脚本不推断版本，不运行宿主。
func Version(home string, host p.Host, form string) string {
	switch form {
	case "cli":
		for _, name := range commands(host) {
			for _, command := range []string{name, filepath.Join(home, ".local/bin", name)} {
				path, err := exec.LookPath(command)
				if err != nil {
					continue
				}
				real, err := filepath.EvalSymlinks(path)
				if err != nil {
					return ""
				}
				dir := filepath.Dir(real)
				if filepath.Base(dir) == "bin" {
					dir = filepath.Dir(dir)
				}
				data, err := os.ReadFile(filepath.Join(dir, "package.json"))
				var pkg struct {
					Version string
					Bin     map[string]string
				}
				if err != nil || json.Unmarshal(data, &pkg) != nil {
					return ""
				}
				target := pkg.Bin[name]
				if !filepath.IsLocal(target) || filepath.Join(dir, target) != real {
					return ""
				}
				return strings.TrimSpace(pkg.Version)
			}
		}
	case "app":
		if runtime.GOOS != "darwin" {
			return ""
		}
		name := map[p.Host]string{p.Codex: "Codex.app", p.Antigravity: "Antigravity.app"}[host]
		if name == "" {
			return ""
		}
		dirs := []string{filepath.Join(home, "Applications")}
		if user, _ := os.UserHomeDir(); user == home {
			dirs = append(dirs, "/Applications")
		}
		for _, dir := range dirs {
			bundle := filepath.Join(dir, name)
			if application(bundle) {
				out, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleShortVersionString", "raw", "-o", "-", filepath.Join(bundle, "Contents/Info.plist")).Output()
				if err == nil {
					return strings.TrimSpace(string(out))
				}
				return ""
			}
		}
	}
	return ""
}
