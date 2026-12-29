package transport

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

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
	cancel    context.CancelFunc
	stop      func()
	streamErr error
	waited    bool
	tree      *tree
	box       *sandbox
	input     io.WriteCloser
	output    *bufio.Reader
	lines     chan []byte
	exited    chan struct{}
	ended     bool
}

// 只有面板检查使用独占目录。路由沿用用户环境，定义变量优先。
// 失败时返回已取得的资源，由 Open 统一回收。
func dialStdio(step, owner context.Context, cancel context.CancelFunc, link definition.Stdio, values map[string]string, isolated bool) (*stdioWire, error) {
	if err := step.Err(); err != nil {
		return nil, err
	}
	w := &stdioWire{cancel: cancel, exited: make(chan struct{})}
	cmd := exec.Command(link.Command, link.Args...)
	if isolated {
		box, err := newSandbox()
		if box == nil {
			return nil, err
		}
		w.box = box
		if err != nil {
			return w, err
		}
		cmd.Dir = box.work
		cmd.Env = append([]string{"PATH=" + os.Getenv("PATH")}, box.env...)
	} else {
		cmd.Env = os.Environ()
		if shell := os.Getenv("SHELL"); shell != "" {
			// 登录 shell 负责按自己的 PATH 查找程序。命令与参数只经位置参数传入。
			cmd = exec.Command(shell, append([]string{"-lc", `exec "$@"`, "kitmesh", link.Command}, link.Args...)...)
			cmd.Env = os.Environ()
		}
	}
	for key, value := range values {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	prepareTree(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return w, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		_ = in.Close()
		return w, err
	}
	if err := cmd.Start(); err != nil {
		return w, err
	}
	w.input, w.output = in, bufio.NewReader(out)
	w.tree, err = attachTree(cmd)
	w.stop = sync.OnceFunc(func() {
		w.streamErr = errors.Join(in.Close(), out.Close())
		go func() {
			if w.tree != nil {
				time.Sleep(stopGrace)
				w.tree.stop()
			}
			_ = cmd.Wait()
			w.waited = cmd.ProcessState != nil
			close(w.exited)
		}()
	})
	if err != nil {
		_ = cmd.Process.Kill()
		return w, err
	}
	if !isolated {
		// 共享会话在两次调用之间也要观察 EOF。仍由 stop 独占进程树回收和 Wait。
		w.lines = make(chan []byte)
		go func() {
			defer close(w.lines)
			defer cancel()
			for {
				line, err := w.output.ReadBytes('\n')
				if err != nil {
					return
				}
				select {
				case w.lines <- line:
				case <-owner.Done():
					return
				}
			}
		}()
	}
	context.AfterFunc(owner, w.stop)
	return w, nil
}

func (w *stdioWire) exchange(ctx context.Context, req rpcRequest) (json.RawMessage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, w.cancel)
	defer stop()
	if err := json.NewEncoder(w.input).Encode(req); err != nil {
		return nil, err
	}
	if req.ID == 0 {
		return nil, nil
	}
	return awaitResponse(func() ([]byte, error) {
		if w.lines == nil {
			return w.output.ReadBytes('\n')
		}
		line, ok := <-w.lines
		if !ok {
			return nil, io.EOF
		}
		return line, nil
	}, req.ID)
}

// EOF 和 Unix 的 SIGTERM 各留一个宽限期，均计入 settleWindow。
const stopGrace = 100 * time.Millisecond

// 取消、超时和主动关闭共用一次管道关闭与后台回收。
func (w *stdioWire) close() []release {
	var releases []release
	if w.stop != nil {
		w.stop()
		releases = append(releases, release{ResourceStream, func() bool { return w.streamErr == nil }}, release{ResourceProcessTree, w.reap})
	} else {
		w.ended = true
	}
	if w.box == nil {
		return releases
	}
	return append(releases, release{ResourceDirectory, func() bool { return w.ended && os.RemoveAll(w.box.root) == nil }})
}

func (w *stdioWire) reap() bool {
	select {
	case <-w.exited:
	default:
		return false
	}
	if !w.waited {
		return false
	}
	if w.tree != nil {
		if !w.tree.gone() {
			return false
		}
		w.tree.free()
	}
	w.ended = true
	return true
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
