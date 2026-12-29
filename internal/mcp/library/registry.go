package library

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/oauth"
	"github.com/Dimon94/kitmesh/internal/personal"
)

var _ mcp.NewLibrary = New

// 同一进程的窗口串行读写，避免读取本进程尚未完成的待办。
var operations sync.Mutex

type library struct {
	path        string
	host        mcp.Projection
	router      mcp.Router
	credentials func(string) oauth.CredentialStore
}

// New 只接线。登记归 loc.ConfigDir 下的当前用户所有，个人入口只经 host 核对和更改。
func New(loc personal.Locations, host mcp.Projection) mcp.Library {
	return NewWithRouter(loc, host, nil)
}

// NewWithRouter 复用调用方启动的路由。Start 会读取登记，必须在 Save 持锁前完成。
func NewWithRouter(loc personal.Locations, host mcp.Projection, router mcp.Router) mcp.Library {
	return NewWithStore(loc, host, router, oauth.NewKeychainStore)
}

// NewWithStore 让登录、路由和清理共用按授权目标分区的凭据后端。
func NewWithStore(loc personal.Locations, host mcp.Projection, router mcp.Router, store func(string) oauth.CredentialStore) mcp.OAuthLibrary {
	return &library{credentials: store, path: filepath.Join(loc.ConfigDir, "com.dimon.kitmesh", "mcp", "library", "registry.json"), host: host, router: router}
}

// 改源后即使旧凭据删除失败，新地址也不能读到原令牌。
func (l *library) OAuthSession(s mcp.LocalServer) *oauth.Session {
	link, ok := s.Link.(definition.HTTP)
	if !ok || !s.OAuth.Enabled {
		return nil
	}
	target, _ := json.Marshal([]string{s.ID, link.URL, s.OAuth.ClientID})
	key := fmt.Sprintf("%x", sha256.Sum256(target))
	return oauth.New(link.URL, filepath.Join(filepath.Dir(l.path), key+".lock"), l.credentials(key))
}

type placement struct {
	Name, Alternate string
	Ownership       mcp.Ownership
}

type record struct {
	mcp.Entry
	Personal map[mcp.AgentHost]placement `json:",omitempty"`
}

type registry struct {
	retired   *mcp.LocalServer
	cleanup   *oauth.LogoutResult
	Route     mcp.RouteSettings
	Records   []record
	Pending   *intent
	LastWrite *registrationChange
}

type registrationChange mcp.RegistrationChange

type intent struct {
	Grouped  bool `json:",omitempty"`
	Change   registrationChange
	Expected *mcp.Entry
	Hosts    map[mcp.AgentHost]*step
}

type step struct {
	Target    mcp.PersonalTarget
	Attempted bool
	Done      bool
	Evidence  mcp.WriteEvidence
	Problem   *mcp.Failure
}

func (db *registry) find(id string) *record {
	for i := range db.Records {
		if db.Records[i].Server.ID == id {
			return &db.Records[i]
		}
	}
	return nil
}

func (db *registry) available(s mcp.LocalServer) bool {
	for _, r := range db.Records {
		if r.Server.Name == s.Name && r.Server.ID != s.ID {
			return false
		}
	}
	return true
}

func (db *registry) set(entry *mcp.Entry, id string) *record {
	if old := db.find(id); old != nil && old.Server.OAuth.Enabled {
		before := old.Server
		if entry == nil || before.OAuth != entry.Server.OAuth || before.Link.(definition.HTTP).URL != entry.Server.Link.(definition.HTTP).URL {
			db.retired = &before
		}
	}
	if entry == nil {
		db.Records = slices.DeleteFunc(db.Records, func(r record) bool { return r.Server.ID == id })
		return nil
	}
	if old := db.find(id); old != nil {
		old.Entry = *entry
		return old
	}
	db.Records = append(db.Records, record{Entry: *entry})
	return &db.Records[len(db.Records)-1]
}

// 登记会被原子替换，锁必须留在独立的固定文件上。持有句柄直到登记和宿主操作结束。
func (l *library) lockWriter(create bool) (*os.File, *mcp.Failure) {
	if create {
		if err := os.MkdirAll(filepath.Dir(l.path), 0700); err != nil {
			return nil, l.writeFailure()
		}
	}
	lock, err := lockFile(l.path + ".lock")
	if errors.Is(err, os.ErrNotExist) {
		return nil, registrationChanged()
	}
	if err != nil {
		return nil, &mcp.Failure{Code: mcp.WriteFailed, Path: l.path, Reason: "无法独占写入 MCP 资源库。", Remedy: "请等待其他 KitMesh 窗口完成操作，检查目录写入权限后重新加载并重试。"}
	}
	return lock, nil
}

func incompleteChange(c *registrationChange) bool {
	if c == nil {
		return false
	}
	if c.Operation.ID == "" || c.Before == nil && c.After == nil || !validEntry(c.Before) || !validEntry(c.After) {
		return true
	}
	for host, req := range c.Targets {
		if !supports(host) || req.Host != host || req.Operation.ID == "" {
			return true
		}
	}
	return false
}

func incompleteIntent(p *intent) bool {
	if p == nil {
		return false
	}
	if incompleteChange(&p.Change) || !validEntry(p.Expected) || len(p.Hosts) == 0 {
		return true
	}
	for host, item := range p.Hosts {
		if !supports(host) || item == nil || item.Target.Host != host || item.Target.Operation.ID == "" {
			return true
		}
	}
	return false
}

func validEntry(e *mcp.Entry) bool {
	if e == nil {
		return true
	}
	if e.Server.OAuth.Enabled {
		if _, ok := e.Server.Link.(definition.HTTP); !ok {
			return false
		}
	}
	if e.Server.Assignments == nil {
		return false
	}
	for host := range e.Server.Assignments {
		if !supports(host) {
			return false
		}
	}
	return true
}

func (l *library) load() (*registry, *mcp.Failure) {
	defaults := mcp.RouteSettings{Port: mcp.DefaultRoutePort, Name: "kitmesh"}
	b, err := os.ReadFile(l.path)
	if errors.Is(err, os.ErrNotExist) {
		return &registry{Route: defaults}, nil
	}
	db := &registry{Route: defaults}
	if err != nil || json.Unmarshal(b, &db) != nil || db == nil || !validRoute(db.Route) ||
		slices.ContainsFunc(db.Records, func(r record) bool { return !validEntry(&r.Entry) }) ||
		incompleteChange(db.LastWrite) || incompleteIntent(db.Pending) {
		return nil, &mcp.Failure{Code: mcp.ReadFailed, Path: l.path, Reason: "无法读取 MCP 资源库。", Remedy: "请检查登记文件及读取权限后重新加载。"}
	}
	return db, nil
}

func (l *library) writeFailure() *mcp.Failure {
	return &mcp.Failure{Code: mcp.WriteFailed, Path: l.path, Reason: "无法保存 MCP 登记。", Remedy: "请检查目录写入权限和可用空间后重新加载。"}
}

func (l *library) store(db *registry) *mcp.Failure {
	if f := l.storeChecked(db, nil); f != nil {
		return f
	}
	// 只在登记替换成功后撤销。保留保存结果，调用方分别提示本地和远端状态。
	if db.retired != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		result, err := l.OAuthSession(*db.retired).RevokeAndClear(ctx)
		if err != nil && !result.Revoked {
			result.RemoteMayRemainValid = true
		}
		db.cleanup = &result
		db.retired = nil
	}
	return nil
}

// 导入在锁内读回已写完的临时登记。整条记录一致才替换原件，失败保留原登记。
func (l *library) storeChecked(db *registry, imported *record) *mcp.Failure {
	f, err := registryTemp(filepath.Dir(l.path))
	if err != nil {
		return l.writeFailure()
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(db)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return l.writeFailure()
	}
	if imported != nil {
		staged := library{path: f.Name()}
		stored, failure := staged.load()
		if failure != nil || !reflect.DeepEqual(stored.find(imported.Server.ID), imported) {
			return &mcp.Failure{Code: mcp.ReadFailed, Reason: "登记读回与确认内容不一致，未替换原登记。", Remedy: "请重新加载资源库并核对登记。"}
		}
	}
	if os.Rename(f.Name(), l.path) != nil {
		return l.writeFailure()
	}
	return nil
}
