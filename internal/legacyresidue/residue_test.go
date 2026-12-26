package legacyresidue_test

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Dimon94/kitmesh/internal/legacyresidue"
	"github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

const (
	reefward   = ".pi/agent/extensions/reefward-visibility/index.ts"
	pagugu     = ".pi/agent/extensions/pagugu-visibility/index.ts"
	marker     = "export const REEFWARD_PI_EXTENSION_VERSION = \"1\";"
	oldMarker  = "const PAGUGU_PI_EXTENSION_VERSION = '23'\r\n"
	visibility = ".pi/agent/reefward/visibility.json"
	project    = "[[skills.config]] # kitmesh-project-skills\r\npath = 'demo'\r\n"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func tree(t *testing.T, roots ...string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, root := range roots {
		must(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			switch {
			case entry.IsDir():
				files[path] = "dir"
			case entry.Type()&fs.ModeSymlink != 0:
				target, err := os.Readlink(path)
				files[path] = "link:" + target
				return err
			default:
				b, err := os.ReadFile(path)
				files[path] = "file:" + string(b)
				return err
			}
			return nil
		}))
	}
	return files
}

func TestS1ReadOnly(t *testing.T) {
	l := testkit.New(t)
	check := func() {
		before := tree(t, l.Home, l.ConfigDir)
		for range 2 {
			if r := legacyresidue.Inspect(l.Home); !r.Empty() {
				t.Fatal(r)
			}
		}
		if !maps.Equal(before, tree(t, l.Home, l.ConfigDir)) {
			t.Fatal("检查改动了目录或文件")
		}
	}
	check()
	dir := filepath.Join(l.ConfigDir, "com.dimon.kitmesh")
	testkit.Write(t, filepath.Join(dir, "registry.json"), `{"schemaVersion":1,"projectScanRoots":[],"sourceMappings":{},"checkoutObservations":{}}`)
	testkit.Write(t, filepath.Join(dir, "Sources/demo/SKILL.md"), "原件")
	testkit.Write(t, filepath.Join(dir, "magpie-takeover-journal.json"), `{"skills":[]}`)
	testkit.Write(t, filepath.Join(l.Home, ".claude/settings.json"), "{}")
	check()
}

func TestS2RestrictedRegistryWithLegacyPi(t *testing.T) {
	l := testkit.New(t)
	script := filepath.Join(l.Home, reefward)
	testkit.Write(t, script, marker)
	for _, doc := range []string{"{", `{"schemaVersion":999}`} {
		testkit.Write(t, filepath.Join(l.ConfigDir, "com.dimon.kitmesh/registry.json"), doc)
		before := tree(t, l.Home, l.ConfigDir)
		r := legacyresidue.Inspect(l.Home)
		if len(r.VerifiedPiArtifacts) != 1 || r.VerifiedPiArtifacts[0].Path != script || !maps.Equal(before, tree(t, l.Home, l.ConfigDir)) {
			t.Fatal(r)
		}
	}
}

func TestS9RecheckPerHost(t *testing.T) {
	home := testkit.New(t).Home
	settings := filepath.Join(home, ".claude/settings.json")
	config := filepath.Join(home, ".codex/config.toml")
	backup := config + ".reefward-backup"
	unknown := filepath.Join(home, pagugu)
	testkit.Write(t, settings, `{"token":"private","skillOverrides":`)
	testkit.Write(t, config, project+" [[skills.config]] # legacy\r\n")
	testkit.Write(t, backup, "原备份")
	testkit.Write(t, unknown, "// "+oldMarker)
	read := func() legacyresidue.Report {
		before := tree(t, home)
		r := legacyresidue.Inspect(home)
		if !maps.Equal(before, tree(t, home)) {
			t.Fatal("检查改动了宿主目录")
		}
		return r
	}
	r := read()
	if len(r.Issues) != 1 || r.Issues[0].Host != personal.Claude || r.Issues[0].Path != settings || !strings.Contains(r.Issues[0].Recovery, "JSON") ||
		len(r.SharedConfigHints) != 2 || r.SharedConfigHints[0].Host != personal.Codex || r.SharedConfigHints[0].Path != config ||
		!strings.Contains(r.SharedConfigHints[0].Steps, "[[skills.config]]") || r.SharedConfigHints[1].Path != backup ||
		len(r.UnverifiedPi) != 1 || r.UnverifiedPi[0].Path != unknown || r.UnverifiedPi[0].Steps == "" || len(r.VerifiedPiArtifacts) != 0 {
		t.Fatal(r)
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		must(t, os.Chmod(settings, 0))
		r = legacyresidue.Inspect(home)
		must(t, os.Chmod(settings, 0600))
		if len(r.Issues) != 1 || !strings.Contains(r.Issues[0].Reason, "权限") || len(r.SharedConfigHints) != 2 {
			t.Fatal(r)
		}
	}
	testkit.Write(t, settings, `{"skillOverrides":{}}`)
	testkit.Write(t, config, "\xff")
	r = read()
	if len(r.Issues) != 1 || r.Issues[0].Path != config || !strings.Contains(r.Issues[0].Recovery, "UTF-8") ||
		len(r.SharedConfigHints) != 2 || !strings.Contains(r.SharedConfigHints[0].Steps, "skillOverrides") {
		t.Fatal(r)
	}
	must(t, os.Remove(settings))
	testkit.Write(t, config, project+"# [[skills.config]]\n")
	r = read()
	if len(r.Issues) != 0 || len(r.SharedConfigHints) != 1 || r.SharedConfigHints[0].Path != backup || len(r.UnverifiedPi) != 1 {
		t.Fatal(r)
	}
	must(t, os.Remove(backup))
	must(t, os.Remove(unknown))
	if r = read(); !r.Empty() {
		t.Fatal(r)
	}
	must(t, os.Mkdir(settings, 0755))
	if r = read(); r.Empty() || len(r.Issues) != 1 || r.Issues[0].Path != settings || r.Issues[0].Recovery == "" {
		t.Fatal(r)
	}
}

func TestS10UninstallExactFiles(t *testing.T) {
	for _, tc := range []struct{ owner, script, source string }{{"reefward", reefward, marker}, {"pagugu", pagugu, oldMarker}} {
		t.Run(tc.owner, func(t *testing.T) {
			home := testkit.New(t).Home
			script := filepath.Join(home, tc.script)
			config := filepath.Join(home, ".pi/agent", tc.owner, "visibility.json")
			files := []string{config, config + ".reefward-backup", config + ".reefward-backup-missing", script}
			for _, path := range files[:3] {
				testkit.Write(t, path, "{}")
			}
			testkit.Write(t, script, tc.source)
			if tc.owner == "reefward" {
				for rel, text := range map[string]string{
					pagugu: "/*\n" + oldMarker + "*/", visibility + ".reefward-backup-personal": "用户备份",
					visibility + ".reefward-backup-missing.old": "另存", ".pi/agent/extensions/reefward-visibility/user.txt": "用户文件",
					".claude/settings.json": `{"skillOverrides":{}}`, ".claude/settings.json.reefward-backup": "{}",
					".codex/agents/openai.yaml": "policy:\n  allow_implicit_invocation: false", ".codex/agents/openai.yaml.reefward-backup-missing": "",
					".codex/config.toml": "[[skills.config]]\n", ".codex/config.toml.reefward-backup": "model = 'test'",
				} {
					testkit.Write(t, filepath.Join(home, rel), text)
				}
			}
			want := tree(t, home)
			r := legacyresidue.Inspect(home)
			if !maps.Equal(want, tree(t, home)) || len(r.VerifiedPiArtifacts) != 4 {
				t.Fatal(r)
			}
			for i, a := range r.VerifiedPiArtifacts {
				if a.Path != files[i] || a.MarkerPath != script || a.Owner != tc.owner {
					t.Fatal(a)
				}
				delete(want, a.Path)
			}
			if tc.owner == "pagugu" {
				delete(want, filepath.Dir(config))
				delete(want, filepath.Dir(script))
			}
			slices.Reverse(r.VerifiedPiArtifacts)
			left, err := legacyresidue.UninstallLegacyPi(home, r.VerifiedPiArtifacts)
			must(t, err)
			if !maps.Equal(want, tree(t, home)) || len(left.VerifiedPiArtifacts) != 0 {
				t.Fatal(left, tree(t, home))
			}
			if tc.owner == "pagugu" {
				if !left.Empty() {
					t.Fatal(left)
				}
			} else if len(left.UnverifiedPi) != 1 || len(left.SharedConfigHints) != 6 || !slices.ContainsFunc(left.SharedConfigHints, func(h legacyresidue.Hint) bool { return strings.Contains(h.Steps, "allow_implicit_invocation") }) {
				t.Fatal(left)
			}
		})
	}
}

func TestS10UnverifiedScriptAndLinkedConfig(t *testing.T) {
	home := testkit.New(t).Home
	script, config := filepath.Join(home, reefward), filepath.Join(home, visibility)
	testkit.Write(t, script, oldMarker)
	testkit.Write(t, config, "用户配置")
	r := legacyresidue.Inspect(home)
	if len(r.VerifiedPiArtifacts) != 0 || len(r.UnverifiedPi) != 2 {
		t.Fatal(r)
	}
	testkit.Write(t, script, marker)
	link := config + ".reefward-backup"
	if err := os.Symlink(config+".old", link); err != nil {
		if runtime.GOOS == "windows" && errors.Is(err, fs.ErrPermission) {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	must(t, os.Rename(config, config+".old"))
	shown := legacyresidue.Inspect(home).VerifiedPiArtifacts
	if len(shown) != 1 || shown[0].Path != script {
		t.Fatal(shown)
	}
	want := tree(t, home)
	delete(want, script)
	delete(want, filepath.Dir(script))
	left, err := legacyresidue.UninstallLegacyPi(home, shown)
	must(t, err)
	if !maps.Equal(want, tree(t, home)) || len(left.UnverifiedPi) != 1 || left.UnverifiedPi[0].Path != link {
		t.Fatal(left)
	}
}

func TestS11ChangedMarkerAndNewOwner(t *testing.T) {
	home := testkit.New(t).Home
	script := filepath.Join(home, reefward)
	testkit.Write(t, script, marker)
	testkit.Write(t, filepath.Join(home, visibility), "{}")
	shown := legacyresidue.Inspect(home).VerifiedPiArtifacts
	target := filepath.Join(home, "elsewhere")
	must(t, os.Rename(filepath.Dir(script), target))
	if err := os.Symlink(target, filepath.Dir(script)); err != nil {
		if runtime.GOOS == "windows" && errors.Is(err, fs.ErrPermission) {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(home, pagugu), oldMarker)
	before := tree(t, home)
	left, err := legacyresidue.UninstallLegacyPi(home, shown)
	if err == nil || !strings.Contains(err.Error(), script) || len(left.VerifiedPiArtifacts) != 1 || left.VerifiedPiArtifacts[0].Path != filepath.Join(home, pagugu) ||
		len(left.UnverifiedPi) != 2 || !maps.Equal(before, tree(t, home)) {
		t.Fatal(left, err)
	}
}

func TestS11OnlyShownOwner(t *testing.T) {
	home := testkit.New(t).Home
	testkit.Write(t, filepath.Join(home, reefward), marker)
	shown := legacyresidue.Inspect(home).VerifiedPiArtifacts
	newScript := filepath.Join(home, pagugu)
	testkit.Write(t, newScript, oldMarker)
	left, err := legacyresidue.UninstallLegacyPi(home, shown)
	must(t, err)
	if len(left.VerifiedPiArtifacts) != 1 || left.VerifiedPiArtifacts[0].Path != newScript || tree(t, home)[newScript] != "file:"+oldMarker {
		t.Fatal(left)
	}
}

func TestS11NewBackupAndReplacedConfig(t *testing.T) {
	home := testkit.New(t).Home
	script, config := filepath.Join(home, reefward), filepath.Join(home, visibility)
	testkit.Write(t, script, marker)
	testkit.Write(t, config, "旧")
	shown := legacyresidue.Inspect(home).VerifiedPiArtifacts
	testkit.Write(t, config+".reefward-backup", "新的备份")
	before := tree(t, home)
	left, err := legacyresidue.UninstallLegacyPi(home, shown)
	if err == nil || len(left.VerifiedPiArtifacts) != 3 || !maps.Equal(before, tree(t, home)) {
		t.Fatal(left, err)
	}
	must(t, os.Rename(config, config+".old"))
	testkit.Write(t, config, "新的配置")
	before = tree(t, home)
	left, err = legacyresidue.UninstallLegacyPi(home, left.VerifiedPiArtifacts)
	if err == nil || len(left.VerifiedPiArtifacts) != 3 || !maps.Equal(before, tree(t, home)) {
		t.Fatal(left, err)
	}
	left, err = legacyresidue.UninstallLegacyPi(home, left.VerifiedPiArtifacts)
	must(t, err)
	if !left.Empty() || tree(t, home)[config+".old"] != "file:旧" {
		t.Fatal(left)
	}
}

func TestS11PermissionStopsBeforeMarker(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("需要非特权 POSIX 目录权限")
	}
	home := testkit.New(t).Home
	script, config := filepath.Join(home, pagugu), filepath.Join(home, ".pi/agent/pagugu/visibility.json")
	testkit.Write(t, filepath.Join(home, reefward), marker)
	testkit.Write(t, script, oldMarker)
	testkit.Write(t, config, "{}")
	shown := legacyresidue.Inspect(home).VerifiedPiArtifacts
	slices.Reverse(shown)
	must(t, os.Chmod(filepath.Dir(config), 0555))
	left, err := legacyresidue.UninstallLegacyPi(home, shown)
	must(t, os.Chmod(filepath.Dir(config), 0755))
	var failure *legacyresidue.UninstallError
	if !errors.As(err, &failure) || !errors.Is(err, fs.ErrPermission) || failure.Path != config ||
		!slices.Equal(failure.Removed, []string{filepath.Join(home, reefward)}) || len(left.VerifiedPiArtifacts) != 2 {
		t.Fatal(left, err)
	}
	after := tree(t, home)
	recheck := legacyresidue.Inspect(home)
	if after[script] != "file:"+oldMarker || after[config] != "file:{}" || len(recheck.VerifiedPiArtifacts) != 2 || !maps.Equal(after, tree(t, home)) {
		t.Fatal(recheck, after)
	}
	left, err = legacyresidue.UninstallLegacyPi(home, recheck.VerifiedPiArtifacts)
	must(t, err)
	if !left.Empty() {
		t.Fatal(left)
	}
}
