//go:build !windows

package git

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

func cancelTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// 只有残留的管道写端仍未关闭时，才由 WaitDelay 截断等待。
	cmd.WaitDelay = time.Second
}

func (c *command) Start() error {
	c.Cancel = func() error {
		err := os.ErrProcessDone
		c.finish.Do(func() { err = killGroup(c.Process.Pid) })
		return err
	}
	return c.Cmd.Start()
}

func killGroup(pgid int) error {
	// fork 中的孙进程可能错过首轮信号。只在组长仍未回收时补杀。
	for _, delay := range [...]time.Duration{0, 10 * time.Millisecond, 40 * time.Millisecond} {
		time.Sleep(delay)
		err := syscall.Kill(-pgid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return nil
		}
		// macOS 只剩僵尸组长时返回 EPERM，下一轮仍可命中迟入组的孙进程。
		if err != nil && err != syscall.EPERM {
			return err
		}
	}
	return nil
}

func (c *command) Wait() error {
	// exec.Cmd.Wait 会先回收组长再等 Cancel。这里只观察退出，先与 Cancel
	// 互斥收尾，再允许回收。最后一次发信号前组长 PID 仍占用，PGID 不能复用。
	if err := waitForExit(c.Process.Pid); err != nil {
		return errors.Join(err, c.Cancel(), c.Cmd.Wait())
	}
	c.finish.Do(func() {})
	return c.Cmd.Wait()
}

func (c *command) Run() error {
	if err := c.Start(); err != nil {
		return err
	}
	return c.Wait()
}

func (c *command) Output() ([]byte, error) {
	if c.Stdout != nil {
		return nil, errors.New("exec: Stdout already set")
	}
	var stdout bytes.Buffer
	c.Stdout = &stdout
	var stderr errorOutput
	capture := c.Stderr == nil
	if capture {
		c.Stderr = &stderr
	}
	err := c.Run()
	if exit, ok := err.(*exec.ExitError); ok && capture {
		exit.Stderr = stderr
	}
	return stdout.Bytes(), err
}

// 与 exec.Cmd.Output 一样只留 stderr 首尾各 32 KiB，供认证错误分类。
type errorOutput []byte

func (b *errorOutput) Write(p []byte) (int, error) {
	const half = 32 << 10
	n := len(p)
	*b = append(*b, p...)
	if len(*b) > 2*half {
		copy((*b)[half:], (*b)[len(*b)-half:])
		*b = (*b)[:2*half]
	}
	return n, nil
}

func directoryID(dir string) (string, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return "", err
	}
	st := info.Sys().(*syscall.Stat_t)
	return fmt.Sprintf("%d:%d", st.Dev, st.Ino), nil
}
