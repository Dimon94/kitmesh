package main

import (
	"bytes"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

type avatarStore struct {
	support string
	client  http.Client
	images  map[string]*ui.Signal[*ui.Bitmap]
}

func newAvatarStore(config string) *avatarStore {
	return &avatarStore{
		support: filepath.Join(config, "com.dimon.kitmesh"),
		images:  make(map[string]*ui.Signal[*ui.Bitmap]),
		client: http.Client{
			Timeout:   12 * time.Second,
			Transport: &http.Transport{ResponseHeaderTimeout: 8 * time.Second},
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > 1 || req.URL.Scheme != "https" || req.URL.Host != "avatars.githubusercontent.com" || req.URL.User != nil {
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
	}
}

var githubRepo = regexp.MustCompile(`^github\.com/([a-zA-Z0-9-]+)/[^/]+$`)

// 只认匿名导入后保留在 Sources 的检出。普通本地仓库的 origin 不能证明它公开。
func (a *avatarStore) owner(rows []member) string {
	for _, r := range rows {
		for _, checkout := range r.Checkouts {
			if checkout.Source != r.id.Source || filepath.Dir(string(checkout.Root)) != filepath.Join(a.support, "Sources") {
				continue
			}
			if m := githubRepo.FindStringSubmatch(string(checkout.Source)); m != nil {
				return strings.ToLower(m[1])
			}
		}
	}
	return ""
}

func (a *avatarStore) badge(rows []member) *ui.Signal[*ui.Bitmap] {
	owner := a.owner(rows)
	if owner == "" {
		return nil
	}
	if img := a.images[owner]; img != nil {
		return img
	}
	img := ui.NewSignal[*ui.Bitmap](nil)
	a.images[owner] = img
	ctx := ui.Current()
	go func() {
		bitmap := a.load(owner)
		ctx.Post(func() {
			if bitmap == nil {
				delete(a.images, owner)
				return
			}
			img.Set(bitmap)
		})
	}()
	return img
}

func decodeAvatar(data []byte) *ui.Bitmap {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width > 1024 || cfg.Height > 1024 {
		return nil
	}
	bitmap, _ := ui.DecodeBitmap(data)
	return bitmap
}

func (a *avatarStore) load(owner string) *ui.Bitmap {
	dir := filepath.Join(a.support, "avatar-cache")
	path := filepath.Join(dir, owner+".png")
	if info, err := os.Stat(path); err == nil {
		if age := time.Since(info.ModTime()); age >= 0 && age < 7*24*time.Hour {
			if cached, err := os.ReadFile(path); err == nil {
				if img := decodeAvatar(cached); img != nil {
					return img
				}
			}
		}
	}
	resp, err := a.client.Get("https://github.com/" + owner + ".png?size=64")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil
	}
	img := decodeAvatar(data)
	if img != nil {
		saveAvatar(dir, path, data)
	}
	return img
}

// 缓存不可写时仍展示本次取到的头像。
func saveAvatar(dir, path string, data []byte) {
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".avatar-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if f.Close() == nil && err == nil {
		_ = os.Rename(f.Name(), path)
	}
}
