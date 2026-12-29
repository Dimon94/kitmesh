//go:build !windows

package transport_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

const stopPeer = `
import json, os, signal, subprocess, sys, time
mode, path = sys.argv[1:]
def note(event):
    with open(path, "a") as f:
        f.write(event + "\n")
def term(*args):
    note("term")
if mode == "ignore":
    signal.signal(signal.SIGTERM, term)
if mode == "relay":
    note(str(os.getpgrp()))
    if os.fork() == 0:
        signal.signal(signal.SIGTERM, signal.SIG_IGN)
        end = time.monotonic() + 2
        while time.monotonic() < end:
            if os.fork():
                os._exit(0)
        os._exit(0)
if mode == "pipe":
    child = subprocess.Popen(["/bin/sleep", "15"])
    note(str(child.pid))
for line in sys.stdin:
    msg = json.loads(line)
    if "id" in msg:
        print(json.dumps(dict(jsonrpc="2.0", id=msg["id"], result=dict(protocolVersion="2025-11-25", capabilities=dict(tools={})))), flush=True)
note("eof")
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
			path := filepath.Join(t.TempDir(), "events")
			d := definition.Definition{Name: mode, Link: definition.Stdio{Command: py, Args: []string{"-I", "-B", "-c", stopPeer, mode, path}}}
			s, err := transport.Open(t.Context(), d, nil)
			if err != nil {
				t.Fatal(err)
			}
			result := make(chan error, 1)
			go func() { result <- s.Close() }()
			select {
			case err := <-result:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("关闭超时")
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			want := "eof\n"
			if mode == "ignore" {
				want += "term\n"
			}
			if mode == "pipe" || mode == "relay" {
				pid, err := strconv.Atoi(strings.Split(string(data), "\n")[0])
				if err != nil || pid <= 1 {
					t.Fatal(err)
				}
				if mode == "relay" && !errors.Is(syscall.Kill(-pid, 0), syscall.ESRCH) {
					t.Fatal("接力派生的同组进程仍存活")
				}
				if mode == "pipe" && alive(pid) {
					syscall.Kill(pid, syscall.SIGKILL)
					t.Fatal("同组持管道进程仍存活")
				}
				want = strconv.Itoa(pid) + "\n" + want
			}
			if string(data) != want {
				t.Fatalf("关闭事件 %q，期望 %q", data, want)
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
