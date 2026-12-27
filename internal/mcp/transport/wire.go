package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/Dimon94/kitmesh/internal/mcp/definition"
)

func response(raw []byte, id int64) (json.RawMessage, bool, error) {
	var message struct {
		JSONRPC string
		ID      int64
		Result  json.RawMessage
		Error   json.RawMessage
	}
	if json.Unmarshal(raw, &message) != nil || message.JSONRPC != "2.0" {
		return nil, false, ProtocolError
	}
	if message.ID != id {
		return nil, false, nil
	}
	if len(message.Result) == 0 || len(message.Error) != 0 || bytes.Equal(message.Result, []byte("null")) {
		return nil, true, ProtocolError
	}
	return message.Result, true, nil
}

func awaitResponse(next func() ([]byte, error), id int64) (json.RawMessage, error) {
	for {
		raw, err := next()
		if err == io.EOF {
			return nil, ProtocolError
		}
		if err != nil {
			return nil, err
		}
		result, matched, err := response(raw, id)
		if err != nil || matched {
			return result, err
		}
	}
}

type stdioWire struct {
	cancel  context.CancelFunc
	process *exec.Cmd
	input   io.WriteCloser
	output  *bufio.Reader
}

func dialStdio(step, owner context.Context, cancel context.CancelFunc, link definition.Stdio, values map[string]string) (*stdioWire, error) {
	if err := step.Err(); err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(owner, link.Command, link.Args...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
	for key, value := range values {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return &stdioWire{cancel: cancel, process: cmd, input: in, output: bufio.NewReader(out)}, nil
}

func (w *stdioWire) exchange(ctx context.Context, req rpcRequest) (json.RawMessage, error) {
	stop := context.AfterFunc(ctx, w.cancel)
	defer stop()
	if err := json.NewEncoder(w.input).Encode(req); err != nil {
		return nil, err
	}
	if req.ID == 0 {
		return nil, nil
	}
	return awaitResponse(func() ([]byte, error) { return w.output.ReadBytes('\n') }, req.ID)
}

func (w *stdioWire) close() {
	_ = w.input.Close()
	_ = w.process.Wait()
}

func nextEvent(stream *bufio.Reader) (string, []byte, error) {
	var kind string
	var data []string
	for {
		line, err := stream.ReadString('\n')
		if err != nil {
			return "", nil, err
		}
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if line == "" {
			if len(data) > 0 {
				return kind, []byte(strings.Join(data, "\n")), nil
			}
			kind = ""
		}
		field, value, _ := strings.Cut(line, ":")
		value = strings.TrimPrefix(value, " ")
		switch field {
		case "event":
			kind = value
		case "data":
			data = append(data, value)
		}
	}
}

func nextMessage(stream *bufio.Reader) ([]byte, error) {
	for {
		kind, data, err := nextEvent(stream)
		if err != nil || kind == "message" || kind == "" {
			return data, err
		}
	}
}
