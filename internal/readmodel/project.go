package readmodel

import (
	"cmp"

	p "github.com/Dimon94/kitmesh/internal/personal"
	"github.com/Dimon94/kitmesh/internal/projection"
)

type ProjectUse struct {
	Registered              p.ExposureLevel
	DirectoryID, MarkdownID p.FileID
	projection.ProjectConfig
}

func (u ProjectUse) Expected() p.ExposureLevel {
	return cmp.Or(u.Registered, p.Direct)
}

type ProjectUses map[projection.ProjectTarget]ProjectUse
