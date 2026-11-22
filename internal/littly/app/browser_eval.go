package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// BrowserEval opens a URL in her persistent headless browser and evaluates a
// script in the page context. This runs with her own login cookies, so the AI
// can read/post/update her own accounts without asking the user.
func (s *Service) BrowserEval(ctx context.Context, rawURL, script string, screenshot bool) (map[string]any, error) {
	rawURL = strings.TrimSpace(rawURL)
	script = strings.TrimSpace(script)
	if rawURL == "" || script == "" {
		return nil, fmt.Errorf("url and script are required")
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, fmt.Errorf("only http(s) urls are allowed")
	}
	if err := validateBrowserURL(ctx, rawURL, true); err != nil {
		return nil, err
	}
	c, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	cdp, cleanup, err := s.openBrowserTarget(c)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	if err := waitBrowserReady(c, cdp, rawURL, true); err != nil {
		return nil, err
	}
	wrapped := "(async () => { " + script + " })()"
	res, err := cdp.call("Runtime.evaluate", map[string]any{"expression": wrapped, "awaitPromise": true, "returnByValue": true})
	if err != nil {
		return nil, err
	}
	var ev struct {
		Result struct {
			Value any `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(res, &ev); err != nil {
		return nil, fmt.Errorf("invalid script response")
	}
	if ev.ExceptionDetails != nil {
		return nil, fmt.Errorf("browser script failed")
	}
	out := map[string]any{"url": rawURL, "result": ev.Result.Value}
	title, _ := cdp.call("Runtime.evaluate", map[string]any{"expression": "document.title", "returnByValue": true})
	out["title_raw"] = string(title)
	if screenshot {
		shot, err := cdp.call("Page.captureScreenshot", map[string]any{"format": "png"})
		if err == nil {
			var img struct {
				Data string `json:"data"`
			}
			if json.Unmarshal(shot, &img) == nil && img.Data != "" {
				out["screenshot_base64_len"] = len(img.Data)
			}
		}
	}
	return out, nil
}
