package library

import (
	"crypto/rand"
	"maps"
	"slices"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/personal"
)

func (p *intent) id() string {
	if p.Change.Before != nil {
		return p.Change.Before.Server.ID
	}
	return p.Change.After.Server.ID
}

func (p *intent) matches(db *registry) bool {
	if p.Change.After != nil && !db.available(p.Change.After.Server) {
		return false
	}
	rec := db.find(p.id())
	if rec == nil {
		return p.Expected == nil
	}
	return sameEntry(&rec.Entry, p.Expected)
}

func planIntent(db *registry, change registrationChange) *intent {
	change.Operation = mcp.OperationID{ID: rand.Text()}
	p := &intent{Change: change, Expected: change.Before, Hosts: map[mcp.AgentHost]*step{}}
	for _, host := range hostOrder {
		before, after := wants(change.Before, host), wants(change.After, host)
		if connected(db.Route, host) {
			p.Grouped = p.Grouped || before || after
			continue
		}
		if !before && !after || before && after && sameHostDefinition(change.Before.Server.Definition, change.After.Server.Definition) {
			continue
		}
		var req mcp.PersonalTarget
		if before {
			rec := db.find(p.id())
			req = target(rec.Server, host, rec.Personal[host])
		} else {
			req = target(change.After.Server, host, placement{})
		}
		req.Operation = mcp.OperationID{ID: rand.Text()}
		p.Hosts[host] = &step{Target: req}
	}
	if len(p.Hosts) == 1 {
		for _, item := range p.Hosts {
			item.Target.Operation = change.Operation
		}
	}
	return p
}

func (p *intent) matchesResult(item *step, fact mcp.HostFact) bool {
	t, req := fact.Target, item.Target
	if t.Host != req.Host || t.ServerID != req.ServerID || t.Operation != req.Operation {
		return false
	}
	if wants(p.Change.After, t.Host) {
		return t.Name == p.Change.After.Server.Name && fact.State == mcp.Managed && t.Ownership != ""
	}
	return t.Name == req.Name && fact.State == mcp.Missing && t.Ownership == ""
}

func (l *library) deliver(db *registry, hosts []mcp.AgentHost, retry bool) (mcp.Snapshot, error) {
	p := db.Pending
	var first *mcp.Failure
	for _, host := range hosts {
		item := p.Hosts[host]
		if item == nil || item.Done {
			continue
		}
		if retry {
			item.Target.Operation.ID = rand.Text()
		}
		item.Attempted, item.Evidence, item.Problem = true, mcp.WriteUnknown, nil
		if f := l.store(db); f != nil {
			return l.failedStore(f)
		}

		var fact mcp.HostFact
		var err error
		if item.Target.Operation.RestoreOf != "" {
			fact, err = l.host.RestoreLastWrite(host, item.Target.Operation)
		} else {
			request := mcp.PersonalChange{Target: item.Target}
			if wants(p.Change.After, host) {
				desired := p.Change.After.Server
				desired.Notes, desired.Extra = "", nil
				request.Desired = &desired
			}
			fact, err = l.host.Apply(request)
		}
		switch {
		case err == nil && (fact.Evidence == mcp.Written || fact.Evidence == mcp.NotWritten) && p.matchesResult(item, fact):
			p.finished(db, host, fact)
		case err != nil && fact.Evidence == mcp.NotWritten && fact.Target == item.Target:
			item.Evidence, item.Problem = mcp.NotWritten, hostProblem(err)
		case err != nil:
			item.Problem = hostProblem(err)
		default:
			item.Problem = unverified()
		}
		if first == nil && item.Problem != nil {
			first = item.Problem
		}
		p.finalize(db)
		if f := l.store(db); f != nil {
			return l.failedStore(f)
		}
	}
	s, _ := l.snapshot(db)
	if first != nil {
		return s, first
	}
	return s, nil
}

func (p *intent) written() bool {
	for _, item := range p.Hosts {
		if item.Done && item.Evidence == mcp.Written {
			return true
		}
	}
	return false
}

func (p *intent) finished(db *registry, host mcp.AgentHost, fact mcp.HostFact) {
	item := p.Hosts[host]
	item.Done, item.Evidence, item.Problem = true, fact.Evidence, nil
	if fact.Evidence != mcp.Written {
		return
	}
	entry := p.Change.After
	if entry == nil {
		entry = p.Change.Before
	}
	rec := db.set(entry, p.id())
	if fact.State == mcp.Managed {
		if rec.Personal == nil {
			rec.Personal = map[mcp.AgentHost]placement{}
		}
		rec.Personal[host] = placement{Name: fact.Target.Name, Ownership: fact.Target.Ownership}
	} else {
		delete(rec.Personal, host)
	}
	for other, done := range p.Hosts {
		if done.Done && done.Evidence == mcp.WriteUnknown {
			p.markDispute(rec, other)
		}
	}
	p.remember(rec)
}

func (p *intent) remember(rec *record) {
	expected := rec.Entry
	p.Expected = &expected
}

func (p *intent) markDispute(rec *record, host mcp.AgentHost) {
	rec.Hosts = maps.Clone(rec.Hosts)
	if rec.Hosts == nil {
		rec.Hosts = map[mcp.AgentHost]mcp.HostStatus{}
	}
	rec.Hosts[host] = mcp.HostStatus{Unverified: true}
	rec.Server.Assignments = maps.Clone(rec.Server.Assignments)
	if p.Change.Before != nil {
		if _, assigned := p.Change.Before.Server.Assignments[host]; assigned {
			rec.Server.Assignments[host] = struct{}{}
		} else {
			delete(rec.Server.Assignments, host)
		}
	} else {
		delete(rec.Server.Assignments, host)
	}
	ref := placement{Name: p.Hosts[host].Target.Name}
	if wants(p.Change.After, host) && p.Change.After.Server.Name != ref.Name {
		ref.Alternate = p.Change.After.Server.Name
	}
	if rec.Personal == nil {
		rec.Personal = map[mcp.AgentHost]placement{}
	}
	rec.Personal[host] = ref
}

func (p *intent) finalize(db *registry) {
	disputed := false
	for _, item := range p.Hosts {
		if !item.Done {
			return
		}
		disputed = disputed || item.Evidence == mcp.WriteUnknown
	}
	switch {
	case disputed:
		db.LastWrite = nil
	case p.Change.Operation.RestoreOf != "" || p.written():
		if p.Change.After == nil {
			db.set(nil, p.id())
		}
		if p.Change.Operation.RestoreOf != "" || p.Grouped {
			db.LastWrite = nil
		} else {
			last := p.Change
			last.Targets = map[mcp.AgentHost]mcp.PersonalTarget{}
			for host, item := range p.Hosts {
				if item.Evidence == mcp.Written {
					last.Targets[host] = item.Target
				}
			}
			db.LastWrite = &last
		}
	default:
		db.set(p.Change.After, p.id())
	}
	db.Pending = nil
}

func (l *library) evidence(p *intent, item *step, valid bool) (mcp.Delivery, mcp.HostFact) {
	delivery := mcp.Delivery{Target: item.Target, Problem: item.Problem}
	fact := mcp.HostFact{Evidence: mcp.NotWritten}
	if item.Attempted && item.Evidence != mcp.NotWritten {
		var err error
		fact, err = l.host.Inspect(item.Target)
		switch {
		case fact.Evidence == mcp.NotWritten && fact.Target == item.Target:
		case err != nil:
			fact.Evidence, delivery.Problem = mcp.WriteUnknown, hostProblem(err)
		case fact.Evidence == mcp.Written && !valid:
			fact.Evidence, delivery.Problem = mcp.WriteUnknown, registrationChanged()
		case fact.Evidence != mcp.Written || !p.matchesResult(item, fact):
			fact.Evidence, delivery.Problem = mcp.WriteUnknown, unverified()
		}
	}
	delivery.Evidence = fact.Evidence
	switch fact.Evidence {
	case mcp.NotWritten:
		if valid {
			delivery.Actions = []mcp.ResolutionKind{mcp.Retry}
		}
		if delivery.Problem == nil {
			delivery.Problem = &mcp.Failure{Code: mcp.WriteFailed, Reason: "个人配置尚未写入。", Remedy: "请核对配置后重试。"}
		}
	case mcp.Written:
		delivery.Actions = []mcp.ResolutionKind{mcp.CompleteRegistration}
		delivery.Problem = &mcp.Failure{Code: mcp.WriteFailed, Reason: "个人配置已写入，资源库登记尚未完成。", Remedy: "请完成登记。"}
	default:
		delivery.Actions = []mcp.ResolutionKind{mcp.KeepHost}
		if delivery.Problem == nil {
			delivery.Problem = unverified()
		}
	}
	return delivery, fact
}

func (l *library) assess(db *registry) (*mcp.Pending, map[mcp.AgentHost]mcp.HostFact) {
	p := db.Pending
	view := &mcp.Pending{Change: mcp.RegistrationChange(p.Change), Hosts: map[mcp.AgentHost]mcp.Delivery{}}
	facts := map[mcp.AgentHost]mcp.HostFact{}
	valid := p.matches(db)
	cancel := valid && !p.Grouped
	for _, host := range hostOrder {
		item := p.Hosts[host]
		if item == nil {
			continue
		}
		if item.Done {
			cancel = cancel && item.Evidence == mcp.NotWritten
			continue
		}
		delivery, fact := l.evidence(p, item, valid)
		view.Hosts[host], facts[host] = delivery, fact
		cancel = cancel && delivery.Evidence == mcp.NotWritten
	}
	if cancel && l.originalMatches(p) {
		for host, delivery := range view.Hosts {
			delivery.Actions = append([]mcp.ResolutionKind{mcp.Cancel}, delivery.Actions...)
			view.Hosts[host] = delivery
		}
	}
	return view, facts
}

func (l *library) originalMatches(p *intent) bool {
	for _, item := range p.Hosts {
		req := item.Target
		if req.Ownership == "" {
			continue
		}
		req.Operation = mcp.OperationID{}
		fact, err := l.host.Inspect(req)
		if err != nil || fact.Target != req || fact.State != mcp.Managed {
			return false
		}
	}
	return true
}

func (l *library) Resolve(r mcp.Resolution) (mcp.Snapshot, error) {
	operations.Lock()
	defer operations.Unlock()
	lock, f := l.lockWriter(false)
	if f != nil {
		return mcp.Snapshot{}, f
	}
	defer lock.Close()
	db, f := l.load()
	if f != nil {
		return mcp.Snapshot{}, f
	}
	if r.Kind == mcp.Restore && db.Pending == nil && db.LastWrite != nil && db.LastWrite.Operation == r.Operation {
		return l.restore(db)
	}
	p := db.Pending
	if p == nil {
		return l.blocked(db, registrationChanged())
	}
	view, facts := l.assess(db)
	if r.Kind == mcp.Cancel && r.Operation == p.Change.Operation {
		for _, delivery := range view.Hosts {
			if slices.Contains(delivery.Actions, mcp.Cancel) {
				db.Pending = nil
				return l.flush(db, nil)
			}
		}
	}
	delivery, ok := view.Hosts[r.Host]
	if !ok || delivery.Target.Operation != r.Operation || !slices.Contains(delivery.Actions, r.Kind) {
		s, _ := l.snapshot(db)
		return s, registrationChanged()
	}
	switch r.Kind {
	case mcp.Retry:
		return l.deliver(db, []mcp.AgentHost{r.Host}, true)
	case mcp.CompleteRegistration:
		p.finished(db, r.Host, facts[r.Host])
	case mcp.KeepHost:
		item := p.Hosts[r.Host]
		item.Done, item.Evidence = true, mcp.WriteUnknown
		if rec := db.find(p.id()); rec != nil {
			p.markDispute(rec, r.Host)
			if !p.written() {
				rec.Version++
			}
			p.remember(rec)
		}
	default:
		return l.blocked(db, registrationChanged())
	}
	p.finalize(db)
	return l.flush(db, nil)
}

func (l *library) restore(db *registry) (mcp.Snapshot, error) {
	last := db.LastWrite
	p := &intent{
		Change:   registrationChange{Operation: mcp.OperationID{ID: rand.Text(), RestoreOf: last.Operation.ID}, Before: last.After, After: last.Before},
		Expected: last.After,
		Hosts:    map[mcp.AgentHost]*step{},
	}
	if !p.matches(db) {
		return l.blocked(db, registrationChanged())
	}
	for _, host := range hostOrder {
		_, participates := last.Targets[host]
		legacy := len(last.Targets) == 0 && host == personal.Claude
		if p.Change.Before != nil && p.Change.Before.Hosts[host].Unverified &&
			(participates || legacy || p.Change.After == nil || !p.Change.After.Hosts[host].Unverified) {
			return l.blocked(db, unverified())
		}
	}
	for _, host := range hostOrder {
		original, ok := last.Targets[host]
		if !ok {
			continue
		}
		probe := original
		probe.Operation = mcp.OperationID{RestoreOf: original.Operation.ID}
		fact, err := l.host.Inspect(probe)
		if err != nil {
			return l.blocked(db, hostProblem(err))
		}
		req := fact.Target
		if fact.Evidence != mcp.Written || req.Host != host || req.ServerID != p.id() || req.Operation != original.Operation {
			return l.blocked(db, unverified())
		}
		req.Operation = mcp.OperationID{ID: rand.Text(), RestoreOf: original.Operation.ID}
		p.Hosts[host] = &step{Target: req}
	}
	if len(last.Targets) == 0 {
		// 单宿主旧恢复槽仍由 Projection 在替换前核对其原归属和完整回执。
		var req mcp.PersonalTarget
		if rec := db.find(p.id()); rec != nil {
			req = target(rec.Server, personal.Claude, rec.Personal[personal.Claude])
		} else {
			req = target(last.Before.Server, personal.Claude, placement{})
		}
		req.Operation = p.Change.Operation
		p.Hosts[personal.Claude] = &step{Target: req}
	} else if len(p.Hosts) == 1 {
		for _, item := range p.Hosts {
			item.Target.Operation.ID = p.Change.Operation.ID
		}
	}
	db.Pending = p
	return l.deliver(db, hostOrder[:], false)
}
