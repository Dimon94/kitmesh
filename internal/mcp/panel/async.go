package panel

import (
	"maps"

	"github.com/Dimon94/kitmesh/internal/mcp"
)

// 界面线程按提交顺序接上队尾。后继只等前一项投递，不依赖旧页面继续处理事件。
func (c *Controller) enqueue(work func()) {
	prev := c.tail
	done := make(chan struct{})
	c.tail = done
	go func() {
		defer close(done)
		if prev != nil {
			<-prev
		}
		work()
	}()
}

func (v *screen) reload() {
	clear(v.rowErrors)
	v.reloading.Set(true)
	v.read()
}

// 首次构建时 reloading 已初始化。读等待此前的写，但新版读不必等旧版读。
func (v *screen) read() {
	done := v.refresh.waiter.Begin()
	v.generation++
	generation, tail := v.generation, v.ctrl.tail
	go func() {
		if tail != nil {
			<-tail
		}
		snapshot, err := v.api.Reload()
		done()
		v.publish(func() {
			if generation != v.generation {
				return
			}
			v.ctrl.mu.Lock()
			for key, f := range v.ctrl.unreported {
				v.rowErrors[key] = f
			}
			v.ctrl.unreported = nil
			v.ctrl.mu.Unlock()
			v.showToast()
			r := newResult(snapshot, err)
			v.show(r)
			if generation > 1 {
				v.announce(r, "MCP 资源库已刷新。")
			}
			v.reloading.Set(false)
		})
	}()
}

func (v *screen) busy(key string) bool           { return v.reloading.Get() || v.busyKeys.Get()[key] }
func (v *screen) blocked(key string) func() bool { return func() bool { return v.busy(key) } }

func (v *screen) submit(id string, a mcp.Action, wait *waitSlot, finish func(*result)) {
	v.write(id, wait, func() (mcp.Snapshot, error) { return v.api.Submit(a) }, finish)
}

// 在界面线程占用服务器，保留用户确认时的 Before。失败结果可能仅含登记，重新核对宿主。
func (v *screen) write(key string, wait *waitSlot, work func() (mcp.Snapshot, error), finish func(*result)) {
	if v.reloading.Peek() || v.busyKeys.Peek()[key] {
		return
	}
	v.ctrl.mu.Lock()
	if v.ctrl.closed {
		v.ctrl.mu.Unlock()
		return
	}
	v.ctrl.writes.Add(1)
	seq := v.ctrl.leaveSeq
	v.ctrl.mu.Unlock()
	var done func()
	if wait != nil {
		done = wait.waiter.Begin()
	}

	keys := maps.Clone(v.busyKeys.Peek())
	keys[key] = true
	v.busyKeys.Set(keys)
	v.ctrl.enqueue(func() {
		snapshot, err := work()
		r := newResult(snapshot, err)
		disk := r
		if err != nil {
			disk = newResult(v.api.Reload())
			r.Snapshot = disk.Snapshot
		}

		v.ctrl.mu.Lock()
		away := seq != v.ctrl.leaveSeq
		if err != nil {
			if v.ctrl.unreported == nil {
				v.ctrl.unreported = map[string]*mcp.Failure{}
			}
			v.ctrl.unreported[key] = r.problem
		} else if away {
			v.ctrl.toastPending = true
		}
		v.ctrl.mu.Unlock()
		v.ctrl.writes.Done()
		if done != nil {
			done()
		}
		v.publish(func() {
			keys := maps.Clone(v.busyKeys.Peek())
			delete(keys, key)
			v.busyKeys.Set(keys)
			delete(v.rowErrors, key)
			if r.problem != nil {
				v.ctrl.mu.Lock()
				delete(v.ctrl.unreported, key)
				v.ctrl.mu.Unlock()
				if finish == nil || away {
					v.rowErrors[key] = r.problem
				}
			}
			if away && err == nil {
				v.showToast()
			}
			v.show(disk)
			v.announce(r, "MCP 更改已保存。")
			if finish != nil {
				finish(r)
			}
		})
	})
}

func (v *screen) announce(r *result, message string) {
	if f := r.problem; f != nil {
		message = f.Reason + f.Remedy
	}
	v.uiCtx.Announce(message)
}
