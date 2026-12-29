package transport

import (
	"slices"
	"sync"
	"time"
)

// 关闭后先在短窗口内等待进程树退出和目录删除。窗口内未确认的资源交给 Cleanup 继续核对。
const (
	settleWindow = time.Second
	settleStep   = 10 * time.Millisecond
	watchStep    = 100 * time.Millisecond
)

// release 是一项本地资源的释放动作。try 可重复调用，确认释放后返回 true。
type release struct {
	resource string
	try      func() bool
}

// cleaner 持有未确认的资源句柄，全部释放后只关闭一次 released。
type cleaner struct {
	mu       sync.Mutex
	pending  []release
	done     bool
	released chan struct{}
}

// settle 统一收取底层关闭、进程树终止、Wait 和目录删除结果。
// 全部确认释放返回 nil。否则返回凭据，后台继续核对直至释放。
func settle(releases []release) *Cleanup {
	c := &cleaner{pending: releases, released: make(chan struct{})}
	deadline := time.Now().Add(settleWindow)
	remaining := c.attempt()
	for remaining != nil && time.Now().Before(deadline) {
		time.Sleep(settleStep)
		remaining = c.attempt()
	}
	if remaining == nil {
		return nil
	}
	go c.watch()
	return &Cleanup{Resources: remaining, Released: c.released, check: func() { c.attempt() }}
}

// attempt 逐项重试未释放资源，按原顺序返回仍占用的类别。全部释放后返回 nil。
func (c *cleaner) attempt() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.done {
		return nil
	}
	var kept []release
	var held []string
	for _, r := range c.pending {
		if r.try() {
			continue
		}
		kept = append(kept, r)
		if !slices.Contains(held, r.resource) {
			held = append(held, r.resource)
		}
	}
	c.pending = kept
	if len(kept) == 0 {
		c.done = true
		close(c.released)
		return nil
	}
	return held
}

func (c *cleaner) watch() {
	for c.attempt() != nil {
		time.Sleep(watchStep)
	}
}
