package projection_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/testkit"
)

func TestExposureS18Sample(t *testing.T) {
	parent, artifact := os.Getenv("KITMESH_256_EVIDENCE"), os.Getenv("KITMESH_254_SEARCH")
	if parent == "" || artifact == "" {
		t.Skip("设定隔离证据目录及 #194 已构建查询工具")
	}
	sample, err := os.MkdirTemp(parent, "s18-")
	if err != nil {
		t.Fatal(err)
	}
	type artifactRow struct {
		Host                             p.Host
		Level                            p.ExposureLevel
		Path, Original, Resource, Bypass string
	}
	type surfaceSample struct {
		Home, ConfigDir string
		Mode            p.IndexMode
		Entries         []artifactRow
	}
	var manifest []surfaceSample
	helper, search := "kitmesh-skill-search", "search"
	if runtime.GOOS == "windows" {
		helper, search = helper+".exe", search+".exe"
	}
	for _, mode := range []p.IndexMode{p.IndexCatalog, p.IndexCLITop5} {
		loc := p.Locations{Home: filepath.Join(sample, mode, "home"), ConfigDir: filepath.Join(sample, mode, "config")}
		f := newFixture(t, loc, filepath.Join(loc.Home, "app", helper), "claude", "codex", "pi", "antigravity")
		symlink(t, artifact, filepath.Join(loc.Home, "app", helper))
		set := surfaceSample{Home: loc.Home, ConfigDir: loc.ConfigDir, Mode: mode}
		for _, host := range []p.Host{p.Claude, p.Codex, p.Pi, p.Antigravity} {
			var registrations []p.Registration
			for _, label := range []string{"direct", "probe", "manual", "off", "bypass"} {
				level := map[string]p.ExposureLevel{"probe": p.Indexed, "manual": p.ManualOnly}[label]
				if level == "" {
					level = p.Direct
				}
				name := label + "-" + string(host)
				item := f.local("sources/"+name, m06Body(name, "S18 "+name, "读取 resource.txt"), map[p.Host]p.ExposureLevel{host: level})
				testkit.Write(t, filepath.Join(string(item.Original.Path), "resource.txt"), "S18 独有资源 "+name+"\n")
				registrations = append(registrations, item)
			}
			for _, r := range f.finish(f.preview(registrations...), registrations...) {
				verified(t, r)
			}
			f.exitSurface(p.DisableExposure, f.selection(registrations[3], host, p.Disabled))
			bypass := ""
			if host != p.Claude {
				bypass = filepath.Join(loc.Home, ".agents", "skills", "independent-"+string(host))
				symlink(t, string(registrations[4].Original.Path), bypass)
			}
			f.exitSurface(p.DisableExposure, f.selection(registrations[4], host, p.Disabled))
			if mode == p.IndexCLITop5 {
				if r := f.setSurfaceMode(host, p.SelectIndexMode, mode); r.Index != p.Verified {
					t.Fatalf("CLI 样本未核实 %+v", r)
				}
			}
			index := f.projector.InspectExpectedIndex(host, f.records)
			probe := filepath.Join(projectionDir(f, host, registrations[1]), "SKILL.md")
			if index.RowCount == nil || *index.RowCount != 1 || index.State != p.IndexReady {
				t.Fatalf("样本索引未核实 %+v", index)
			}
			if mode == p.IndexCLITop5 {
				cmd := exec.CommandContext(t.Context(), filepath.Join(index.Path, search), "probe")
				cmd.Dir = index.Path
				stderr := new(strings.Builder)
				cmd.Stderr = stderr
				out, err := cmd.Output()
				if err != nil || string(out) != probe+"\n" || stderr.Len() != 0 {
					t.Fatalf("生成目录查询失败 %q %q %v", out, stderr, err)
				}
				testkit.Write(t, filepath.Join(sample, mode, string(host), "stdout"), string(out))
				testkit.Write(t, filepath.Join(sample, mode, string(host), "stderr"), stderr.String())
				testkit.Write(t, filepath.Join(sample, mode, string(host), "exit"), "0\n")
			} else if !strings.Contains(read(t, filepath.Join(index.Path, "catalog.tsv")), "\t"+probe+"\n") {
				t.Fatalf("静态表缺少目标 %s", probe)
			}
			for i, level := range []p.ExposureLevel{p.Direct, p.Indexed, p.ManualOnly, p.Disabled, p.Disabled} {
				item := registrations[i]
				dir := projectionDir(f, host, item)
				r := f.projector.InspectDistribution(item.Install.ID, host, f.records)
				if r.Entry != p.Verified {
					t.Fatalf("同一登记读回不符 %+v", r)
				}
				row := artifactRow{Host: host, Level: level, Path: filepath.Join(dir, "SKILL.md"),
					Original: string(item.Original.Path), Resource: filepath.Join(dir, "resource.txt")}
				if level == p.Disabled {
					absent(t, dir)
				} else {
					equal(t, row.Resource, "S18 独有资源 "+item.Install.Slug+"\n")
				}
				if i == 4 && bypass != "" {
					linkTo(t, bypass, string(item.Original.Path))
					row.Bypass = bypass
				}
				set.Entries = append(set.Entries, row)
			}
		}
		manifest = append(manifest, set)
	}
	raw, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	testkit.Write(t, filepath.Join(sample, "paths.json"), string(raw)+"\n")
	t.Logf("S18 四档两模式隔离样本 %s", sample)
}
