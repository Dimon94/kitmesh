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

// 持有 Controller.mu 时登记。离页后由下一次挂载接收。
func (c *Controller) rememberFailure(key string, f *mcp.Failure) {
	if c.unreported == nil {
		c.unreported = map[string]*mcp.Failure{}
	}
	c.unreported[key] = f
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
	read := func() {
		r := newResult(v.api.Reload())
		v.readAuth(r)
		if v.ctrl.router != nil {
			if v.ctrl.startupErr != nil {
				r.startErr = v.ctrl.startupErr
				v.ctrl.startupErr = nil
				v.readEndpoints(r)
			} else {
				v.reconcileRoute(r)
			}
			v.ctrl.writes.Done()
		}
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
			v.show(r)
			if generation > 1 {
				v.announce(r, "MCP 资源库已刷新。")
			}
			v.reloading.Set(false)
		})
	}
	// 真实路由的读回会启停监听，必须和交付串行，退出不能越过它。
	if v.ctrl.router != nil {
		v.ctrl.mu.Lock()
		if v.ctrl.closed {
			v.ctrl.mu.Unlock()
			done()
			return
		}
		v.ctrl.writes.Add(1)
		v.ctrl.enqueue(read)
		v.ctrl.mu.Unlock()
		return
	}
	go func() {
		if tail != nil {
			<-tail
		}
		read()
	}()
}

func (v *screen) busy(key string) bool           { return v.reloading.Get() || v.busyKeys.Get()[key] }
func (v *screen) blocked(key string) func() bool { return func() bool { return v.busy(key) } }

func (v *screen) submit(id string, a mcp.Action, wait *waitSlot, finish func(*result)) {
	v.write(id, wait, func() (mcp.Snapshot, error) { return v.api.Submit(a) }, finish)
}

// 在界面线程占用服务器，保留用户确认时的 Before。失败结果可能仅含登记，重新核对宿主。
func (v *screen) write(key string, wait *waitSlot, work func() (mcp.Snapshot, error), finish func(*result)) {
	v.perform(key, wait, work, finish, "MCP 更改已保存。")
}

// 只读核对复用同一队列和退出屏障，不生成保存成功提示。
func (v *screen) perform(key string, wait *waitSlot, work func() (mcp.Snapshot, error), finish func(*result), notice string) {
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
			// 回调保留本次提交的待办，磁盘上可能已有另一窗口的待办。
			disk = newResult(v.api.Reload())
		}
		v.readAuth(disk)
		if v.ctrl.router != nil {
			if key == routeBusyKey && err != nil && r.problem.Field == "routeStart" {
				disk.startErr = r.problem
			} else if key == routeBusyKey && err != nil {
				v.reconcileRoute(disk)
			}
			v.readEndpoints(disk)
		}

		v.ctrl.mu.Lock()
		away := seq != v.ctrl.leaveSeq
		if r.OAuthCleanup != nil {
			if warning := cleanupNotice(*r.OAuthCleanup); warning != "" {
				v.ctrl.rememberFailure(key, &mcp.Failure{Reason: warning})
			}
		}
		if err != nil {
			v.ctrl.rememberFailure(key, r.problem)
		} else if away && notice != "" {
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
				if (finish == nil || away) && disk.startErr != r.problem {
					v.rowErrors[key] = r.problem
				}
			}
			if away && err == nil {
				v.showToast()
			}
			if cleanup := r.OAuthCleanup; cleanup != nil {
				v.ctrl.mu.Lock()
				delete(v.ctrl.unreported, key)
				v.ctrl.mu.Unlock()
				v.setAuthNotice(key, "")
				v.setAuthNotice("", cleanupNotice(*cleanup))
			}
			v.show(disk)
			if notice != "" || err != nil {
				v.announce(r, notice)
			}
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
