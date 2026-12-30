package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type Git struct {
	configDir string
}

func New(locations p.Locations) *Git {
	return &Git{configDir: locations.ConfigDir}
}

var (
	_ p.Inspect     = (*Git)(nil).Inspect
	_ p.Fetch       = (*Git)(nil).Fetch
	_ p.ReadHistory = (*Git)(nil).History

	ErrUnsafeConfig   = errors.New("Git 配置不安全，请移除本地命令或协议覆盖后重新检查")
	ErrAuthentication = errors.New("Git 需要身份验证，请在终端完成认证后重新检查")
)

type repository struct {
	dir           string
	anonymousHome string
}

const (
	local   = 3 * time.Second
	network = 30 * time.Second
)

type command struct {
	*exec.Cmd
	finish sync.Once
}

// CommandContext 让扫描、历史和检查共用进程树取消。参数与环境由各读取入口决定。
func CommandContext(ctx context.Context, args ...string) *command {
	cmd := exec.CommandContext(ctx, "git", args...)
	cancelTree(cmd)
	return &command{Cmd: cmd}
}

// 每条命令随本轮上下文结束。等待进程退出后才把取消或超时交还给调用方。
func (r repository) run(ctx context.Context, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	flags := []string{"-c", "core.hooksPath=" + os.DevNull, "-c", "core.fsmonitor=false", "-c", "core.pager=cat"}
	protocols := ""
	if timeout == network {
		protocols = "https:ssh"
	}
	env := []string{"PATH=" + os.Getenv("PATH")}
	if r.anonymousHome != "" {
		if timeout == network {
			protocols = "https"
		}
		env = append(env, "HOME="+r.anonymousHome, "XDG_CONFIG_HOME="+r.anonymousHome, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		flags = append(flags, "-c", "credential.helper=")
	} else {
		for _, v := range os.Environ() {
			if !strings.HasPrefix(v, "GIT_") {
				env = append(env, v)
			}
		}
	}
	lazy := "GIT_NO_LAZY_FETCH=1"
	// 公开历史使用 blob:none。只有提取已核实树的文件时允许按对象补取。
	if r.anonymousHome != "" && timeout == network && args[0] == "cat-file" {
		lazy = "GIT_NO_LAZY_FETCH=0"
	}
	cmd := CommandContext(ctx, append(flags, args...)...)
	cmd.Dir = r.dir
	cmd.Env = append(env, "GIT_TERMINAL_PROMPT=0", "GIT_ASKPASS=false", "SSH_ASKPASS=false", "GCM_INTERACTIVE=never",
		"GIT_SSH_COMMAND=ssh -o BatchMode=yes -o ConnectTimeout=15 -o StrictHostKeyChecking=yes",
		"GIT_ALLOW_PROTOCOL="+protocols, "GIT_OPTIONAL_LOCKS=0", lazy, "LC_ALL=C")
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err == nil {
		return string(out), nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		message := strings.ToLower(string(exit.Stderr))
		if strings.Contains(message, "terminal prompts disabled") || strings.Contains(message, "authentication failed") || strings.Contains(message, "permission denied (publickey") || strings.Contains(message, "could not read username") || strings.Contains(message, "could not read password") {
			return "", fmt.Errorf("%s：%w", r.dir, ErrAuthentication)
		}
	}
	return "", fmt.Errorf("%s 的 git %s 失败，请检查仓库和访问权限后重试：%w", r.dir, args[0], err)
}

var unsafeKey = regexp.MustCompile(`^(core\.(sshcommand|askpass)|diff\.external|credential(\..+)?\.helper|protocol(\..+)?\.allow|filter\..+\.(clean|smudge|process)|remote\..+\.(uploadpack|receivepack|proxy|vcs)|diff\..+\.(textconv|command)|url\..+\.insteadof)$`)

func (r repository) config(ctx context.Context) (map[string]string, error) {
	out, err := r.run(ctx, local, "config", "--list", "--show-scope", "--null")
	if err != nil {
		return nil, err
	}
	values := make(map[string]string)
	for out != "" {
		scope, rest, _ := strings.Cut(out, "\x00")
		entry, next, _ := strings.Cut(rest, "\x00")
		out = next
		key, value, hasValue := strings.Cut(entry, "\n")
		value = strings.TrimSpace(value)
		if scope == "local" || scope == "worktree" {
			lower := strings.ToLower(key)
			monitor := lower == "core.fsmonitor" && (!hasValue || !isDisabled(value))
			if monitor || unsafeKey.MatchString(lower) || r.anonymousHome != "" && strings.HasPrefix(lower, "http.") {
				return nil, fmt.Errorf("%s：%w", r.dir, ErrUnsafeConfig)
			}
		}
		if hasValue && (strings.HasPrefix(key, "remote.") || strings.HasPrefix(key, "branch.")) {
			values[key] = value
		}
	}
	return values, nil
}

func isDisabled(value string) bool {
	switch strings.ToLower(value) {
	case "", "false", "no", "0":
		return true
	}
	return false
}
