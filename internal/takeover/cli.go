package takeover

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type MagpieCLI struct {
	Locations  p.Locations
	Executable string
}

var _ p.MagpieCLI = MagpieCLI{}

func (c MagpieCLI) SetAgents(name string, agents []string) error {
	arg := strings.Join(agents, ",")
	if arg == "" {
		arg = "none"
	}
	return c.skill("agents", name, arg)
}

func (c MagpieCLI) Remove(name string) error   { return c.skill("rm", name) }
func (c MagpieCLI) TakeOver(name string) error { return c.skill("take-over", name) }

// Library 查询实际可见分发。完整原名单必须从只读清单取得。
func (c MagpieCLI) Library() (string, error) { return c.run("library") }

func (c MagpieCLI) skill(action, name string, args ...string) error {
	if !distributionName(name) {
		return fmt.Errorf("无效的 Magpie 原分发名 %q", name)
	}
	_, err := c.run(append([]string{"library", "skill", action, name}, args...)...)
	return err
}

func (c MagpieCLI) run(args ...string) (string, error) {
	path := c.Executable
	if path == "" {
		path = os.Getenv("KITMESH_MAGPIE_CLI")
	}
	if path == "" {
		path, _ = exec.LookPath("magpie")
		if path == "" && runtime.GOOS == "darwin" {
			const app = "/Applications/Magpie.app/Contents/MacOS/magpie"
			if info, err := os.Stat(app); err == nil && info.Mode().IsRegular() {
				path = app
			}
		}
	}
	if path == "" {
		return "", fmt.Errorf("找不到 Magpie 命令。请安装 Magpie 后重试")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = c.Locations.Home
	home, config := c.Locations.Home, magpieConfig(c.Locations)
	env := []string{
		"HOME=" + home, "USERPROFILE=" + home, "CFFIXED_USER_HOME=" + home,
		"XDG_CONFIG_HOME=" + config, "APPDATA=" + c.Locations.ConfigDir, "LOCALAPPDATA=" + c.Locations.ConfigDir,
		"CODEX_HOME=" + filepath.Join(home, ".codex"), "CLAUDE_CONFIG_DIR=" + filepath.Join(home, ".claude"), "NO_COLOR=1",
	}
	if runtime.GOOS == "windows" {
		env = append(env, "HOMEDRIVE="+filepath.VolumeName(home), "HOMEPATH="+strings.TrimPrefix(home, filepath.VolumeName(home)))
	}
	cmd.Env = append(cmd.Environ(), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return "", fmt.Errorf("%s %s：%w %s", path, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func magpieConfig(l p.Locations) string {
	if l.ConfigDir == "" || runtime.GOOS == "darwin" && l.ConfigDir == filepath.Join(l.Home, "Library", "Application Support") {
		return filepath.Join(l.Home, ".config")
	}
	return l.ConfigDir
}

type magpieLibrary struct {
	Skills       []magpieSkill   `json:"skills"`
	Projects     []magpieProject `json:"projects"`
	SharedSkills bool            `json:"sharedSkills"`
	SkillRouter  bool            `json:"skillRouter"`
}

type magpieSkill struct {
	Name    string   `json:"name"`
	Agents  []string `json:"agents"`
	OffHere bool     `json:"offHere"`
	Bundle  string   `json:"bundle"`
	Router  string   `json:"router"`
	Home    struct {
		Dir     string            `json:"dir"`
		Entries []magpieHomeEntry `json:"entries"`
	} `json:"home"`
	Source struct {
		Kind string `json:"kind"`
		Repo string `json:"repo"`
		Path string `json:"path"`
	} `json:"source"`
}

type magpieHomeEntry struct {
	Agent string `json:"agent"`
	Path  string `json:"path"`
}

type magpieProject struct {
	Dir    string              `json:"dir"`
	Skills map[string][]string `json:"skills"`
	Placed []string            `json:"placed"`
	Trees  []magpieProject     `json:"trees"`
}

func distributionName(name string) bool {
	return filepath.IsLocal(name) && filepath.Base(name) == name &&
		!strings.ContainsAny(name, "/\\:\x00") && !strings.HasPrefix(name, ".") && !strings.HasPrefix(name, "-")
}

func (t *Takeover) libraryPath() string { return filepath.Join(t.libraryRoot(), "library.json") }

// Detected 只检查清单是否存在，预览时再解析内容。
func (t *Takeover) Detected() bool {
	_, err := os.Stat(t.libraryPath())
	return err == nil
}

func (t *Takeover) library() (magpieLibrary, error) {
	path := t.libraryPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return magpieLibrary{}, fmt.Errorf("无法读取 Magpie 清单 %s：%w", path, err)
	}
	var library magpieLibrary
	if err := json.Unmarshal(data, &library); err != nil {
		return magpieLibrary{}, fmt.Errorf("无法解析 Magpie 清单 %s：%w", path, err)
	}
	names := make(map[string]bool)
	for _, row := range library.Skills {
		key := strings.ToLower(row.Name)
		if !distributionName(row.Name) || names[key] {
			return magpieLibrary{}, fmt.Errorf("%s：原分发名 %q 无效或重复", path, row.Name)
		}
		names[key] = true
	}
	return library, nil
}

func (l magpieLibrary) skill(name p.DistributionID) (magpieSkill, bool) {
	i := slices.IndexFunc(l.Skills, func(s magpieSkill) bool { return s.Name == string(name) })
	if i < 0 {
		return magpieSkill{}, false
	}
	return l.Skills[i], true
}
