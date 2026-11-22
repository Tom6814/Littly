package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type BrowserCookie struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Domain string `json:"domain"`
	Path   string `json:"path"`
	Secure bool   `json:"secure"`
}

// SetBrowserCookies writes login cookies into the persistent browser profile.
func (s *Service) SetBrowserCookies(ctx context.Context, cookies []BrowserCookie) (int, error) {
	if len(cookies) == 0 || len(cookies) > 100 {
		return 0, fmt.Errorf("cookie count must be between 1 and 100")
	}
	for _, ck := range cookies {
		domain := strings.TrimPrefix(ck.Domain, ".")
		if !socialHost(domain) || strings.ContainsAny(ck.Name, ";\r\n\x00") || strings.TrimSpace(ck.Name) == "" || len(ck.Value) > 16384 || strings.ContainsAny(ck.Value, "\r\n\x00") || ck.Path != "" && !strings.HasPrefix(ck.Path, "/") {
			return 0, fmt.Errorf("invalid account cookie scope")
		}
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cdp, cleanup, err := s.openBrowserTarget(c)
	if err != nil {
		return 0, err
	}
	defer cleanup()
	n := 0
	for _, ck := range cookies {
		if strings.TrimSpace(ck.Name) == "" || ck.Domain == "" {
			continue
		}
		path := ck.Path
		if path == "" {
			path = "/"
		}
		params := map[string]any{"name": ck.Name, "value": ck.Value, "domain": ck.Domain, "path": path, "secure": true, "expires": float64(time.Now().Add(30 * 24 * time.Hour).Unix())}
		res, err := cdp.call("Network.setCookie", params)
		if err != nil {
			return n, err
		}
		var result struct {
			Success bool `json:"success"`
		}
		if json.Unmarshal(res, &result) != nil || !result.Success {
			return n, fmt.Errorf("browser rejected cookie")
		}
		n++
	}
	return n, nil
}

// ParseCookieHeader turns a browser cookie header into domain-scoped cookies.
func ParseCookieHeader(domain, header string) []BrowserCookie {
	out := make([]BrowserCookie, 0)
	for _, part := range strings.Split(header, ";") {
		kv := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(kv) != 2 || strings.TrimSpace(kv[0]) == "" {
			continue
		}
		out = append(out, BrowserCookie{Name: strings.TrimSpace(kv[0]), Value: strings.TrimSpace(kv[1]), Domain: domain, Path: "/", Secure: true})
	}
	return out
}
