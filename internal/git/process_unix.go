//go:build !windows

package git

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"reflect"
	"syscall"
	"time"
)

func cancelTree(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = time.Second
}

// os/exec 通过 io.Copy 读取非文件输出。ReadFrom 返回时该管道已读完或出错。
type outputPipe struct {
	io.Writer
	done     chan struct{}
	canceled <-chan struct{}
}

func (p *outputPipe) ReadFrom(r io.Reader) (int64, error) {
	defer close(p.done)
	return io.Copy(p.Writer, r)
}

func (c *command) Start() error {
	canceled := make(chan struct{})
	wrap := func(w io.Writer) io.Writer {
		if _, file := w.(*os.File); w == nil || file {
			return w
		}
		return &outputPipe{Writer: w, done: make(chan struct{}), canceled: canceled}
	}
	// 与 os/exec 一样，共用的输出目标只由一个协程写入。
	if c.Stdout != nil && reflect.ValueOf(c.Stdout).Comparable() && c.Stdout == c.Stderr {
		c.Stdout = wrap(c.Stdout)
		c.Stderr = c.Stdout
	} else {
		c.Stdout, c.Stderr = wrap(c.Stdout), wrap(c.Stderr)
	}
	c.Cancel = func() error {
		err := os.ErrProcessDone
		c.finish.Do(func() {
			err = killGroup(c.Process.Pid)
			close(canceled)
		})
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
	// Cmd.Wait 会结束取消监听并启动 WaitDelay。正常退出先等完整输出，
	// 期间若取消则交回 Cmd.Wait，让一秒兜底关闭仍被后代占用的管道。
	for _, w := range []io.Writer{c.Stdout, c.Stderr} {
		if p, ok := w.(*outputPipe); ok {
			select {
			case <-p.done:
			case <-p.canceled:
			}
		}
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
