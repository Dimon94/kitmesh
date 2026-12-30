//go:build !windows

package app_test

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/app"
	"github.com/Dimon94/kitmesh/internal/discovery"
	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
	"github.com/Dimon94/kitmesh/internal/registry"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func batch1RegistryBytes(t *testing.T, l p.Locations) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(support(l), "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func batch1InstallPersonal(t *testing.T, l p.Locations, name string, levels map[p.Host]p.ExposureLevel) (*app.App, p.Skill, p.Original) {
	t.Helper()
	dir := filepath.Join(l.Home, name)
	testkit.Write(t, filepath.Join(dir, "SKILL.md"), skill(name))
	a := app.Open(l)
	a.PreviewSource(dir)
	a.SelectInstall([]p.SkillID{a.Model().Preview.Candidates[0].ID}, levels)
	a.ConfirmInstall(a.Model().Preview.Review.ID)
	a.CancelPreview()
	m := a.Model()
	i := slices.IndexFunc(m.Catalog.Skills, func(s p.Skill) bool { return s.Dir == p.CanonicalPath(dir) })
	j := slices.IndexFunc(m.Records.Originals, func(o p.Original) bool { return o.Path == p.CanonicalPath(dir) })
	if i < 0 || j < 0 {
		t.Fatalf("安装后缺少个人原件：%s %+v %+v", dir, m.Catalog.Skills, m.Records.Originals)
	}
	return a, m.Catalog.Skills[i], m.Records.Originals[j]
}

// S2：空根、不可写与失效宿主均拒绝改档并说明位置，恢复后只读重查仅刷新资格。
func TestBatch1S2UnqualifiedAndReadOnlyRecovery(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 忽略目录只读权限")
	}
	l := testkit.New(t)
	testkit.SourceHosts(t, l, "codex", "pi", "antigravity")
	a, sk, orig := batch1InstallPersonal(t, l, "alpha", map[p.Host]p.ExposureLevel{
		p.Codex:       p.Direct,
		p.Pi:          p.Direct,
		p.Antigravity: p.Direct,
	})

	// 空根：只有空目录与旧偏好，无 claude 可执行程序。
	claudeRoot := filepath.Join(l.Home, ".claude", "skills")
	if err := os.MkdirAll(claudeRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	prefPath := filepath.Join(support(l), "remembered-source-hosts.json")
	testkit.Write(t, prefPath, `{"hosts":["claude","codex","pi","antigravity"]}`)

	// 失效 1：Pi 专属根为悬空符号链接。
	piRoot := filepath.Join(l.Home, ".pi", "agent", "skills")
	if err := os.RemoveAll(piRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(l.Home, "gone"), piRoot); err != nil {
		t.Fatal(err)
	}

	// 失效 2：Codex 程序失去执行权限。
	codexBin := filepath.Join(l.Home, "bin", "codex")
	if err := os.Chmod(codexBin, 0o644); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(codexBin, 0o755)

	// 不可写：Antigravity 专属根只读。
	agRoot := filepath.Join(l.Home, ".gemini", "config", "skills")
	if err := os.Chmod(agRoot, 0o555); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(agRoot, 0o755)

	beforeReg := batch1RegistryBytes(t, l)
	a.Rescan()

	wantPath := map[p.Host]string{
		p.Claude:      claudeRoot,
		p.Pi:          piRoot,
		p.Codex:       codexBin,
		p.Antigravity: agRoot,
	}
	for host, expectedPath := range wantPath {
		review, err := a.PreviewExposure([]p.Selection{{
			Location: p.Location{RowID: sk.RowID, Dir: sk.Dir, DirectoryID: sk.DirectoryID},
			ID:       sk.ID,
			Original: orig,
			Host:     host,
			Level:    p.ManualOnly,
		}})
		if err != nil {
			t.Fatalf("%s 预览不应返回顶层错误：%v", host, err)
		}
		if len(review.Targets) != 0 || len(review.Skipped) != 1 {
			t.Fatalf("%s 不合格宿主应拒绝确认：targets=%+v skipped=%+v", host, review.Targets, review.Skipped)
		}
		if review.Skipped[0].Path != expectedPath || review.Skipped[0].Reason == "" {
			t.Fatalf("%s 拒绝位置或原因不符：got=%+v wantPath=%s", host, review.Skipped[0], expectedPath)
		}
	}

	a.InspectSurface(p.SurfaceScope{})
	blocked := a.Model().Inspection.Report.Blocked
	for host, expectedPath := range wantPath {
		i := slices.IndexFunc(blocked, func(b p.BlockedHost) bool { return b.Host == host })
		if i < 0 || blocked[i].Path != expectedPath || blocked[i].Reason == "" {
			t.Fatalf("只读核对缺少 %s 的受限位置 %s：%+v", host, expectedPath, blocked)
		}
	}
	if !bytes.Equal(beforeReg, batch1RegistryBytes(t, l)) {
		t.Fatal("拒绝改档与只读核对改写了登记")
	}

	// 恢复全部宿主条件，仅做只读重查，验证只刷新资格而不写登记、不建缺省目录。
	if err := os.Remove(piRoot); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(codexBin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(agRoot, 0o755); err != nil {
		t.Fatal(err)
	}
	claudeBin := filepath.Join(l.Home, "bin", "claude")
	testkit.Write(t, claudeBin, "#!/bin/sh\n")
	if err := os.Chmod(claudeBin, 0o755); err != nil {
		t.Fatal(err)
	}

	a.Rescan()
	if !bytes.Equal(beforeReg, batch1RegistryBytes(t, l)) {
		t.Fatal("恢复后只读重扫改写了登记")
	}
	if _, err := os.Lstat(piRoot); !os.IsNotExist(err) {
		t.Fatalf("只读重扫不应重建 Pi 目录：%v", err)
	}
	if data, err := os.ReadFile(prefPath); err != nil || string(data) != `{"hosts":["claude","codex","pi","antigravity"]}` {
		t.Fatalf("只读重扫改写了偏好：%q %v", data, err)
	}
	avail, stillBlocked := hostprofile.InstallOptions(l)
	if len(avail) != 4 || len(stillBlocked) != 0 {
		t.Fatalf("恢复后四宿主应全部具备资格：avail=%+v blocked=%+v", avail, stillBlocked)
	}
	for _, host := range []p.Host{p.Claude, p.Codex, p.Pi, p.Antigravity} {
		review, err := a.PreviewExposure([]p.Selection{{
			Location: p.Location{RowID: sk.RowID, Dir: sk.Dir, DirectoryID: sk.DirectoryID},
			ID:       sk.ID,
			Original: orig,
			Host:     host,
			Level:    p.ManualOnly,
		}})
		if err != nil || len(review.Targets) != 1 || len(review.Skipped) != 0 {
			t.Fatalf("恢复后 %s 应可预览确认：err=%v review=%+v", host, err, review)
		}
	}
}

// S11：Codex 项目仅允许两档，拒绝不支持档位与另两宿主，配置在预览后漂移时拒绝覆盖且不重试。
func TestBatch1S11CodexProjectConfigDriftAndRejection(t *testing.T) {
	l := testkit.New(t)
	root := filepath.Join(l.Home, "proj-a")
	alphaDir := filepath.Join(root, ".agents", "skills", "alpha")
	deployDir := filepath.Join(root, ".claude", "skills", "deploy")
	testkit.Write(t, filepath.Join(alphaDir, "SKILL.md"), skill("alpha"))
	testkit.Write(t, filepath.Join(deployDir, "SKILL.md"), skill("deploy"))
	testkit.Repository(t, root, "")
	testkit.SourceHosts(t, l, "codex", "claude", "antigravity")

	configPath := filepath.Join(l.Home, ".codex", "config.toml")
	alphaMD := filepath.Join(alphaDir, "SKILL.md")
	initialConfig := "# 用户说明\nmodel = \"gpt-5\"\n\n[projects." + strconv.Quote(root) + "]\ntrust_level = \"trusted\"\n\n" +
		"[mcp_servers.docs]\ncommand = \"docs-mcp\"\n"
	testkit.Write(t, configPath, initialConfig)

	a := app.Open(l)
	if err := a.AddProject(root); err != nil {
		t.Fatal(err)
	}
	beforeReg := batch1RegistryBytes(t, l)

	// 拒绝不支持档位和另两宿主项目操作。
	for _, bad := range []p.Selection{
		{Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(alphaDir)}, Host: p.Codex, Level: p.Indexed},
		{Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(alphaDir)}, Host: p.Codex, Level: p.ManualOnly},
		{Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(deployDir)}, Host: p.Claude, Level: p.Disabled},
		{Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(alphaDir)}, Host: p.Antigravity, Level: p.Disabled},
	} {
		if _, err := a.PreviewExposure([]p.Selection{bad}); err == nil {
			t.Fatalf("应拒绝不支持的项目调档组合：%+v", bad)
		}
	}
	if !bytes.Equal(beforeReg, batch1RegistryBytes(t, l)) {
		t.Fatal("拒绝不支持项目操作后登记发生变化")
	}

	// 预览 Codex 停用，随后在确认前外部改写 config.toml（配置漂移）。
	sel := []p.Selection{{
		Location: p.Location{Workspace: p.CanonicalPath(root), Dir: p.CanonicalPath(alphaDir)},
		Host:     p.Codex,
		Level:    p.Disabled,
	}}
	review, err := a.PreviewExposure(sel)
	if err != nil || len(review.Targets) != 1 {
		t.Fatalf("预览 Codex 项目停用失败：%v %+v", err, review)
	}

	driftedConfig := initialConfig + "\n[mcp_servers.added]\ncommand = \"added-mcp\"\n"
	testkit.Write(t, configPath, driftedConfig)

	if err := a.ConfirmExposure(review); err == nil || !strings.Contains(err.Error(), configPath) {
		t.Fatalf("配置在预览后漂移，确认应拒绝并指出配置路径：err=%v", err)
	}
	if got, err := os.ReadFile(configPath); err != nil || string(got) != driftedConfig {
		t.Fatalf("配置漂移后不应覆盖外部修改：err=%v got=%q", err, string(got))
	}
	if !bytes.Equal(beforeReg, batch1RegistryBytes(t, l)) || len(a.Model().Records.ProjectClaims) != 0 {
		t.Fatalf("配置漂移后不应提交项目例外：%v", a.Model().Records.ProjectClaims)
	}

	// 重新核对并确认停用，保留原有与外部新增的全部配置段落。
	fresh, err := a.PreviewExposure(sel)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ConfirmExposure(fresh); err != nil {
		t.Fatalf("重新核对后确认停用失败：%v", err)
	}
	afterDisable, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# 用户说明", `model = "gpt-5"`, `[mcp_servers.docs]`, `[mcp_servers.added]`, strconv.Quote(alphaMD), `enabled = false`} {
		if !strings.Contains(string(afterDisable), want) {
			t.Fatalf("停用后缺少保留项或停用项 %q：\n%s", want, string(afterDisable))
		}
	}
	if claims := a.Model().Records.ProjectClaims; len(claims) != 1 || claims[0].Host != p.Codex || claims[0].Level != p.Disabled {
		t.Fatalf("停用后项目例外错误：%+v", claims)
	}

	// 恢复常驻自动，保留用户及外部新增内容并撤除项目例外。
	sel[0].Level = p.Direct
	restore, err := a.PreviewExposure(sel)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ConfirmExposure(restore); err != nil {
		t.Fatalf("恢复常驻失败：%v", err)
	}
	afterRestore, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterRestore) != driftedConfig {
		t.Fatalf("恢复后应逐字节还原漂移后的配置：\ngot:\n%s\nwant:\n%s", string(afterRestore), driftedConfig)
	}
	if len(a.Model().Records.ProjectClaims) != 0 {
		t.Fatalf("恢复常驻后应清空项目例外：%+v", a.Model().Records.ProjectClaims)
	}
}

func batch1UpdateFixture(t *testing.T, flagPath string) (testkit.Update, p.CanonicalPath, string) {
	t.Helper()
	x := testkit.NewUpdate(t)
	testkit.Git(t, x.CopyRemote, "config", "uploadpack.allowFilter", "true")
	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}

	// 新增独立受管 Git 检出 A：Codex 按需、Pi 停用。
	remoteA := filepath.Join(x.Home, "managed-a-remote")
	skillA := filepath.Join(remoteA, "managed-a", "SKILL.md")
	testkit.Write(t, skillA, "---\nname: managed-a\ndescription: v1\n---\n旧版 A\n")
	testkit.Repository(t, remoteA, "")
	rootA := p.CanonicalPath(filepath.Join(x.ConfigDir, "com.dimon.kitmesh", "Sources", "A1111111-1111-4111-8111-111111111111"))
	testkit.Git(t, x.Home, "clone", "-q", remoteA, string(rootA))
	testkit.Git(t, string(rootA), "remote", "set-url", "origin", "https://example.invalid/demo/manageda.git")

	entrySkill := filepath.Join(x.Home, ".codex", "skills", "managed-a", "SKILL.md")
	bin := t.TempDir()
	wrapper := filepath.Join(bin, "git")
	testkit.Write(t, wrapper, fmt.Sprintf(`#!/bin/sh
export GIT_ALLOW_PROTOCOL=file
"%s" \
  -c "url.file://%s.insteadOf=https://example.invalid/Demo/Repo.git" \
  -c "url.file://%s.insteadOf=https://github.com/Demo/Tools.git" \
  -c "url.file://%s.insteadOf=https://example.invalid/demo/manageda.git" "$@"
rc=$?
if [ $rc -eq 0 ] && [ -n "%s" ] && [ -f "%s" ]; then
  case " $* " in
    *" merge "*|*" pull "*|*" checkout "*) printf -- '---\nname: managed-a\ndescription: v1\n---\n手改\n' > "%s" ;;
  esac
fi
exit $rc
`, realGit, x.Remote, x.CopyRemote, remoteA, flagPath, flagPath, entrySkill))
	if err := os.Chmod(wrapper, 0o755); err != nil {
		t.Fatal(err)
	}
	piBin := filepath.Join(bin, "pi")
	testkit.Write(t, piBin, "#!/bin/sh\n")
	if err := os.Chmod(piBin, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	reg := registry.New(x.Locations)
	proj := projection.New(x.Locations, x.Helper)
	records, err := reg.Load()
	if err != nil {
		t.Fatal(err)
	}
	origA, err := discovery.OriginalAt(p.CanonicalPath(filepath.Join(string(rootA), "managed-a")))
	if err != nil {
		t.Fatal(err)
	}
	idA := p.SkillID{Source: "example.invalid/demo/manageda", RelativeDir: "managed-a"}
	installItems := []p.Registration{
		{
			Original: origA,
			Install: &p.FirstInstall{
				Root:    rootA,
				ID:      idA,
				Slug:    "managed-a",
				Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed, p.Pi: p.ManualOnly},
			},
		},
		{
			Original: x.Original,
			Install: &p.FirstInstall{
				Root:    x.Original.Path,
				ID:      records.Managed[0].ID,
				Slug:    "probe",
				Targets: map[p.Host]p.ExposureLevel{p.Codex: p.Indexed},
			},
		},
	}
	impact, err := proj.PreviewInstallation(installItems, p.Catalog{}, records)
	if err != nil {
		t.Fatal(err)
	}
	records, err = reg.Commit(registry.RegisterOriginals(installItems[:1]))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range proj.Install(impact, records) {
		if b.Entry != p.Verified || len(b.Issues) > 0 {
			t.Fatalf("初始安装未核实：%+v", b)
		}
	}
	// 通过公开入口将 Pi 停用，形成停用事实。
	setupApp := app.Open(x.Locations)
	dirA := p.CanonicalPath(filepath.Join(string(rootA), "managed-a"))
	si := slices.IndexFunc(setupApp.Model().Catalog.Skills, func(s p.Skill) bool { return s.Dir == dirA })
	if si < 0 {
		t.Fatalf("缺少受管技能 A：%s", dirA)
	}
	skA := setupApp.Model().Catalog.Skills[si]
	disableRev, err := setupApp.PreviewExposure([]p.Selection{{
		Location: p.Location{RowID: skA.RowID, Dir: skA.Dir, DirectoryID: skA.DirectoryID},
		ID:       skA.ID,
		Original: origA,
		Host:     p.Pi,
		Level:    p.Disabled,
	}})
	if err != nil || len(disableRev.Targets) != 1 {
		t.Fatalf("预览停用 Pi 失败：%v %+v", err, disableRev)
	}
	if err := setupApp.ConfirmExposure(disableRev); err != nil {
		t.Fatalf("停用 Pi 失败：%v", err)
	}

	// 推进 A 的远端提交。
	testkit.Write(t, skillA, "---\nname: managed-a\ndescription: v2\n---\n新版 A\n")
	testkit.Git(t, remoteA, "commit", "-qam", "v2")
	newTipA := strings.TrimSpace(testkit.Git(t, remoteA, "rev-parse", "HEAD"))
	return x, rootA, newTipA
}

// S21：成功更新集合（A + 受管副本）限定批末一次刷新，保留未选/失败项与未知索引行，
// 刷新失败不改变 Git 成功结论，更新后只读复核 M09 资格与停用事实且不分发。
func TestBatch1S21UpdateScopedRefreshAndM09ReadOnlyRecheck(t *testing.T) {
	t.Run("成功集合限定刷新与M09只读复核不分发", func(t *testing.T) {
		x, rootA, newTipA := batch1UpdateFixture(t, "")
		catalogPath := filepath.Join(x.Home, ".codex", "skills", "kitmesh-skill-index", "catalog.tsv")

		headFirstBefore := strings.TrimSpace(testkit.Git(t, string(x.First.Root), "rev-parse", "HEAD"))
		headSecondBefore := strings.TrimSpace(testkit.Git(t, string(x.Second.Root), "rev-parse", "HEAD"))

		a := app.Open(x.Locations)
		a.WindowOpened()
		a.ReviewUpdates(p.UpdateSelection{
			Roots:     []p.CanonicalPath{rootA, x.Second.Root},
			Originals: []p.CanonicalPath{x.Original.Path},
		})
		rev := a.Model().Updates.Review
		if rev.ID == "" || len(rev.Roots) != 2 || len(rev.Originals) != 1 {
			t.Fatalf("更新预览范围不符：%+v", rev)
		}
		// 令 B（x.Second）因 index.lock 失败，A 和受管副本成功。
		testkit.Write(t, filepath.Join(string(x.Second.Root), ".git", "index.lock"), "lock")
		a.ConfirmUpdates(rev.ID)

		results := a.Model().Updates.Results
		var refreshCount int
		var refresh p.Result
		var aResult, bResult, copyResult *p.Result
		for i := range results {
			r := &results[i]
			switch {
			case r.Stage == p.UpdateRefresh:
				refreshCount++
				refresh = *r
			case r.Path == rootA:
				aResult = r
			case r.Path == x.Second.Root:
				bResult = r
			case r.Path == x.Original.Path:
				copyResult = r
			}
		}
		if refreshCount != 1 || refresh.Outcome != p.UpdateSuccess || len(refresh.Readbacks) != 2 {
			t.Fatalf("应仅对 A 与受管副本做一次批末刷新：count=%d refresh=%+v all=%+v", refreshCount, refresh, results)
		}
		if aResult == nil || aResult.Outcome != p.UpdateSuccess || bResult == nil || bResult.FailureReason != p.LockBusy || copyResult == nil || copyResult.Outcome != p.UpdateSuccess {
			t.Fatalf("逐项结果不符：a=%+v b=%+v copy=%+v", aResult, bResult, copyResult)
		}
		if got := strings.TrimSpace(testkit.Git(t, string(rootA), "rev-parse", "HEAD")); got != newTipA {
			t.Fatalf("A 未更新到新提交：got=%s want=%s", got, newTipA)
		}
		if got := strings.TrimSpace(testkit.Git(t, string(x.First.Root), "rev-parse", "HEAD")); got != headFirstBefore {
			t.Fatalf("未选检出被改动：got=%s want=%s", got, headFirstBefore)
		}
		if got := strings.TrimSpace(testkit.Git(t, string(x.Second.Root), "rev-parse", "HEAD")); got != headSecondBefore {
			t.Fatalf("失败检出 B 被改动：got=%s want=%s", got, headSecondBefore)
		}
		// 停用宿主 Pi 不得被分发入口。
		if _, err := os.Stat(filepath.Join(x.Home, ".pi", "agent", "skills", "managed-a")); !os.IsNotExist(err) {
			t.Fatalf("停用的 Pi 不应被分发入口：%v", err)
		}
		// 刷新后 A 与受管副本的索引描述均已更新。
		afterCatalog, err := os.ReadFile(catalogPath)
		if err != nil || !strings.Contains(string(afterCatalog), "v2") || !strings.Contains(string(afterCatalog), "probe") {
			t.Fatalf("更新刷新未更新成功集合索引：err=%v catalog=%q", err, string(afterCatalog))
		}

		// M09 资格与停用事实只读复核，不发起分发、不改登记与宿主目录。
		regBefore := batch1RegistryBytes(t, x.Locations)
		a.InspectSurface(p.SurfaceScope{})
		m := a.Model()
		if m.ByRoot[rootA].Facts.Head != newTipA || m.ByRoot[rootA].State != p.UpToDate {
			t.Fatalf("更新后 M09 资格事实未刷新：%+v", m.ByRoot[rootA])
		}
		dirA := filepath.Join(string(rootA), "managed-a")
		piHost := surfaceHost(t, m.Inspection.Report, dirA, p.Pi)
		codexHost := surfaceHost(t, m.Inspection.Report, dirA, p.Codex)
		if piHost.Expected != p.Disabled || codexHost.Expected != p.Indexed {
			t.Fatalf("M09 停用/启用事实不符：pi=%+v codex=%+v", piHost, codexHost)
		}
		if _, err := os.Stat(filepath.Join(x.Home, ".pi", "agent", "skills", "managed-a")); !os.IsNotExist(err) {
			t.Fatalf("只读复核向停用宿主分发了入口：%v", err)
		}
		if !bytes.Equal(regBefore, batch1RegistryBytes(t, x.Locations)) {
			t.Fatal("M09 只读复核改写了登记")
		}
	})

	t.Run("刷新失败不改变Git成功结论", func(t *testing.T) {
		flag := filepath.Join(t.TempDir(), "break-refresh")
		// 在 git 更新成功后模拟用户手改 Codex 入口，使批末刷新拒写报错，但 Git 成功结论与手改内容均保持。
		x, rootA, newTipA := batch1UpdateFixture(t, flag)
		entrySkill := filepath.Join(x.Home, ".codex", "skills", "managed-a", "SKILL.md")

		a := app.Open(x.Locations)
		a.WindowOpened()
		a.ReviewUpdates(p.UpdateSelection{Roots: []p.CanonicalPath{rootA}})
		rev := a.Model().Updates.Review
		if rev.ID == "" || len(rev.Roots) != 1 {
			t.Fatalf("预览 A 失败：%+v", rev)
		}
		testkit.Write(t, flag, "1")

		a.ConfirmUpdates(rev.ID)
		results := a.Model().Updates.Results
		if len(results) != 2 {
			t.Fatalf("应包含 A 更新结果与批末刷新结果：%+v", results)
		}
		if results[0].Path != rootA || results[0].Outcome != p.UpdateSuccess {
			t.Fatalf("刷新失败不应改变 Git 更新成功结论：%+v", results[0])
		}
		if results[1].Stage != p.UpdateRefresh || results[1].Outcome != p.UpdateFailed || len(results[1].Readbacks) == 0 || len(results[1].Readbacks[0].Issues) == 0 {
			t.Fatalf("批末刷新应显式报错并附位置原因：%+v", results[1])
		}
		if got, err := os.ReadFile(entrySkill); err != nil || !strings.Contains(string(got), "手改") {
			t.Fatalf("批末刷新不应覆盖手改入口：err=%v got=%q", err, string(got))
		}
		if got := strings.TrimSpace(testkit.Git(t, string(rootA), "rev-parse", "HEAD")); got != newTipA {
			t.Fatalf("Git 提交不应因刷新失败回退：got=%s want=%s", got, newTipA)
		}
		if m := a.Model(); m.ByRoot[rootA].Facts.Head != newTipA || m.ByRoot[rootA].State != p.UpToDate {
			t.Fatalf("M09 Git 状态应保持最新：%+v", m.ByRoot[rootA])
		}
	})
}
