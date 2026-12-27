//go:build !windows

package git_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/git"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestCancelAndNoninteractiveFetch(t *testing.T) {
	f := testkit.NewCheckouts(t)
	g := git.New(f.Locations)
	testkit.Git(t, string(f.First.Root), "remote", "set-url", "origin", "git@example.invalid:Demo/Repo.git")
	item := target(t, g, f.First)
	t.Setenv("PATH", f.Home+":"+os.Getenv("PATH"))
	script(t, f.Home, "ssh", `test "$GIT_TERMINAL_PROMPT" = 0 && test -n "$SSH_ASKPASS" && test -n "$GIT_ASKPASS" || exit 2
case "$*" in *BatchMode=yes*StrictHostKeyChecking=yes*) echo "Permission denied (publickey)." >&2;; esac
exit 1`)
	if err := g.Fetch(t.Context(), item); !errors.Is(err, git.ErrAuthentication) {
		t.Fatal(err)
	}
	pidPath := filepath.Join(f.Home, "pid")
	script(t, f.Home, "ssh", `echo $$ > "`+pidPath+`"
exec sleep 60`)
	cancelTransfer(t, pidPath, func(ctx context.Context) error { return g.Fetch(ctx, item) })
	timeout, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	if err := g.Fetch(timeout, item); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestPublicCancelS3(t *testing.T) {
	loc := testkit.New(t)
	g := git.New(loc)
	src := publicSource(t, "Demo/Repo")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	pidPath := filepath.Join(loc.Home, "pid")
	script(t, loc.Home, "kitmesh-pause", `echo $$ > "`+pidPath+`"
exec sleep 60`)
	script(t, loc.Home, "git", `set -e
test "$GIT_ALLOW_PROTOCOL" = https
test "$GIT_TERMINAL_PROMPT" = 0
test "$GIT_CONFIG_NOSYSTEM" = 1
test "$GIT_CONFIG_GLOBAL" = /dev/null
test "$HOME" != "`+loc.Home+`"
test "$GIT_ASKPASS" = false
case "$*" in *core.hooksPath=/dev/null*credential.helper=*clone*--template=*) ;; *) exit 2;; esac
export GIT_ALLOW_PROTOCOL=ext
exec "`+realGit+`" -c "url.ext::kitmesh-pause.insteadOf=https://github.com/Demo/Repo.git" "$@"`)
	t.Setenv("HOME", loc.Home)
	t.Setenv("PATH", loc.Home+":"+os.Getenv("PATH"))
	cancelTransfer(t, pidPath, func(ctx context.Context) error {
		_, err := g.StagePublic(ctx, src, loc.ConfigDir)
		return err
	})
	checkPublicCleanup(t, loc)
}

func cancelTransfer(t *testing.T, pidPath string, transfer func(context.Context) error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- transfer(ctx) }()
	deadline := time.Now().Add(5 * time.Second)
	var pid int
	for pid == 0 && time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatal("传输提前结束", err)
		case <-time.After(10 * time.Millisecond):
			data, _ := os.ReadFile(pidPath)
			pid, _ = strconv.Atoi(strings.TrimSpace(string(data)))
		}
	}
	if pid == 0 {
		t.Fatal("传输未开始")
	}
	started := time.Now()
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for syscall.Kill(pid, 0) == nil && time.Since(started) < time.Second {
		time.Sleep(10 * time.Millisecond)
	}
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) || time.Since(started) > 2*time.Second {
		t.Fatal("取消后传输未及时退出", err)
	}
	t.Logf("传输 PID %d 在取消后 %s 退出", pid, time.Since(started))
}
