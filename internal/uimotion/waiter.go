package uimotion

import (
	"sync"
	"time"
)

// AfterFunc 安排异步回调，返回停止该回调的函数。
type AfterFunc func(time.Duration, func()) func()

type Waiter struct {
	mu                                 sync.Mutex
	post                               func(func())
	set                                func(bool)
	after                              AfterFunc
	stop                               func()
	generation                         uint64
	pending, visible, dwelling, closed bool
}

// NewWaiter 接受窗口的 Post 和等待信号的 Set。set 只写信号，不回调 Waiter。
func NewWaiter(post func(func()), set func(bool)) *Waiter {
	return NewWaiterWithClock(post, set, func(d time.Duration, fn func()) func() {
		t := time.AfterFunc(d, fn)
		return func() { t.Stop() }
	})
}

func NewWaiterWithClock(post func(func()), set func(bool), after AfterFunc) *Waiter {
	return &Waiter{post: post, set: set, after: after}
}

// Begin 替换上一轮等待。完成或取消时调用返回值，旧轮次的完成通知无效。
func (w *Waiter) Begin() func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return func() {}
	}
	w.generation++
	id := w.generation
	w.pending = true
	if !w.visible {
		w.stopTimer()
		w.stop = w.after(DelayShow, func() { w.post(func() { w.show(id) }) })
	}
	return func() { w.finish(id) }
}

func (w *Waiter) show(id uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || !w.pending || id != w.generation {
		return
	}
	w.visible, w.dwelling = true, true
	w.set(true)
	// 从界面收到显示通知起计时，投递排队不抵扣停留时间。
	w.stop = w.after(MinDwell, func() {
		w.post(func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.dwelling = false
			w.stop = nil
			w.hideIfIdle()
		})
	})
}

func (w *Waiter) finish(id uint64) {
	w.mu.Lock()
	if w.closed || !w.pending || id != w.generation {
		w.mu.Unlock()
		return
	}
	w.pending = false
	if !w.visible {
		w.stopTimer()
	}
	hide := w.visible && !w.dwelling
	w.mu.Unlock()
	if hide {
		w.post(func() {
			w.mu.Lock()
			defer w.mu.Unlock()
			w.hideIfIdle()
		})
	}
}

func (w *Waiter) hideIfIdle() {
	if !w.closed && w.visible && !w.pending && !w.dwelling {
		w.visible = false
		w.set(false)
	}
}

func (w *Waiter) stopTimer() {
	if w.stop != nil {
		w.stop()
		w.stop = nil
	}
}

// Close 在销毁界面前调用。已排队的通知不再写信号。
func (w *Waiter) Close() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	w.stopTimer()
}
