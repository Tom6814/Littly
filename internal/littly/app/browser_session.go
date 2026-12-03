package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/gorilla/websocket"
)

func socialHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, domain := range []string{"x.com", "twitter.com", "bilibili.com"} {
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}

func validateBrowserURL(ctx context.Context, raw string, authenticated bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("invalid browser URL")
	}
	if authenticated && (u.Scheme != "https" || !socialHost(u.Hostname()) || u.Port() != "" && u.Port() != "443") {
		return fmt.Errorf("browser account scope denied")
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, u.Hostname())
	if err != nil || len(ips) == 0 {
		return fmt.Errorf("browser destination unavailable")
	}
	for _, ip := range ips {
		if !ip.IP.IsGlobalUnicast() || ip.IP.IsPrivate() || ip.IP.IsLoopback() || ip.IP.IsLinkLocalUnicast() {
			return fmt.Errorf("browser destination denied")
		}
	}
	return nil
}

// openBrowserTarget always starts blank: policy checks run before navigation.
// Cleanup is registered before dialing, so failed handshakes cannot leak tabs.
func (s *Service) openBrowserTarget(ctx context.Context, isolated ...bool) (*cdpConn, func(), error) {
	if s.hostTools != nil {
		return nil, nil, fmt.Errorf("server mode uses the persistent workspace browser through host_runtime_tools")
	}
	if len(isolated) > 0 && isolated[0] {
		return s.openIsolatedBrowserTarget(ctx)
	}
	base := strings.TrimRight(s.Config().Workbench.BrowserURL, "/")
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, nil, fmt.Errorf("browser is not configured")
	}
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, base+"/json/new?about:blank", nil)
	if err != nil {
		return nil, nil, err
	}
	req.Host = "localhost"
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("browser unavailable")
	}
	var target cdpTarget
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&target)
	resp.Body.Close()
	if resp.StatusCode/100 != 2 || err != nil || target.ID == "" {
		return nil, nil, fmt.Errorf("invalid browser target response")
	}
	cleanup := func() {
		c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		r, e := http.NewRequestWithContext(c, http.MethodGet, base+"/json/close/"+url.PathEscape(target.ID), nil)
		if e != nil {
			return
		}
		r.Host = "localhost"
		if res, e := client.Do(r); e == nil {
			io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
			res.Body.Close()
		}
	}
	parts, err := url.Parse(target.WebSocketDebuggerURL)
	if err != nil || parts.Path == "" || parts.Scheme != "ws" && parts.Scheme != "wss" {
		cleanup()
		return nil, nil, fmt.Errorf("invalid browser websocket response")
	}
	addr := u.Host
	if u.Port() == "" {
		addr = net.JoinHostPort(u.Hostname(), "9222")
	}
	dialer := websocket.Dialer{HandshakeTimeout: 5 * time.Second, NetDialContext: func(c context.Context, n, _ string) (net.Conn, error) { return (&net.Dialer{}).DialContext(c, n, addr) }}
	ws, handshake, err := dialer.DialContext(ctx, "ws://localhost:9223"+parts.RequestURI(), nil)
	if handshake != nil && handshake.Body != nil {
		handshake.Body.Close()
	}
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("browser connection failed")
	}
	ws.SetReadLimit(8 << 20)
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	return &cdpConn{conn: ws, ctx: ctx}, func() { stop(); ws.Close(); cleanup() }, nil
}

func waitBrowserReady(ctx context.Context, c *cdpConn, rawURL string, authenticated bool) error {
	c.guardRequests = true
	c.restrictAccount = authenticated
	if _, err := c.call("Fetch.enable", map[string]any{"patterns": []any{map[string]any{"urlPattern": "*", "requestStage": "Request"}}}); err != nil {
		return err
	}

	if _, err := c.call("Page.enable", nil); err != nil {
		return err
	}
	res, err := c.call("Page.navigate", map[string]any{"url": rawURL})
	if err != nil {
		return err
	}
	var nav struct {
		ErrorText string `json:"errorText"`
	}
	if json.Unmarshal(res, &nav) != nil || nav.ErrorText != "" {
		return fmt.Errorf("browser navigation failed")
	}
	for {
		res, err = c.call("Runtime.evaluate", map[string]any{"expression": "({ready:document.readyState,url:location.href})", "returnByValue": true})
		if err != nil {
			return err
		}
		var ev struct {
			Result struct {
				Value struct{ Ready, URL string } `json:"value"`
			} `json:"result"`
		}
		if json.Unmarshal(res, &ev) != nil {
			return fmt.Errorf("invalid browser readiness response")
		}
		if ev.Result.Value.URL != "" && ev.Result.Value.URL != "about:blank" {
			if err := validateBrowserURL(ctx, ev.Result.Value.URL, authenticated); err != nil {
				return err
			}
			if ev.Result.Value.Ready == "interactive" || ev.Result.Value.Ready == "complete" {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// Public browsing uses a disposable incognito context. It cannot borrow the
// persistent social account cookies or leave a service worker in that profile.
func (s *Service) openIsolatedBrowserTarget(ctx context.Context) (*cdpConn, func(), error) {
	base := strings.TrimRight(s.Config().Workbench.BrowserURL, "/")
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.Scheme != "http" && u.Scheme != "https" {
		return nil, nil, fmt.Errorf("browser is not configured")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/json/version", nil)
	if err != nil {
		return nil, nil, err
	}
	req.Host = "localhost"
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("browser unavailable")
	}
	var version cdpTarget
	err = json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&version)
	resp.Body.Close()
	if err != nil || resp.StatusCode != 200 {
		return nil, nil, fmt.Errorf("invalid browser version")
	}
	addr := u.Host
	if u.Port() == "" {
		addr = net.JoinHostPort(u.Hostname(), "9222")
	}
	dial := func(raw string) (*websocket.Conn, error) {
		parts, err := url.Parse(raw)
		if err != nil || parts.Path == "" {
			return nil, fmt.Errorf("invalid browser websocket")
		}
		d := websocket.Dialer{HandshakeTimeout: 5 * time.Second, NetDialContext: func(c context.Context, n, _ string) (net.Conn, error) { return (&net.Dialer{}).DialContext(c, n, addr) }}
		ws, _, err := d.DialContext(ctx, "ws://localhost:9223"+parts.RequestURI(), nil)
		if ws != nil {
			ws.SetReadLimit(8 << 20)
		}
		return ws, err
	}
	browser, err := dial(version.WebSocketDebuggerURL)
	if err != nil {
		return nil, nil, fmt.Errorf("browser connection failed")
	}
	owner := &cdpConn{conn: browser, ctx: ctx}
	stopOwner := context.AfterFunc(ctx, func() { browser.Close() })
	raw, err := owner.call("Target.createBrowserContext", map[string]any{"disposeOnDetach": true})
	var contextResult struct {
		ID string `json:"browserContextId"`
	}
	if err != nil || json.Unmarshal(raw, &contextResult) != nil || contextResult.ID == "" {
		stopOwner()
		browser.Close()
		return nil, nil, fmt.Errorf("browser isolation unavailable")
	}
	// disposeOnDetach guarantees cleanup even when the parent request is canceled.
	cleanup := func() { stopOwner(); browser.Close() }
	raw, err = owner.call("Target.createTarget", map[string]any{"url": "about:blank", "browserContextId": contextResult.ID})
	var target struct {
		ID string `json:"targetId"`
	}
	if err != nil || json.Unmarshal(raw, &target) != nil || target.ID == "" {
		cleanup()
		return nil, nil, fmt.Errorf("browser target unavailable")
	}
	ws, err := dial("ws://localhost/devtools/page/" + target.ID)
	if err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("browser target connection failed")
	}
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	return &cdpConn{conn: ws, ctx: ctx}, func() { stop(); ws.Close(); cleanup() }, nil
}
