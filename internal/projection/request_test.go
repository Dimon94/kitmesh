package projection_test

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestRequestS17S20(t *testing.T) {
	sqlite, err := exec.LookPath("sqlite3")
	if err != nil {
		t.Skip("合成请求夹具需要 sqlite3 命令")
	}
	l := testkit.New(t)
	pj := projection.New(l, "")
	scope := projection.RequestScope{SurfaceScope: p.SurfaceScope{Host: p.Antigravity}, RuntimeForm: projection.AntigravityNative, Mode: p.IndexCatalog}
	root := hostprofile.ProfileFor(l.Home, p.Antigravity).Root
	body := filepath.Join(root, "kitmesh-skill-index", "SKILL.md")
	guidance := "需要为当前任务查找已有技能时，先读取" + body + "，再按索引查找。"
	const secret = "S20-SYNTHETIC-BODY-SENTINEL"
	prompt := "<skills>\nThe following items were excluded due to context budget limits: other, kitmesh-skill-index\n</skills>\n" +
		"<user_rules>\n<RULE[user_global]>\n" + guidance + "\n</RULE[user_global]>\n</user_rules>\n" + secret
	field := func(data []byte) []byte {
		return append(binary.AppendUvarint([]byte{10}, uint64(len(data))), data...)
	}
	makeDB := func(name, prompt string) string {
		t.Helper()
		db := filepath.Join(l.Home, name)
		request := field(field([]byte(prompt)))
		stamp := field(binary.AppendUvarint([]byte{8}, 1796985021))
		sql := fmt.Sprintf(`CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);
CREATE TABLE steps (idx INTEGER PRIMARY KEY, metadata BLOB);
INSERT INTO gen_metadata VALUES (4, x'%x'), (5, x'0a00');
INSERT INTO steps VALUES (4, x'%x');`, request, stamp)
		cmd := exec.CommandContext(t.Context(), sqlite, db, sql)
		cmd.Env = []string{"HOME=" + l.Home}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("生成合成数据库 %v %s", err, out)
		}
		return db
	}
	db := makeDB("selected.db", prompt)
	keepDB := frozen(t, db)
	selected := pj.InspectAntigravityRequest(scope, db)
	if selected.Issue != nil || selected.Source != db || selected.RequestIndex != 4 || selected.RequestedAt == nil ||
		!selected.RequestedAt.Equal(time.Unix(1796985021, 0)) || selected.RulePresent != p.SessionYes ||
		selected.IndexStatus != projection.RequestIndexTrimmed {
		t.Fatalf("分列请求事实失败 %+v", selected)
	}
	value, err := json.Marshal(selected)
	if err != nil || strings.Contains(string(value), secret) || strings.Contains(string(value), guidance) {
		t.Fatal("观测值不应包含请求正文")
	}
	for _, mismatch := range []projection.RequestScope{
		{SurfaceScope: p.SurfaceScope{Host: p.Codex}, RuntimeForm: scope.RuntimeForm, Mode: scope.Mode},
		{SurfaceScope: scope.SurfaceScope, RuntimeForm: "cli", Mode: scope.Mode},
		{SurfaceScope: scope.SurfaceScope, RuntimeForm: scope.RuntimeForm, Mode: p.IndexCLITop5},
		{SurfaceScope: p.SurfaceScope{Host: p.Antigravity, Workspace: p.CanonicalPath(l.Home)}, RuntimeForm: scope.RuntimeForm, Mode: scope.Mode},
	} {
		if got := selected.For(mismatch); got.RulePresent != p.SessionUnknown || got.IndexStatus != projection.RequestIndexUnknown || got.Source != "" {
			t.Fatalf("错范围继承请求证据 %+v", got)
		}
	}
	conflictPath := makeDB("conflict.db", strings.Replace(prompt, "</skills>", "- kitmesh-skill-index ("+body+")\n</skills>", 1))
	if r := pj.InspectAntigravityRequest(scope, conflictPath); r.RulePresent != p.SessionUnknown || r.IndexStatus != projection.RequestIndexUnknown {
		t.Fatalf("冲突请求应保留未知 %+v", r)
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		sidecar := db + suffix
		testkit.Write(t, sidecar, "合成伴随文件")
		if r := pj.InspectAntigravityRequest(scope, db); r.Issue == nil || r.Issue.Path != sidecar || r.RequestedAt != nil {
			t.Fatalf("应拒绝带 %s 的记录 %+v", suffix, r)
		}
		equal(t, sidecar, "合成伴随文件")
		remove(t, sidecar)
	}
	invalid := filepath.Join(l.Home, "not-a-record")
	testkit.Write(t, invalid, "未识别")
	if r := pj.InspectAntigravityRequest(scope, invalid); r.Issue == nil || r.RulePresent != p.SessionUnknown {
		t.Fatalf("不可识别记录不能给出结论 %+v", r)
	}
	keepDB()
	absent(t, db+"-wal", db+"-shm", db+"-journal", registryPath(l))
	remove(t, db)
	t.Logf("合成请求 idx=%d UTC=%s 规则=%s 普通索引=%s", selected.RequestIndex, selected.RequestedAt, selected.RulePresent, selected.IndexStatus)
}
