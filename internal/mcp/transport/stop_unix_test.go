//go:build !windows

package transport_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

// relayRounds 是 macOS 接力用例的重复轮数。旧实现只发一次 SIGKILL，
// 可能漏掉 fork 间隙里的接力进程，单轮实测 20 次失败 5 次。
// 重复 40 轮后实测（macOS arm64）：旧实现 b89691f 连跑 20/20 次失败，
// 当前实现 20/20 次通过；单次 go test 约 10–16 秒。其他平台保持 1 轮。
const relayRounds = 40

const stopPeer = `
import json, os, signal, subprocess, sys, time
mode, path = sys.argv[1:]
def note(event):
    with open(path, "a") as f:
        f.write(event + "\n")
def term(*args):
    received = time.time_ns()
    with open(path + ".term", "w") as f:
        f.write(str(received))
    note("term")
if mode == "ignore":
    signal.signal(signal.SIGTERM, term)
if mode == "relay":
    note(str(os.getpgrp()))
if mode == "pipe":
    child = subprocess.Popen(["/bin/sleep", "15"])
    note(str(child.pid))
for line in sys.stdin:
    msg = json.loads(line)
    if "id" in msg:
        print(json.dumps(dict(jsonrpc="2.0", id=msg["id"], result=dict(protocolVersion="2025-11-25", capabilities=dict(tools={})))), flush=True)
note("eof")
# 先完成 EOF 记录，再让同组子进程接力，避免两者争用宽限期。
if mode == "relay":
    if os.fork() == 0:
        signal.signal(signal.SIGTERM, signal.SIG_IGN)
        note("relay")
        end = time.monotonic() + 2
        while time.monotonic() < end:
            if os.fork():
                os._exit(0)
        os._exit(0)
if mode == "ignore":
    time.sleep(15)
`

func TestStdioShutdown(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"normal", "ignore", "pipe", "relay"} {
		t.Run(mode, func(t *testing.T) {
			rounds := 1
			if runtime.GOOS == "darwin" && mode == "relay" {
				rounds = relayRounds
			}
			for round := 1; round <= rounds; round++ {
				path := filepath.Join(t.TempDir(), "events")
				d := definition.Definition{Name: mode, Link: definition.Stdio{Command: py, Args: []string{"-I", "-B", "-c", stopPeer, mode, path}}}
				s, err := transport.Open(t.Context(), d, nil)
				if err != nil {
					t.Fatal(err)
				}
				result := make(chan error, 1)
				started := time.Now()
				go func() { result <- s.Close() }()
				select {
				case err := <-result:
					if err != nil {
						t.Fatalf("第 %d 轮：%v", round, err)
					}
				case <-time.After(3 * time.Second):
					t.Fatalf("第 %d 轮：关闭超时", round)
				}
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				want := "eof\n"
				if mode == "ignore" {
					want += "term\n"
					raw, err := os.ReadFile(path + ".term")
					if err != nil {
						t.Fatal(err)
					}
					ns, err := strconv.ParseInt(string(raw), 10, 64)
					if err != nil {
						t.Fatal(err)
					}
					if elapsed := time.Unix(0, ns).Sub(started); elapsed < 100*time.Millisecond {
						t.Fatalf("关闭后仅 %v 就收到 SIGTERM", elapsed)
					}
				}
				if mode == "pipe" || mode == "relay" {
					pid, err := strconv.Atoi(strings.Split(string(data), "\n")[0])
					if err != nil || pid <= 1 {
						t.Fatal(err)
					}
					if mode == "relay" {
						want += "relay\n"
						if !errors.Is(syscall.Kill(-pid, 0), syscall.ESRCH) {
							t.Fatalf("第 %d 轮：接力派生的同组进程仍存活", round)
						}
					}
					if mode == "pipe" && alive(t, pid) {
						syscall.Kill(pid, syscall.SIGKILL)
						t.Fatal("同组持管道进程仍存活")
					}
					want = strconv.Itoa(pid) + "\n" + want
				}
				if string(data) != want {
					t.Fatalf("第 %d 轮：关闭事件 %q，期望 %q", round, data, want)
				}
			}
		})
	}
}

func TestStdioHandshakeTimeout(t *testing.T) {
	d, out := childDefinition(t, "hang", "timeout", nil)
	ms := int64(1000)
	d.TimeoutMS = &ms
	_, err := transport.Open(t.Context(), d, nil)
	assertFailure(t, err, transport.StageInitialize, transport.Timeout)
	assertReleased(t, readReport(t, out), out)
}
