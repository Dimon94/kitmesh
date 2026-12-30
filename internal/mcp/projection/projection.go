package projection

import (
	"crypto/sha256"
	"os"
	"path/filepath"
	"sync"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/personal"
)

var _ mcp.NewProjection = New
var locks sync.Map

type projections map[mcp.AgentHost]*projection

type projection struct {
	profile
	dir string
	mu  *sync.Mutex
	at  func(string)
}

func configured(home, variable string, parts ...string) string {
	if dir := os.Getenv(variable); dir != "" {
		return dir
	}
	return filepath.Join(append([]string{home}, parts...)...)
}

func New(loc personal.Locations) mcp.Projection {
	paths := map[mcp.AgentHost]string{
		personal.Claude:      filepath.Join(loc.Home, ".claude.json"),
		personal.Codex:       filepath.Join(configured(loc.Home, "CODEX_HOME", ".codex"), "config.toml"),
		personal.Pi:          filepath.Join(configured(loc.Home, "PI_CODING_AGENT_DIR", ".pi", "agent"), "mcp.json"),
		personal.Antigravity: filepath.Join(loc.Home, ".gemini", "config", "mcp_config.json"),
	}
	hosts := projections{}
	for host, path := range paths {
		dir := filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "projection")
		if host != personal.Claude {
			dir = filepath.Join(dir, string(host))
		}
		mu, _ := locks.LoadOrStore(path, &sync.Mutex{})
		hosts[host] = &projection{profile{host, path}, dir, mu.(*sync.Mutex), func(string) {}}
	}
	return hosts
}

func unsupported() *mcp.Failure {
	return &mcp.Failure{Code: mcp.TargetChanged, Reason: "请求与受支持的个人入口不匹配。", Remedy: "核对宿主和服务器后重新提交。"}
}

func (hosts projections) Inspect(t mcp.PersonalTarget) (mcp.HostFact, error) {
	p := hosts[t.Host]
	if p == nil {
		return mcp.HostFact{Target: t}, unsupported()
	}
	return p.Inspect(t)
}

func (hosts projections) Apply(c mcp.PersonalChange) (mcp.HostFact, error) {
	p := hosts[c.Target.Host]
	if p == nil {
		return mcp.HostFact{Target: c.Target, Evidence: mcp.NotWritten}, unsupported()
	}
	return p.Apply(c)
}

func (hosts projections) RestoreLastWrite(host mcp.AgentHost, op mcp.OperationID) (mcp.HostFact, error) {
	p := hosts[host]
	if p == nil {
		return mcp.HostFact{Target: mcp.PersonalTarget{Host: host, Operation: op}, Evidence: mcp.NotWritten}, unsupported()
	}
	return p.RestoreLastWrite(op)
}

func (p *projection) Inspect(target mcp.PersonalTarget) (mcp.HostFact, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	op := target.Operation
	if op.ID == "" && op.RestoreOf != "" {
		last, err := p.receipt()
		original := target
		original.Operation = mcp.OperationID{ID: op.RestoreOf}
		if err != nil || last.Request != original {
			return p.unknown(target)
		}
		_, _, fact, err := p.restoreSource(last)
		if err != nil {
			return mcp.HostFact{Target: target}, err
		}
		fact.Evidence = mcp.Written
		return fact, nil
	}
	if op.ID != "" {
		var phase stage
		if p.load("stage", &phase) == nil && p.sameScope(phase.Request.Host, phase.Path) && phase.stoppedBefore(target) {
			return mcp.HostFact{Target: target, Evidence: mcp.NotWritten}, nil
		}
		receipt, err := p.receipt()
		if err != nil || receipt.Request != target {
			return p.unknown(target)
		}
		return p.verify(receipt)
	}
	doc, err := p.read()
	if err != nil {
		return mcp.HostFact{Target: target}, err
	}
	return p.profile.Inspect(doc.raw, target)
}

func (p *projection) Apply(change mcp.PersonalChange) (mcp.HostFact, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	t, server := change.Target, change.Desired
	if t.ServerID == "" || t.Name == "" || t.Operation.ID == "" || t.Operation.RestoreOf != "" ||
		(server != nil && (server.ID != t.ServerID || server.Name == "")) {
		return mcp.HostFact{Target: t, Evidence: mcp.NotWritten}, unsupported()
	}
	doc, err := p.read()
	if err != nil {
		return p.stop(mcp.HostFact{Target: t}, err)
	}
	fact, result, next, err := p.profile.edit(doc.raw, change)
	if err != nil {
		return p.stop(fact, err)
	}
	if result == t {
		fact.Evidence = mcp.NotWritten
		return fact, nil
	}
	return p.commit(doc, fact, result, next)
}

func (p *projection) restoreSource(last receipt) (document, backup, mcp.HostFact, error) {
	return p.checkedSource(last, false)
}

// 用户确认断开后允许无关字段变化。单槽、入口归属及替换前文件核对仍然生效。
func (p *projection) checkedSource(last receipt, confirmedDisconnect bool) (document, backup, mcp.HostFact, error) {
	var slot backup
	if p.load("slot", &slot) != nil || slot.Operation != last.Request.Operation || sha256.Sum256(slot.encode()) != last.Original {
		f := &mcp.Failure{Code: mcp.BackupFailed, Path: p.dir, Reason: "无法核对上次写入的原件。", Remedy: "保留现场，重新载入资源库。"}
		return document{}, backup{}, mcp.HostFact{}, f
	}
	current, err := p.read()
	if err != nil {
		return document{}, backup{}, mcp.HostFact{}, err
	}
	if !confirmedDisconnect && !last.matches(current) {
		return document{}, backup{}, mcp.HostFact{}, p.changed()
	}
	fact, err := p.profile.Inspect(current.raw, last.Result)
	return current, slot, fact, err
}

func (p *projection) RestoreLastWrite(op mcp.OperationID) (mcp.HostFact, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	last, err := p.receipt()
	request := last.Result
	request.Host = p.host
	request.Operation = op
	fact := mcp.HostFact{Target: request}
	if err != nil || op.RestoreOf == "" || op.ID == "" || op.ID == op.RestoreOf || op.RestoreOf != last.Request.Operation.ID {
		return p.stop(fact, &mcp.Failure{Code: mcp.ReceiptFailed, Path: p.dir, Reason: "无法核对要恢复的上次写入。", Remedy: "保留现场，重新载入资源库。"})
	}
	current, slot, source, err := p.restoreSource(last)
	if err != nil {
		return p.stop(fact, err)
	}
	fact.State = source.State
	result := last.Request
	result.Operation = op
	return p.commit(current, fact, result, slot.Bytes)
}
