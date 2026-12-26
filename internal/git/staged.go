package git

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

type StagedCheckout struct {
	Facts       p.Facts
	checkout    p.Checkout
	destination p.CanonicalPath
	id          string
}

func (s StagedCheckout) Checkout() p.Checkout { return s.checkout }

// Destination 只提供确认前的预计位置。Retain 成功后才可登记。
func (s StagedCheckout) Destination() p.CanonicalPath { return s.destination }

func newStage(storage string, source p.SourceKey) (StagedCheckout, error) {
	parent := filepath.Join(storage, "SourcePreviews")
	if err := sourceDirectory(parent); err != nil {
		return StagedCheckout{}, err
	}
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	name := fmt.Sprintf("%X-%X-%X-%X-%X", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	path := filepath.Join(parent, name)
	if err := os.Mkdir(path, 0700); err != nil {
		return StagedCheckout{}, err
	}
	id, err := directoryID(path)
	if err != nil {
		return StagedCheckout{}, err
	}
	return StagedCheckout{
		checkout:    p.Checkout{Source: source, Root: p.CanonicalPath(path)},
		destination: p.CanonicalPath(filepath.Join(storage, "Sources", name)),
		id:          id,
	}, nil
}

func sourceDirectory(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("来源目录 %s 需要绝对路径，请核对应用支持目录", path)
	}
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if actual != path {
		return fmt.Errorf("来源目录 %s 已重定向，请核对实际位置 %s", path, actual)
	}
	return nil
}

func (s StagedCheckout) ownsStage() (bool, error) {
	if s.id == "" {
		return false, nil
	}
	path := string(s.checkout.Root)
	actual, err := filepath.EvalSymlinks(path)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil || actual != path {
		return false, err
	}
	id, err := directoryID(path)
	return id == s.id, err
}

func (s *StagedCheckout) Retain() (p.Checkout, error) {
	owned, err := s.ownsStage()
	if err != nil {
		return p.Checkout{}, err
	}
	if !owned {
		return p.Checkout{}, fmt.Errorf("暂存检出 %s 已变化，请重新预览", s.checkout.Root)
	}
	dst := string(s.destination)
	if err := sourceDirectory(filepath.Dir(dst)); err != nil {
		return p.Checkout{}, err
	}
	if err := renameExclusive(string(s.checkout.Root), dst); err != nil {
		return p.Checkout{}, fmt.Errorf("无法保留检出，请核对 %s 是否已被占用或不可写：%w", dst, err)
	}
	s.id = ""
	return p.Checkout{Source: s.checkout.Source, Root: s.destination}, nil
}

// Discard 不删除已保留的检出或在暂存路径上替换进来的目录。
func (s *StagedCheckout) Discard() error {
	owned, err := s.ownsStage()
	if !owned || err != nil {
		return err
	}
	if err := os.RemoveAll(string(s.checkout.Root)); err != nil {
		return err
	}
	s.id = ""
	return nil
}
