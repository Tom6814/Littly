package app

import (
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
)

// The public browser never receives the bridge secret. The authenticated core
// proxies the finite WeChat lifecycle API and injects the service identity.
func (h *Handler) wechatProxy(c echo.Context) error {
	path := c.Param("*")
	allowed := map[string]bool{"status": true, "qr/start": true, "qr/status": true, "qr/cancel": true, "config": true, "logout": true, "friend-qr": true}
	if !allowed[path] {
		return c.JSON(404, map[string]string{"error": "unknown_wechat_operation"})
	}
	token := strings.TrimSpace(os.Getenv("LITTLY_BRIDGE_TOKEN"))
	if token == "" {
		return c.JSON(503, map[string]string{"error": "wechat_bridge_not_configured"})
	}
	base := strings.TrimRight(os.Getenv("LITTLY_WECHAT_URL"), "/")
	if base == "" {
		base = "http://littly-wechat:3200"
	}
	target := base + "/" + path
	if c.QueryString() != "" {
		target += "?" + c.QueryString()
	}
	req, err := http.NewRequestWithContext(c.Request().Context(), c.Request().Method, target, io.LimitReader(c.Request().Body, 1<<20))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Littly-Bridge-Token", token)
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(req)
	if err != nil {
		return c.JSON(502, map[string]string{"error": "wechat_bridge_unavailable"})
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return err
	}
	return c.Blob(response.StatusCode, "application/json", data)
}
