package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func (h *Handler) consoleQQ(c echo.Context, path string) error {
	method := c.Request().Method
	s := h.svc.snowLumaStatus()
	switch path {
	case "qq/status":
		if method != "GET" {
			return consoleError(405)
		}
		return consoleOK(c, map[string]any{"available": true, "snowluma": map[string]any{"enabled": s.Enabled, "connected": s.Connected, "selfId": fmt.Sprint(s.SelfID), "lastError": func() string {
			if s.LastError != "" {
				return "连接异常，请检查账号与连接配置"
			}
			return ""
		}(), "lastEventAt": s.LastEvent}, "qqbot": map[string]any{"enabled": false, "connected": false, "available": false}})
	case "qq/probe":
		if method != "POST" {
			return consoleError(405)
		}
		return consoleOK(c, map[string]any{"ok": s.Connected, "waiting": s.Enabled && !s.Connected, "selfId": fmt.Sprint(s.SelfID), "nickname": ""})
	case "qq/snowluma":
		if method != "PUT" {
			return consoleError(405)
		}
		var body struct {
			Enabled bool   `json:"enabled"`
			WSURL   string `json:"wsUrl"`
			Token   string `json:"token"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if err := h.svc.UpdateConfig(func(cfg *config.Config) {
			cfg.Channels.SnowLuma.Enabled = body.Enabled
			if body.WSURL != "" {
				cfg.Channels.SnowLuma.WSURL = body.WSURL
			}
			if body.Token != "" && body.Token != "***" {
				cfg.Channels.SnowLuma.Token = body.Token
			}
		}); err != nil {
			return consoleInternal(err)
		}
		h.svc.stopSnowLuma()
		if body.Enabled {
			h.svc.startSnowLuma()
		}
		return consoleOK(c, map[string]any{"ok": true})
	case "snowluma/status":
		return consoleOK(c, map[string]any{"available": true, "state": s.State, "externalManaged": true, "wsUrl": s.WSURL, "connected": s.Connected, "hasToken": h.svc.Config().Channels.SnowLuma.Token != "", "lastError": "", "dockerOk": false, "image": map[string]any{"present": false}, "container": map[string]any{"exists": false, "running": false}, "consent": false, "configReady": s.WSURL != "", "configWarning": "外部 OneBot 连接；容器管理未接入此实例。"})
	}
	return consoleError(501)
}
func (h *Handler) consoleSocial(c echo.Context, path string) error {
	method := c.Request().Method
	parts := strings.Split(path, "/")
	if len(parts) < 2 {
		return consoleError(404)
	}
	platform := parts[0]
	action := parts[1]
	domain := ".x.com"
	policyPlatform := "x"
	if platform == "bili" {
		domain = ".bilibili.com"
		policyPlatform = "bilibili"
	}
	if action == "status" && method == "GET" {
		st := h.svc.st.Snapshot()
		d, err := readConsole(&st)
		if err != nil {
			return consoleInternal(err)
		}
		enabled, explicit := d.Settings[platform+".allowWrites"].(bool)
		if !explicit {
			enabled = true
		}
		logged, _ := d.Settings[platform+".loggedIn"].(bool)
		user, _ := d.Settings[platform+".username"].(string)
		return consoleOK(c, map[string]any{"available": true, "configured": logged, "loggedIn": logged, "username": user, "uname": user, "allowWrites": enabled, "bin": "browser", "binOk": h.svc.Config().Workbench.BrowserURL != "", "cachedCheckedAt": d.Settings[platform+".checkedAt"], "hint": "上次检测结果；当前登录状态请点击检测重新验证。"})
	}
	if action == "settings" && method == "PUT" {
		var body struct {
			AllowWrites bool `json:"allowWrites"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if err := h.mutateConsole(func(d *consoleState, st *store.State) error {
			d.Settings[platform+".allowWrites"] = body.AllowWrites
			h.svc.st.AppendEvent(st, "social_settings", platform, "", "owner", "")
			return nil
		}); err != nil {
			return consoleInternal(err)
		}
		if err := h.svc.UpdateConfig(func(cfg *config.Config) {
			if cfg.Channels.Connections == nil {
				cfg.Channels.Connections = map[string]config.ChannelConnection{}
			}
			conn := cfg.Channels.Connections[policyPlatform]
			if conn.Credentials == nil {
				conn.Credentials = map[string]any{}
			}
			conn.Credentials["allow_writes"] = body.AllowWrites
			cfg.Channels.Connections[policyPlatform] = conn
		}); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"ok": true})
	}
	if action == "login" && method == "POST" {
		var body struct {
			Cookie    string `json:"cookie"`
			AuthToken string `json:"authToken"`
			CT0       string `json:"ct0"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if platform == "x" && body.Cookie == "" {
			body.Cookie = "auth_token=" + body.AuthToken + "; ct0=" + body.CT0
		}
		cookies := ParseCookieHeader(domain, body.Cookie)
		if _, err := h.svc.SetBrowserCookies(c.Request().Context(), cookies); err != nil {
			return consoleInternal(err)
		}
		return h.consoleSocialProbe(c, platform)
	}
	if action == "probe" && method == "POST" {
		return h.consoleSocialProbe(c, platform)
	}
	if action == "extract-cookie" && method == "POST" {
		return h.consoleSocialProbe(c, platform)
	}
	if action == "logout" && method == "POST" {
		ctx, cancel := context.WithCancel(c.Request().Context())
		defer cancel()
		cdp, cleanup, err := h.svc.openBrowserTarget(ctx)
		if err != nil {
			return consoleInternal(err)
		}
		defer cleanup()
		names := []string{"auth_token", "ct0"}
		if platform == "bili" {
			names = []string{"SESSDATA", "bili_jct", "DedeUserID", "DedeUserID__ckMd5"}
		}
		for _, name := range names {
			if _, err := cdp.call("Network.deleteCookies", map[string]any{"name": name, "domain": domain}); err != nil {
				return consoleInternal(err)
			}
		}
		if err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
			d.Settings[platform+".loggedIn"] = false
			delete(d.Settings, platform+".username")
			return nil
		}); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"ok": true})
	}
	if action == "cmd" && method == "POST" {
		var body struct {
			Argv   []string `json:"argv"`
			DryRun bool     `json:"dryRun"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if len(body.Argv) == 0 {
			return consoleError(400)
		}
		write, err := SocialCommandIsWrite(policyPlatform, body.Argv)
		if err != nil {
			return consoleError(400)
		}
		st := h.svc.st.Snapshot()
		d, err := readConsole(&st)
		if err != nil {
			return consoleInternal(err)
		}
		allow, explicit := d.Settings[platform+".allowWrites"].(bool)
		if !explicit {
			allow = true
		}
		if write && (body.DryRun || !allow) {
			return consoleOK(c, map[string]any{"ok": true, "dryRun": true, "data": map[string]any{"argv": body.Argv, "platform": platform}, "output": "预演，未执行写操作"})
		}
		text, err := h.svc.SocialCommand(c.Request().Context(), policyPlatform, body.Argv)
		if err != nil {
			return consoleInternal(err)
		}
		return consoleSocialResult(c, text)
	}
	return consoleError(501)
}
func (h *Handler) consoleSocialProbe(c echo.Context, platform string) error {
	var raw string
	var err error
	var account map[string]any
	if platform == "bili" {
		raw, err = h.svc.biliAccount(c.Request().Context())
		if err == nil {
			err = json.Unmarshal([]byte(raw), &account)
		}
	} else {
		var result map[string]any
		result, err = h.svc.BrowserEval(c.Request().Context(), "https://x.com/home", `const link=document.querySelector('[data-testid="AppTabBar_Profile_Link"]'); const screen=link?.getAttribute('href')?.split('/').filter(Boolean)[0]; return {ok:!!screen,username:screen||''};`, false)
		if err == nil {
			account = result
			if value, ok := result["result"].(map[string]any); ok {
				account = value
			}
		}
	}
	if err != nil {
		return consoleInternal(err)
	}
	logged, _ := account["ok"].(bool)
	name, _ := account["username"].(string)
	if name == "" {
		name, _ = account["uname"].(string)
	}
	if err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
		d.Settings[platform+".loggedIn"] = logged
		d.Settings[platform+".username"] = name
		d.Settings[platform+".checkedAt"] = nowUTC()
		return nil
	}); err != nil {
		return consoleInternal(err)
	}
	return consoleOK(c, map[string]any{"ok": logged, "configured": logged, "loggedIn": logged, "username": name, "status": map[string]any{"configured": logged, "loggedIn": logged, "username": name}})
}
