package app

import (
	"encoding/json/v2"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/Dimon94/kitmesh/internal/hostprofile"
	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
)

func (a *App) projector() *projection.Projection {
	binary, err := os.Executable()
	var helper string
	if err == nil {
		helper = filepath.Join(filepath.Dir(binary), "kitmesh-skill-search")
		if runtime.GOOS == "windows" {
			helper += ".exe"
		}
	}
	return projection.New(a.locations, helper)
}

func hostPreferences(l p.Locations) string {
	return filepath.Join(l.ConfigDir, "com.dimon.kitmesh", "remembered-source-hosts.json")
}

func (v *SourcePreview) initChoices(l p.Locations, retry *p.InstallTarget) {
	v.Profiles, v.BlockedHosts = hostprofile.InstallOptions(l)
	v.Selected = slices.Clone(v.Preselected)
	v.Retry = retry
	if retry != nil {
		v.Targets = map[p.Host]p.ExposureLevel{retry.Claim.Host: retry.Claim.Level}
		return
	}
	var remembered []p.Host
	data, err := os.ReadFile(hostPreferences(l))
	if err != nil || json.Unmarshal(data, &remembered) != nil {
		return
	}
	for _, profile := range v.Profiles {
		if slices.Contains(remembered, profile.Host) {
			if v.Targets == nil {
				v.Targets = make(map[p.Host]p.ExposureLevel)
			}
			v.Targets[profile.Host] = profile.Levels[0]
		}
	}
}

func rememberHosts(l p.Locations, targets map[p.Host]p.ExposureLevel) error {
	path := hostPreferences(l)
	data, err := json.Marshal(slices.Sorted(maps.Keys(targets)))
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), ".hosts-*")
	if err == nil {
		defer os.Remove(file.Name())
		_, err = file.Write(data)
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
		if err == nil {
			err = os.Rename(file.Name(), path)
		}
	}
	if err != nil {
		return fmt.Errorf("无法保存宿主偏好 %s。下次请重新选择宿主。%w", path, err)
	}
	return nil
}
