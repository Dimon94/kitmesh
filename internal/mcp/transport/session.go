package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

const (
	currentVersion = "2025-11-25"
	legacyVersion  = "2024-11-05"
	defaultTimeout = 30 * time.Second
)

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id,omitempty"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type wire interface {
	exchange(context.Context, rpcRequest) (json.RawMessage, error)
	// close 释放本地句柄，返回仍需确认的资源。
	close() []release
}

type session struct {
	passThroughErrors bool
	owner             context.Context
	cancel            context.CancelFunc
	wire              wire
	timeout           time.Duration
	turn              chan struct{}
	closeOnce         sync.Once
	nextID            int64
	tools             map[string]struct{}
	cleanup           *Cleanup
}

var referencePattern = regexp.MustCompile(`\$\{([a-zA-Z_][a-zA-Z0-9_]*)\}`)

func resolve(values map[string]string, lookup func(string) (string, bool)) (map[string]string, error) {
	result := make(map[string]string, len(values))
	for key, value := range values {
		var missing string
		result[key] = referencePattern.ReplaceAllStringFunc(value, func(reference string) string {
			if missing != "" {
				return ""
			}
			name := reference[2 : len(reference)-1]
			if lookup != nil {
				if resolved, ok := lookup(name); ok {
					return resolved
				}
			}
			missing = name
			return ""
		})
		if missing != "" {
			return nil, &Failure{Stage: StageLookup, Category: MissingVariable, Variable: missing, Remedy: "请提供此变量，再另开会话。"}
		}
	}
	return result, nil
}

// Open 接收已校验定义。变量查询仅用于本次执行，缺省会话操作时限为 30 秒。
func Open(ctx context.Context, d definition.Definition, lookup func(string) (string, bool)) (Session, error) {
	return open(ctx, d, lookup, true, nil)
}

type Opener func(context.Context, definition.Definition, func(string) (string, bool)) (Session, error)

// OpenRouted 只供共享路由使用。面板的 Open 仍强制隔离。
func OpenRouted(ctx context.Context, d definition.Definition, lookup func(string) (string, bool)) (Session, error) {
	return open(ctx, d, lookup, false, nil)
}

func open(ctx context.Context, d definition.Definition, lookup func(string) (string, bool), isolated bool, tokens TokenProvider) (Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, failure(ctx, StageConnect, err)
	}
	timeout := defaultTimeout
	if d.TimeoutMS != nil {
		timeout = time.Duration(min(*d.TimeoutMS, math.MaxInt64/int64(time.Millisecond))) * time.Millisecond
	}
	owner, cancel := context.WithCancel(ctx)
	step, done := context.WithTimeout(owner, timeout)
	defer done()

	var connector wire
	var remote *remoteWire
	version := currentVersion
	var err error
	switch link := d.Link.(type) {
	case definition.Stdio:
		if isolated {
			if problem := isolationConflict(link.Env); problem != nil {
				cancel()
				return nil, problem
			}
		}
		values, problem := resolve(link.Env, lookup)
		if problem != nil {
			cancel()
			return nil, problem
		}
		var local *stdioWire
		local, err = dialStdio(step, owner, cancel, link, values, isolated)
		if local != nil {
			connector = local
		}
	case definition.HTTP:
		values, problem := resolve(link.Headers, lookup)
		if problem != nil {
			cancel()
			return nil, problem
		}
		remote, err = dialRemote(step, owner, cancel, link.URL, values, false)
		if err == nil {
			remote.tokens = tokens
		}
	case definition.SSE:
		version = legacyVersion
		values, problem := resolve(link.Headers, lookup)
		if problem != nil {
			cancel()
			return nil, problem
		}
		remote, err = dialRemote(step, owner, cancel, link.URL, values, true)
	default:
		err = ProtocolError
	}
	if remote != nil {
		connector = remote
	}
	if err != nil {
		problem := failure(step, StageConnect, err)
		cancel()
		if connector == nil {
			return nil, problem
		}
		return nil, abandon(problem, settle(connector.close()))
	}
	// OAuth 上游错误可能回显授权头，禁止透传原始错误。
	s := &session{passThroughErrors: !isolated && tokens == nil, owner: owner, cancel: cancel, wire: connector, timeout: timeout, turn: make(chan struct{}, 1)}
	wireResult, err := s.request(step, "initialize", map[string]any{
		"protocolVersion": version,
		"capabilities":    map[string]struct{}{},
		"clientInfo":      map[string]string{"name": "KitMesh", "version": "1"},
	})
	var negotiated struct {
		ProtocolVersion string
		Capabilities    struct{ Tools map[string]json.RawMessage }
	}
	if err == nil {
		if json.Unmarshal(wireResult, &negotiated) != nil || negotiated.Capabilities.Tools == nil ||
			!compatible(negotiated.ProtocolVersion, version, remote != nil) {
			err = ProtocolError
		}
	}
	if err == nil {
		if remote != nil {
			remote.version = negotiated.ProtocolVersion
		}
		_, err = connector.exchange(step, rpcRequest{JSONRPC: "2.0", Method: "notifications/initialized"})
	}
	if err != nil {
		problem := failure(step, StageInitialize, err)
		s.closeOnce.Do(func() { s.cancel(); s.cleanup = settle(s.wire.close()) })
		return nil, abandon(problem, s.cleanup)
	}
	return s, nil
}

func compatible(chosen, offered string, remote bool) bool {
	if offered == legacyVersion {
		return chosen == legacyVersion
	}
	switch chosen {
	case currentVersion, "2025-06-18", "2025-03-26":
		return true
	case legacyVersion:
		return !remote
	default:
		return false
	}
}

func (s *session) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	s.nextID++
	return s.wire.exchange(ctx, rpcRequest{JSONRPC: "2.0", ID: s.nextID, Method: method, Params: params})
}

func (s *session) enter(ctx context.Context, stage Stage) (context.Context, func(), error) {
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	stop := context.AfterFunc(s.owner, cancel)
	cleanup := func() { stop(); cancel() }
	select {
	case <-s.owner.Done():
		cleanup()
		return nil, nil, failure(s.owner, stage, s.owner.Err())
	case <-ctx.Done():
		problem := failure(ctx, stage, ctx.Err())
		cleanup()
		return nil, nil, problem
	case s.turn <- struct{}{}:
		if err := s.owner.Err(); err != nil {
			<-s.turn
			cleanup()
			return nil, nil, failure(s.owner, stage, err)
		}
		return ctx, func() { <-s.turn; cleanup() }, nil
	}
}

func (s *session) ListTools(ctx context.Context) ([]Tool, error) {
	ctx, done, err := s.enter(ctx, StageList)
	if err != nil {
		return nil, err
	}
	defer done()
	s.tools = nil
	seen := map[string]struct{}{}
	cursors := map[string]bool{}
	var tools []Tool
	var params any
	for {
		payload, err := s.request(ctx, "tools/list", params)
		if err != nil {
			return nil, failure(ctx, StageList, err)
		}
		var page struct {
			Tools      []Tool
			NextCursor string
		}
		if json.Unmarshal(payload, &page) != nil || page.Tools == nil {
			return nil, failure(ctx, StageList, ProtocolError)
		}
		for _, tool := range page.Tools {
			if _, duplicate := seen[tool.Name]; duplicate || tool.Name == "" {
				return nil, failure(ctx, StageList, ProtocolError)
			}
			seen[tool.Name] = struct{}{}
		}
		tools = append(tools, page.Tools...)
		if page.NextCursor == "" {
			break
		}
		if cursors[page.NextCursor] {
			return nil, failure(ctx, StageList, ProtocolError)
		}
		cursors[page.NextCursor] = true
		params = map[string]string{"cursor": page.NextCursor}
	}
	s.tools = seen
	return tools, nil
}

func (s *session) CallTool(ctx context.Context, name string, args json.RawMessage) (ToolResult, error) {
	ctx, done, err := s.enter(ctx, StageCall)
	if err != nil {
		return ToolResult{}, err
	}
	defer done()
	if _, listed := s.tools[name]; !listed {
		return ToolResult{}, failure(ctx, StageCall, NotListed)
	}
	params := struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments,omitempty"`
	}{name, args}
	if len(args) > 0 && (!json.Valid(args) || !strings.HasPrefix(strings.TrimSpace(string(args)), "{")) {
		return ToolResult{}, failure(ctx, StageCall, ProtocolError)
	}
	payload, err := s.request(ctx, "tools/call", params)
	if err != nil {
		if _, ok := err.(*RPCError); ok && s.passThroughErrors {
			return ToolResult{}, err
		}
		return ToolResult{}, failure(ctx, StageCall, err)
	}
	var response struct {
		ToolResult
		IsError bool
	}
	if json.Unmarshal(payload, &response) != nil {
		return ToolResult{}, failure(ctx, StageCall, ProtocolError)
	}
	if response.IsError {
		if s.passThroughErrors {
			return ToolResult{ErrorResult: payload}, nil
		}
		return ToolResult{}, failure(ctx, StageCall, ToolError)
	}
	if response.Content == nil && (len(response.StructuredContent) == 0 || bytes.Equal(response.StructuredContent, []byte("null"))) {
		return ToolResult{}, failure(ctx, StageCall, ProtocolError)
	}
	return response.ToolResult, nil
}

// Close 取消会话并收取全部释放结果。未确认释放时返回同一份 *Cleanup，重复调用只用原句柄核对。
func (s *session) Close() error {
	s.closeOnce.Do(func() { s.cancel(); s.cleanup = settle(s.wire.close()) })
	if s.cleanup == nil {
		return nil
	}
	return s.cleanup.Check()
}

// abandon 让 Open 失败时由 Transport 回收。仍有资源未释放时与原 Failure 一起返回。
func abandon(problem *Failure, cleanup *Cleanup) error {
	if cleanup == nil {
		return problem
	}
	return errors.Join(problem, cleanup)
}

// Done 让路由在下一次请求前辨认已自行退出的进程，不重放工具调用。
func (s *session) Done() <-chan struct{} { return s.owner.Done() }
