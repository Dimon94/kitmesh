//go:build !windows

package transport_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func TestDetachedDescendant(t *testing.T) {
	d, out := childDefinition(t, "detach", "search", nil)
	s, err := transport.Open(context.Background(), d, nil)
	if err != nil {
		t.Fatal(err)
	}
	r := readReport(t, out)
	defer func() {
		if alive(r.Grandchild) {
			syscall.Kill(r.Grandchild, syscall.SIGKILL)
		}
	}()
	_, listErr := s.ListTools(context.Background())
	if err := s.Close(); err != nil || listErr != nil {
		t.Fatal(err, listErr)
	}
	assertReleased(t, r, out)
}

// alive 只看进程号是否仍被占用。合成子进程已脱离测试进程，退出后由系统回收。
func alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

const orphanPeer = `
import json, subprocess, sys
mode, report = sys.argv[1:]
spawn = '''
p = subprocess.Popen(["/bin/sleep", "30"], start_new_session=True, stdin=subprocess.DEVNULL,
                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
with open(sys.argv[-1], "w") as f:
    f.write(str(p.pid))
'''
if mode == "crash":
    exec(spawn)
    sys.stdin.readline()
    sys.exit(3)
subprocess.run([sys.executable, "-I", "-c", "import subprocess,sys\n" + spawn, report], check=True)
for line in sys.stdin:
    q = json.loads(line)
    if "id" in q:
        result = dict(protocolVersion="2025-11-25", capabilities=dict(tools={})) if q["method"] == "initialize" else dict(tools=[])
        print(json.dumps(dict(jsonrpc="2.0", id=q["id"], result=result)), flush=True)
`

func TestReparentedStdio(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"orphan", "crash"} {
		t.Run(mode, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "pid")
			d := definition.Definition{Name: mode, Link: definition.Stdio{Command: python, Args: []string{"-I", "-B", "-c", orphanPeer, mode, path}}}
			s, openErr := transport.Open(t.Context(), d, nil)
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err, openErr)
			}
			pid, err := strconv.Atoi(string(raw))
			if err != nil || pid <= 1 {
				t.Fatal(err)
			}
			defer func() {
				if alive(pid) {
					syscall.Kill(pid, syscall.SIGKILL)
				}
			}()
			if mode == "crash" {
				var f *transport.Failure
				var c *transport.Cleanup
				if !errors.As(openErr, &f) || f.Stage != transport.StageInitialize || errors.As(openErr, &c) {
					t.Fatal(openErr)
				}
			} else {
				if openErr != nil {
					t.Fatal(openErr)
				}
				_, err = s.ListTools(t.Context())
				if closeErr := s.Close(); err != nil || closeErr != nil {
					t.Fatal(err, closeErr)
				}
			}
			if alive(pid) {
				t.Fatal("已报告释放，脱组后代仍存活")
			}
		})
	}
}
