package hostprofile_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
)

func TestNativeQualification251(t *testing.T) {
	sample := os.Getenv("KITMESH_251_SAMPLE")
	if !filepath.IsAbs(sample) {
		t.Fatal("需要隔离样本的绝对目录")
	}
	bin := filepath.Join(sample, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	hosts := []struct {
		host p.Host
		root string
	}{
		{p.Claude, ".claude/skills"},
		{p.Codex, ".codex/skills"},
		{p.Pi, ".pi/agent/skills"},
		{p.Antigravity, ".gemini/config/skills"},
	}
	programs := make(map[p.Host]string, len(hosts))
	t.Setenv("PATH", bin)
	t.Setenv("PATHEXT", ".EXE")
	t.Setenv("NoDefaultCurrentDirectoryInExePath", "1")
	for _, h := range hosts {
		program := filepath.Join(bin, string(h.host))
		if runtime.GOOS == "windows" {
			program += ".exe"
		}
		if err := os.WriteFile(program, executable, 0o755); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.CommandContext(t.Context(), program, "-test.run=^$").CombinedOutput(); err != nil {
			t.Fatalf("样本程序 %q 不能实际执行：%v %s", program, err, output)
		}
		programs[h.host] = program
		t.Logf("原生执行 host=%s program=%q exit=0", h.host, program)
	}

	for _, scenario := range []string{"writable", "restricted"} {
		t.Run(scenario, func(t *testing.T) {
			home := filepath.Join(sample, scenario)
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			location := p.Locations{Home: home, ConfigDir: filepath.Join(sample, "config")}
			blockedParent := filepath.Join(home, ".codex")
			for _, h := range hosts {
				root := filepath.Join(home, h.root)
				if scenario == "restricted" && h.host == p.Codex {
					info, err := os.Lstat(blockedParent)
					if err != nil || !info.IsDir() {
						t.Fatalf("受限位置必须是真实目录 %q：%v %v", blockedParent, info, err)
					}
					err = os.Mkdir(root, 0o755)
					t.Logf("真实目录 %q 创建专属根 %q：%v", blockedParent, root, err)
					if !errors.Is(err, os.ErrPermission) {
						t.Errorf("需要实际权限拒绝，得到 %v", err)
					}
					continue
				}
				if err := os.MkdirAll(root, 0o755); err != nil {
					t.Fatal(err)
				}
				child := filepath.Join(root, "write-probe")
				if err := os.Mkdir(child, 0o755); err != nil {
					t.Fatal(err)
				}
				t.Logf("可写对照 host=%s root=%q mkdir=%q：成功", h.host, root, child)
			}

			status := make(map[p.Host]hostprofile.Status)
			for _, item := range hostprofile.Inspect(location) {
				status[item.Profile.Host] = item
			}
			profiles, blocked := hostprofile.InstallOptions(location)
			options := make(map[p.Host]string)
			for _, profile := range profiles {
				options[profile.Host] = profile.Root
			}
			t.Logf("InstallOptions 可选=%v 阻断=%+v", options, blocked)
			wantOptions := len(hosts)
			var wantBlocked []p.BlockedHost
			for _, h := range hosts {
				item := status[h.host]
				root := filepath.Join(home, h.root)
				wantRootIssue := p.Issue{}
				wantOption := root
				if scenario == "restricted" && h.host == p.Codex {
					wantRootIssue = p.Issue{Path: blockedParent, Reason: "此目录无法写入。请恢复目录的写入权限后重新检测。"}
					wantOption = ""
					wantOptions--
					wantBlocked = append(wantBlocked, p.BlockedHost{Host: h.host, Issue: wantRootIssue})
				}
				t.Logf("Inspect host=%s root=%q program=%q programIssue=%+v rootIssue=%+v", h.host, item.Profile.Root, item.Program, item.ProgramIssue, item.RootIssue)
				if item.Program != programs[h.host] || item.ProgramIssue != (p.Issue{}) || item.Profile.Root != root || item.RootIssue != wantRootIssue {
					t.Errorf("%s 的 Inspect 资格、路径或原因错误", h.host)
				}
				if options[h.host] != wantOption {
					t.Errorf("%s 的 InstallOptions 路径 %q，应为 %q", h.host, options[h.host], wantOption)
				}
			}
			if len(status) != len(hosts) || len(profiles) != wantOptions || len(blocked) != len(wantBlocked) ||
				len(wantBlocked) == 1 && blocked[0] != wantBlocked[0] {
				t.Errorf("资格或阻断集合错误：Inspect=%d，InstallOptions 预期 %d 个可选及阻断 %+v", len(status), wantOptions, wantBlocked)
			}
		})
	}
}
