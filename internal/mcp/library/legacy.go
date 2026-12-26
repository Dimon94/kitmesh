package library

import (
	"encoding/json"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/personal"
)

func legacyFlag(e *mcp.Entry, unverified bool) {
	if unverified && e.Hosts == nil {
		e.Hosts = map[mcp.AgentHost]mcp.HostStatus{personal.Claude: {Unverified: true}}
	}
}

func (r *record) UnmarshalJSON(raw []byte) error {
	type current record
	wire := struct {
		*current
		Ownership  mcp.Ownership
		Unverified bool
	}{current: (*current)(r)}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	legacyFlag(&r.Entry, wire.Unverified)
	if r.Personal == nil && (wire.Ownership != "" || r.Hosts[personal.Claude].Unverified) {
		r.Personal = map[mcp.AgentHost]placement{personal.Claude: {Name: r.Server.Name, Ownership: wire.Ownership}}
	}
	return nil
}

func (c *registrationChange) UnmarshalJSON(raw []byte) error {
	type current registrationChange
	type oldEntry struct {
		mcp.Entry
		Unverified bool
	}
	wire := struct {
		*current
		Before, After *oldEntry
	}{current: (*current)(c)}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	if wire.Before != nil {
		legacyFlag(&wire.Before.Entry, wire.Before.Unverified)
		c.Before = &wire.Before.Entry
	}
	if wire.After != nil {
		legacyFlag(&wire.After.Entry, wire.After.Unverified)
		c.After = &wire.After.Entry
	}
	return nil
}

func (p *intent) UnmarshalJSON(raw []byte) error {
	type current intent
	wire := struct {
		*current
		Target              mcp.PersonalTarget
		Delivered           bool
		ConfirmedNotWritten bool
		Problem             *mcp.Failure
	}{current: (*current)(p)}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return err
	}
	if p.Hosts == nil {
		p.Expected = p.Change.Before
		wire.Target.Host = personal.Claude
		wire.Target.Operation = p.Change.Operation
		item := &step{Target: wire.Target, Attempted: wire.Delivered, Problem: wire.Problem}
		if wire.ConfirmedNotWritten {
			item.Evidence = mcp.NotWritten
		}
		p.Hosts = map[mcp.AgentHost]*step{personal.Claude: item}
	}
	return nil
}
