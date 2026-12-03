package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/felinics/memoh/internal/littly/store"
)

type cdpConn struct {
	restrictAccount bool
	guardRequests   bool
	ctx             context.Context
	mu              sync.Mutex
	conn            *websocket.Conn
	id              int
}

type cdpTarget struct {
	ID                   string `json:"id"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

// Browse opens a URL in her headless Chrome, returns page text and optionally
// saves a screenshot artifact under home/browser.
func (s *Service) Browse(ctx context.Context, rawURL string, screenshot bool) (map[string]any, error) {
	cfg := s.Config()
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, fmt.Errorf("url is required")
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("only http(s) urls are allowed")
	}
	if err := validateBrowserURL(ctx, rawURL, false); err != nil {
		return nil, err
	}
	if s.hostTools != nil {
		return s.browseHostWorkspace(ctx, rawURL, screenshot)
	}
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cdp, cleanup, err := s.openBrowserTarget(c, true)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if err := waitBrowserReady(c, cdp, rawURL, false); err != nil {
		return nil, err
	}
	textRes, err := cdp.call("Runtime.evaluate", map[string]any{
		"expression":    "({title:document.title, text:document.body?document.body.innerText:''})",
		"returnByValue": true,
	})
	if err != nil {
		return nil, err
	}
	var ev struct {
		Result struct {
			Value struct {
				Title string `json:"title"`
				Text  string `json:"text"`
			} `json:"value"`
		} `json:"result"`
	}
	_ = json.Unmarshal(textRes, &ev)
	text := ev.Result.Value.Text
	if len([]rune(text)) > 20000 {
		text = string([]rune(text)[:20000]) + "…"
	}
	out := map[string]any{"url": rawURL, "title": ev.Result.Value.Title, "text": text}
	if screenshot {
		shot, err := cdp.call("Page.captureScreenshot", map[string]any{"format": "png"})
		if err != nil {
			return out, err
		}
		var img struct {
			Data string `json:"data"`
		}
		if err := json.Unmarshal(shot, &img); err != nil || img.Data == "" {
			return out, fmt.Errorf("empty screenshot")
		}
		png, err := base64.StdEncoding.DecodeString(img.Data)
		if err != nil {
			return out, err
		}
		rel := path.Join("home", "browser", time.Now().Format("20060102-150405")+".png")
		clean := path.Clean("/" + rel)
		full := cfg.Workbench.Dir + clean
		if err := os.MkdirAll(path.Dir(full), 0o755); err != nil {
			return out, err
		}
		if err := os.WriteFile(full, png, 0o644); err != nil {
			return out, err
		}
		art := store.Artifact{ID: store.NewID("art"), Kind: "screenshot", Title: "网页截图：" + ev.Result.Value.Title, Path: rel, Bytes: int64(len(png)), CreatedAt: nowUTC()}
		_ = s.st.Mutate(func(st *store.State) error {
			st.Artifacts = append(st.Artifacts, art)
			s.st.AppendEvent(st, "browser", "截了一张网页", rawURL, "", "")
			return nil
		})
		out["screenshot"] = rel
		out["artifact_id"] = art.ID
	}
	return out, nil
}

func (c *cdpConn) call(method string, params any) (json.RawMessage, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ctx != nil {
		if err := c.ctx.Err(); err != nil {
			return nil, err
		}
	}
	c.id++
	id := c.id
	msg := map[string]any{"id": id, "method": method}
	if params != nil {
		msg["params"] = params
	}
	_ = c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err := c.conn.WriteJSON(msg); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(15 * time.Second)
	if c.ctx != nil {
		if d, ok := c.ctx.Deadline(); ok && d.Before(deadline) {
			deadline = d
		}
	}
	for {
		_ = c.conn.SetReadDeadline(deadline)
		var raw json.RawMessage
		if err := c.conn.ReadJSON(&raw); err != nil {
			return nil, err
		}
		var env struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			continue
		}
		if env.ID != id {
			var event struct {
				Method string `json:"method"`
				Params struct {
					RequestID string `json:"requestId"`
					Request   struct {
						URL string `json:"url"`
					} `json:"request"`
				} `json:"params"`
			}
			if c.guardRequests && json.Unmarshal(raw, &event) == nil && event.Method == "Fetch.requestPaused" {
				c.id++
				method := "Fetch.continueRequest"
				params := map[string]any{"requestId": event.Params.RequestID}
				requestURL := event.Params.Request.URL
				// Platform assets use separate public CDN domains, while navigation
				// and account-bearing API traffic remain within the social scope.
				asset, _ := url.Parse(requestURL)
				assetHost := ""
				if asset != nil {
					assetHost = strings.ToLower(asset.Hostname())
				}
				cdn := false
				for _, domain := range []string{"twimg.com", "hdslb.com", "bilivideo.com"} {
					cdn = cdn || assetHost == domain || strings.HasSuffix(assetHost, "."+domain)
				}
				if err := validateBrowserURL(c.ctx, requestURL, c.restrictAccount && !cdn); err != nil {
					method = "Fetch.failRequest"
					params["errorReason"] = "BlockedByClient"
				}
				if err := c.conn.WriteJSON(map[string]any{"id": c.id, "method": method, "params": params}); err != nil {
					return nil, err
				}
			}
			continue
		}
		if env.Error != nil {
			return nil, fmt.Errorf("browser command failed")
		}
		return env.Result, nil
	}
}

func (s *Service) BrowserStatus(ctx context.Context) map[string]any {
	base := strings.TrimRight(s.Config().Workbench.BrowserURL, "/")
	out := map[string]any{"url": base, "ok": false}
	if base == "" {
		return out
	}
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(c, http.MethodGet, base+"/json/version", nil)
	req.Host = "localhost"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		out["error"] = err.Error()
		return out
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	out["ok"] = resp.StatusCode == 200
	out["version"] = string(b)
	return out
}

// The workbench UI and the model share the host's persistent browser; server
// mode must never open the standalone Chrome endpoint or temporary tabs.
func (s *Service) browseHostWorkspace(ctx context.Context, rawURL string, screenshot bool) (map[string]any, error) {
	call := func(tool string, args map[string]any) (map[string]any, error) {
		request, _ := json.Marshal(map[string]any{"group": "browser", "action": "call", "tool": tool, "arguments": args})
		text, err := s.hostTools.Execute(ctx, "host_runtime_tools", request, "interactive")
		if err != nil {
			return nil, err
		}
		var result map[string]any
		if err := json.Unmarshal([]byte(text), &result); err != nil {
			return nil, err
		}
		if failed, ok := result["isError"].(bool); ok && failed {
			return nil, fmt.Errorf("workspace browser reported failure")
		}
		return result, nil
	}
	if _, err := call("browser_action", map[string]any{"action": "navigate", "url": rawURL}); err != nil {
		return nil, err
	}
	observed, err := call("browser_observe", map[string]any{"observe": "get_content"})
	if err != nil {
		return nil, err
	}
	text, _ := observed["content"].(string)
	out := map[string]any{"url": rawURL, "text": text, "workspace_mode": s.WorkbenchMode(), "persistent": true}
	if screenshot {
		result, err := call("browser_observe", map[string]any{"observe": "screenshot"})
		if err != nil {
			return nil, err
		}
		out["workspace_screenshot"] = result["path"]
	}
	return out, nil
}
