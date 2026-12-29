package panel

import (
	"context"
	"errors"
	"maps"

	"github.com/Dimon94/kitmesh/internal/mcp"
	"github.com/Dimon94/kitmesh/internal/mcp/definition"
	"github.com/Dimon94/kitmesh/internal/mcp/oauth"
	"github.com/Dimon94/kitmesh/internal/uimotion"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const loginCanceled = "登录已取消。"

type authReading struct {
	status      oauth.LocalStatus
	sequence    uint64
	url, client string
}

func (v *screen) readStatus(server mcp.LocalServer, session *oauth.Session) authReading {
	reading := authReading{sequence: v.authSequence.Add(1), url: server.Link.(definition.HTTP).URL, client: server.OAuth.ClientID}
	reading.status, _ = session.LocalStatus(context.Background())
	return reading
}

// 同一服务器改源或切换客户端后不沿用旧状态。
func (a authReading) newerThan(b authReading) bool {
	return a.sequence > b.sequence && a.url == b.url && a.client == b.client
}

// 列表和详情共用后台读回的状态。读取失败保留零值，不推断为未登录。
func (v *screen) readAuth(r *result) {
	for _, e := range r.Entries {
		if !e.Server.OAuth.Enabled {
			continue
		}
		if r.auth == nil {
			r.auth = map[string]authReading{}
		}
		r.auth[e.Server.ID] = v.readStatus(e.Server, v.authLib.OAuthSession(e.Server))
	}
}

func authBadge(status oauth.LocalStatus) {
	switch status {
	case oauth.SignedIn:
		ui.Text("OAuth 已登录").Style(routePill(green(), tone(s.Hex("#e6f5eb"), s.Hex("#193328"))))
	case oauth.Expired:
		ui.Text("登录已过期").Style(routePill(amber(), warningBG()))
	case oauth.ClientRetained:
		ui.Text("已退出").Style(routePill(amber(), warningBG()))
	case oauth.SignedOut:
		ui.Text("需要登录").Style(routePill(amber(), warningBG()))
	default:
		ui.Text("钥匙串不可用").Style(routePill(tone(s.Hex("#b92320"), s.Hex("#ff8780")), tone(s.Hex("#ffeded"), s.Hex("#412625"))))
	}
}

func cleanupNotice(r oauth.LogoutResult) string {
	if !r.LocalCleared {
		return "未能清理本地凭据。请检查系统钥匙串，并在服务端撤销授权。"
	}
	if r.RemoteMayRemainValid {
		return "本地已清理，远端令牌可能仍有效。"
	}
	return ""
}

func (v *screen) setAuthNotice(id, msg string) {
	notes := maps.Clone(v.authNotes.Peek())
	if msg == "" {
		delete(notes, id)
	} else {
		notes[id] = msg
	}
	v.authNotes.Set(notes)
}

func (v *screen) authNotice(id string) {
	ui.DynamicOn(func() string { return v.authNotes.Get()[id] }, func(msg string) {
		if msg != "" {
			ui.Text(msg).Role(ui.RoleAlert).Style(s.TextColor(amber()), s.FontSize(12), s.Padding(4, 10), s.BreakAll(true))
		}
	})
}

func (v *screen) authEditor(entry *mcp.Entry, mode *ui.Signal[int], client, address *ui.Signal[string]) {
	server := entry.Server
	secret := ui.NewSignal("")
	expanded := ui.NewSignal(client.Peek() != "")
	ui.Text("HTTP 认证方式 · 仅经共享路由的宿主共用授权").Style(muted)
	choices := ui.Segmented(mode, "无认证", "OAuth 2.1")
	choices.Label("HTTP 认证方式")
	choices.Choice(1).Key("mcp-oauth-enable")
	ui.Show(func() bool { return mode.Get() == 1 }, func() {
		ui.Column().Style(card, s.Gap(8), s.Padding(10), transition(uimotion.Detail)).Children(func() {
			saved := func() bool {
				link, ok := server.Link.(definition.HTTP)
				return ok && server.OAuth.Enabled && link.URL == address.Get() && client.Get() == server.OAuth.ClientID
			}
			ui.Show(saved, func() {
				ui.Row().Style(line).Children(func() {
					ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(4), s.Align(s.Start)).Children(func() {
						ui.DynamicOn(func() oauth.LocalStatus { return v.current.Get().auth[server.ID].status }, func(status oauth.LocalStatus) {
							authBadge(status)
							hint := "登录后，凭据只保存在系统钥匙串。"
							switch status {
							case 0:
								hint = "请解锁系统钥匙串后重新检查。凭据不会改存到别处。"
							case oauth.SignedIn:
								hint = "本机已保存登录凭据。远端授权以实际连接为准。"
							case oauth.Expired:
								hint = "本地令牌已过期。若自动续期失败，请重新登录。"
							case oauth.ClientRetained:
								hint = "已保留自有客户端。若服务需要密钥，请重新输入。"
							}
							ui.Text(hint).Style(muted, s.BreakAll(true))
						})
					})
					v.authButton(func() mcp.LocalServer { return server }, secret, nil)
				})
				v.authNotice(server.ID)
			}, func() { ui.Text("请先保存服务器，再登录。").Style(muted) })
			ui.Button(func() string {
				if expanded.Get() {
					return "收起自有客户端配置"
				}
				return "自有客户端配置（可选）"
			}).OnClick(func() { expanded.Set(!expanded.Peek()) })
			ui.Show(expanded.Get, func() {
				ui.Row().Style(line, transition(uimotion.Detail)).Children(func() {
					ui.Column().Style(s.Grow(1), s.Basis(0)).Children(func() {
						ui.Text("Client ID · 公开标识").Style(muted)
						ui.TextInput(client).Label("Client ID").Key("mcp-client-id").Placeholder("不填则自动注册")
					})
					ui.Show(func() bool {
						return saved() && client.Get() != "" && v.current.Get().auth[server.ID].status != oauth.SignedIn
					}, func() {
						ui.Column().Style(s.Grow(1), s.Basis(0)).Children(func() {
							ui.Text("Client Secret · 钥匙串").Style(muted)
							ui.TextInput(secret).Password(true).Label("Client Secret").Key("mcp-client-secret").Placeholder("按需重新输入")
						})
					})
				})
				ui.Text("密钥仅在登录时使用。公有客户端可留空。").Style(muted)
			})
		})
	})
}

func (v *screen) cancelLogins() {
	for _, cancel := range v.logins {
		cancel()
	}
}

// 只在界面线程交给系统打开。取消和退出不能等待界面回调。
func (v *screen) openAuthorization(ctx context.Context, raw string) error {
	result := make(chan error, 1)
	v.publish(func() {
		if ctx.Err() == nil {
			v.uiCtx.OpenURLThen(raw, func(err error) { result <- err })
		}
	})
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (v *screen) authButton(server func() mcp.LocalServer, secret *ui.Signal[string], edit func()) {
	id := server().ID
	wait := v.waitSlot(ui.NewSignal(false))
	if edit == nil {
		ui.OnCleanup(func() {
			if cancel := v.logins[id]; cancel != nil {
				cancel()
			}
		})
	}
	status := func() oauth.LocalStatus { return v.current.Get().auth[id].status }
	label := func() string {
		switch status() {
		case 0:
			return "重新检查"
		case oauth.SignedIn:
			return "退出登录"
		case oauth.Expired, oauth.ClientRetained:
			return "重新登录"
		default:
			return "登录"
		}
	}
	ui.Row().Style(s.Align(s.Center), s.Gap(4)).Hidden(func() bool { return edit != nil && status() == oauth.SignedIn && !wait.visible.Get() }).Children(func() {
		ui.Show(func() bool { return wait.visible.Get() && v.busyKeys.Get()[id] && v.logins[id] != nil }, func() {
			ui.Text("等待浏览器授权…").Role(ui.RoleStatus).Style(muted, s.MaxLines(1))
			ui.Button("取消登录").Key("mcp-oauth-cancel-" + id).OnClick(func() {
				if cancel := v.logins[id]; cancel != nil {
					cancel()
				}
			})
		})
		wait.overlay(func() {
			ui.Button("").Key("mcp-oauth-"+id).Label(label).
				Style(s.Width(84), s.When(func() bool { return status() == oauth.SignedIn }, s.TextColor(s.Palette.Danger))).
				AccessDisabled(func() bool { return v.busy(id) || wait.visible.Get() }).OnClick(func() {
				if v.busy(id) || wait.visible.Peek() {
					return
				}
				target := server()
				if edit != nil && target.OAuth.ClientID != "" && status() != 0 {
					edit()
					return
				}
				config := oauth.Config{ClientID: target.OAuth.ClientID}
				if secret != nil {
					config.ClientSecret = secret.Peek()
					secret.Set("")
				}
				v.startAuth(target, status(), config, wait)
			}).Children(func() { ui.Text(label).Style(s.When(wait.visible.Get, s.Opacity(0))) })
		}, func() { uimotion.SpinnerIcon(15, "正在处理认证") })

	})
}

// 等待用户授权不占用资源库写队列。同一服务器仍使用写入守卫，退出先取消再等待回收。
func (v *screen) startAuth(server mcp.LocalServer, status oauth.LocalStatus, config oauth.Config, wait *waitSlot) {
	id := server.ID
	v.ctrl.mu.Lock()
	if v.ctrl.closed {
		v.ctrl.mu.Unlock()
		return
	}
	seq := v.ctrl.leaveSeq
	v.ctrl.writes.Add(1)
	v.ctrl.mu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	if status != 0 && status != oauth.SignedIn {
		if v.authNotes.Peek()[id] == loginCanceled {
			v.setAuthNotice(id, "")
		}
		v.logins[id] = cancel
	}
	keys := maps.Clone(v.busyKeys.Peek())
	keys[id] = true
	v.busyKeys.Set(keys)
	done := wait.waiter.Begin()
	work := func() {
		defer v.ctrl.writes.Done()
		defer cancel()
		session := v.authLib.OAuthSession(server)
		var msg string
		switch status {
		case 0:
		case oauth.SignedIn:
			result, err := v.ctrl.router.Logout(ctx, server)
			msg = cleanupNotice(result)
			if result.LocalCleared && err != nil {
				msg += "本地已退出，无法确认上游连接已关闭。请检查共享路由。"
			}
		default:
			err := session.Login(ctx, "", config, func(raw string) error { return v.openAuthorization(ctx, raw) })
			switch {
			case err != nil && ctx.Err() != nil:
				msg = loginCanceled
			case errors.Is(err, oauth.ErrStore):
				msg = "无法保存凭据。请检查系统钥匙串后重试。"
			case err != nil:
				msg = "登录失败。请核对服务器地址和客户端配置后重试。"
			}
		}
		next := v.readStatus(server, session)
		v.ctrl.mu.Lock()
		away := seq != v.ctrl.leaveSeq
		if away && status == oauth.SignedIn && msg == "" {
			v.ctrl.toastPending = true
		}
		if msg != "" && ctx.Err() == nil {
			v.ctrl.rememberFailure(id, &mcp.Failure{Reason: msg})
		}
		v.ctrl.mu.Unlock()
		done()
		v.publish(func() {
			delete(v.logins, id)
			keys := maps.Clone(v.busyKeys.Peek())
			delete(keys, id)
			v.busyKeys.Set(keys)
			if away {
				v.showToast()
			}
			v.ctrl.mu.Lock()
			delete(v.ctrl.unreported, id)
			v.ctrl.mu.Unlock()
			delete(v.rowErrors, id)
			v.setAuthNotice(id, msg)
			if msg != "" {
				v.uiCtx.Announce(msg)
			}
			r := *v.current.Peek()
			if next.newerThan(r.auth[id]) {
				r.auth = maps.Clone(r.auth)
				r.auth[id] = next
				v.current.Set(&r)
			}
		})
	}
	if v.logins[id] != nil {
		go work()
	} else {
		v.ctrl.enqueue(work)
	}
}
