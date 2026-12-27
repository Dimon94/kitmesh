package app_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestRetryRejectsNewInstallGaps(t *testing.T) {
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex")
	source := filepath.Join(l.Home, "alpha")
	testkit.Write(t, filepath.Join(source, "SKILL.md"), skill("alpha"))
	testkit.Write(t, filepath.Join(source, "asset"), "原件资源")
	index := filepath.Join(l.Home, ".codex", "skills", "kitmesh-skill-index")
	testkit.Write(t, index, "个人文件")
	a := app.Open(l)
	a.PreviewSource(source)
	targets := map[p.Host]p.ExposureLevel{p.Codex: p.Indexed}
	a.ConfirmInstall(review(t, a, targets).ID)
	result := a.Model().Preview.Result
	if result == nil || result.Readbacks[0].Entry != p.Verified || result.Readbacks[0].Index != p.VerificationFailed {
		t.Fatal("预置安装未保留索引占位", result)
	}
	r := result.Readbacks[0]
	if err := os.Remove(index); err != nil {
		t.Fatal(err)
	}
	a.RetryInstall(0)
	plan := review(t, a, targets)
	file := filepath.Join(support(l), "registry.json")
	prior := readFile(t, file)
	moved := filepath.Join(l.Home, "moved")
	if err := os.Rename(r.Target.Path, moved); err != nil {
		t.Fatal(err)
	}
	a.ConfirmInstall(plan.ID)
	v := a.Model().Preview
	_, entryErr := os.Lstat(r.Target.Path)
	_, indexErr := os.Lstat(index)
	if v.Err == nil || v.Review != nil || v.Result != nil || !os.IsNotExist(entryErr) || !os.IsNotExist(indexErr) {
		t.Fatalf("旧确认应在新增入口缺项时拒绝写入，得到 %+v，入口 %v，索引 %v", v, entryErr, indexErr)
	}
	if !bytes.Equal(prior, readFile(t, file)) || string(readFile(t, filepath.Join(moved, "asset"))) != "原件资源" {
		t.Fatal("拒绝后登记或已移动入口被改动")
	}
	t.Log("原确认失效，未重建入口或索引，登记字节不变")
}
