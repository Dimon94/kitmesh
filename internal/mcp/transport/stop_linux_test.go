package transport_test

import (
	"bufio"
	"os/exec"
	"testing"

	"github.com/Dimon94/kitmesh/internal/mcp/transport"
)

func TestStdioUnrelatedNonDumpable(t *testing.T) {
	other := exec.Command("python3", "-I", "-c", `import ctypes,time
assert ctypes.CDLL(None).prctl(4,0,0,0,0)==0
print("ready",flush=True)
time.sleep(30)`)
	stdout, err := other.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { other.Process.Kill(); other.Wait() }()
	if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "ready\n" {
		t.Fatal(err)
	}
	d, out := childDefinition(t, "serve", "normal", nil)
	s, err := transport.Open(t.Context(), d, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	assertReleased(t, readReport(t, out), out)
	if !alive(t, other.Process.Pid) {
		t.Fatal("误杀无关进程")
	}
}
