// 从隔离登记重开一次会话。挑战和结果只经匿名管道交给旅程判定。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/library"
	"github.com/Dimon94/kitmesh/internal/mcp/projection"
	"github.com/Dimon94/kitmesh/internal/mcp/transport"
	"github.com/Dimon94/kitmesh/internal/personal"
)

type request struct {
	Seed      json.RawMessage
	Challenge string
}

type receipt struct {
	Listed    int
	Challenge string
	Stage     transport.Stage
	Failure   transport.Category
}

func main() {
	var req request
	if json.NewDecoder(os.Stdin).Decode(&req) != nil {
		os.Exit(2)
	}
	loc := personal.Locations{Home: os.Getenv("HOME"), ConfigDir: os.Getenv("XDG_CONFIG_HOME")}
	lib := library.New(loc, projection.New(loc))
	if req.Seed != nil {
		_, err := lib.Save(mcp.Change{Kind: mcp.Add, Draft: mcp.Draft{Input: definition.JSONInput(req.Seed), Assigned: map[mcp.AgentHost]struct{}{personal.Claude: {}}}})
		if err != nil {
			os.Exit(3)
		}
		return
	}
	state, err := lib.Read()
	if err != nil || state.Pending != nil || len(state.Entries) != 1 || state.Entries[0].Hosts[personal.Claude].State != mcp.Managed {
		os.Exit(4)
	}
	var got receipt
	err = call(state.Entries[0].Server.Definition, req.Challenge, &got)
	if err != nil {
		var f *transport.Failure
		if !errors.As(err, &f) {
			os.Exit(5)
		}
		got.Stage, got.Failure = f.Stage, f.Category
	}
	if json.NewEncoder(os.Stdout).Encode(got) != nil {
		os.Exit(6)
	}
}

func call(d definition.Definition, challenge string, got *receipt) error {
	ctx := context.Background()
	session, err := transport.Open(ctx, d, os.LookupEnv)
	if err != nil {
		return err
	}
	defer session.Close()
	tools, err := session.ListTools(ctx)
	if err != nil {
		return err
	}
	for _, tool := range tools {
		if tool.Name == "echo" {
			got.Listed++
		}
	}
	if got.Listed != 1 {
		return transport.NotListed
	}
	params, _ := json.Marshal(map[string]string{"challenge": challenge})
	result, err := session.CallTool(ctx, "echo", params)
	if err != nil {
		return err
	}
	var answer struct{ Challenge string }
	if err := json.Unmarshal(result.StructuredContent, &answer); err != nil {
		return err
	}
	got.Challenge = answer.Challenge
	return nil
}
