package library

import (
	"crypto/rand"
	"errors"
	"maps"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

func fieldError(field, reason, remedy string) *mcp.Failure {
	return &mcp.Failure{Code: mcp.InvalidField, Field: field, Reason: reason, Remedy: remedy}
}

func parse(input definition.DraftInput) (definition.Definition, *mcp.Failure) {
	parsed, err := definition.Parse(input)
	if err == nil {
		return parsed, nil
	}
	var issue *definition.InputError
	if errors.As(err, &issue) {
		return definition.Definition{}, &mcp.Failure{
			Code: mcp.InvalidField, Field: issue.Field, Reason: issue.Reason, Remedy: issue.Remedy,
			Line: issue.Line, Column: issue.Column,
		}
	}
	return definition.Definition{}, fieldError("input", "无法读取服务器定义。", "请核对草稿后重试。")
}

func (db *registry) plan(c mcp.Change, added definition.Definition) (registrationChange, *mcp.Failure) {
	var change registrationChange
	next := mcp.Entry{Version: 1}
	if c.Kind == mcp.Add {
		next.Server.Definition = added
		next.Server.ID = rand.Text()
		next.Server.Enabled = true
		next.Server.Assignments = make(map[mcp.AgentHost]struct{}, len(c.Draft.Assigned))
		maps.Copy(next.Server.Assignments, c.Draft.Assigned)
	} else {
		old := db.find(c.ServerID)
		if old == nil || !sameEntry(&old.Entry, c.Before) {
			return change, registrationChanged()
		}
		before := old.Entry
		change.Before = &before
		next = before
		next.Version++
		next.Server.Assignments = maps.Clone(old.Server.Assignments)
		next.Hosts = maps.Clone(old.Hosts)
		if c.Kind == mcp.Edit {
			parsed, f := parse(c.Draft.Input)
			if f != nil {
				return change, f
			}
			next.Server.Definition = parsed
		}
	}
	switch c.Kind {
	case mcp.Add, mcp.Edit:
		if !db.available(next.Server) {
			return change, &mcp.Failure{Code: mcp.NameConflict, Field: "name", Reason: "资源库中已有同名服务器。", Remedy: "请换一个名称。"}
		}
	case mcp.SetToolPolicy:
		if f := validatePolicy(c); f != nil {
			return change, f
		}
		next.Server.ToolPolicy = c.ToolPolicy
	case mcp.SetServerRoute:
		next.Server.Direct, next.Server.KeepAlive = c.Direct, c.KeepAlive
	case mcp.Pause:
		next.Server.Enabled = false
	case mcp.Resume:
		next.Server.Enabled = true
	case mcp.Assign:
		delete(next.Hosts, c.Host)
		next.Server.Assignments[c.Host] = struct{}{}
	case mcp.Revoke:
		delete(next.Server.Assignments, c.Host)
	case mcp.Remove:
		return change, nil
	default:
		return change, registrationChanged()
	}
	change.After = &next
	return change, nil
}
