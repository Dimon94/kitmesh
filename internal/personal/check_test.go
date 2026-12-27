package personal_test

import (
	"context"

	p "github.com/Dimon94/kitmesh/internal/personal"
)

var (
	_ func(context.Context, p.Checkout) (p.Facts, error)                             = p.Inspect(nil)
	_ func(context.Context, p.Target) error                                          = p.Fetch(nil)
	_ func(context.Context, string) (p.History, error)                               = p.ReadHistory(nil)
	_ func(p.Checkout, p.Facts, *p.Observation) p.Assessment                         = p.Evaluate(nil)
	_ func(p.ScanOutcome, p.Catalog, map[p.CanonicalPath]p.Assessment) []p.Candidate = p.Candidates(nil)
	_ func([]p.ManagedSkill, p.LocalEvidence, p.History) []p.CopyAssessment          = p.CompareCopies(nil)
	_ func(context.Context, p.Scope, func(p.Event))                                  = p.Check(nil)
	_ func(p.Summary) error                                                          = p.RecordCheckRun(nil)
)
