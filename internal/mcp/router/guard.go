// Derived from github.com/yetone/magpie internal/gateway/lan.go at 445ed71a, MIT License, Copyright (c) 2026 yetone
// Derived from github.com/yetone/magpie internal/gateway/mcp.go at 445ed71a, MIT License, Copyright (c) 2026 yetone
package router

import (
	"net"
	"net/http"
	"strings"
)

var forwardHeaders = []string{"Forwarded", "X-Forwarded-For", "X-Real-IP", "Cf-Connecting-IP", "True-Client-IP", "Tailscale-User-Login",
	"Cf-Ray", "Cdn-Loop", "Tailscale-Funnel-Request", "X-Forwarded-Host", "Via"}

func local(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(peer).IsLoopback() {
		return false
	}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if !strings.EqualFold(host, "localhost") && !net.ParseIP(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]")).IsLoopback() {
		return false
	}
	for _, h := range forwardHeaders {
		if len(r.Header.Values(h)) > 0 {
			return false
		}
	}
	for _, v := range r.Header.Values("Origin") {
		if v != "" {
			return false
		}
	}
	// Node 的 fetch 单独发送 Sec-Fetch-Mode。页面来源标记即使为空也拒绝。
	return len(r.Header.Values("Sec-Fetch-Site")) == 0
}

func Guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !local(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}
