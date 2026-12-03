package app

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

const sessionCookie = "littly_session"

func (h *Handler) adminToken() (string, error) {
	if token := strings.TrimSpace(os.Getenv("LITTLY_ADMIN_TOKEN")); token != "" {
		return token, nil
	}
	path := filepath.Join(h.svc.dataDir, "admin-token")
	if raw, err := os.ReadFile(path); err == nil && strings.TrimSpace(string(raw)) != "" {
		return strings.TrimSpace(string(raw)), nil
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if os.IsExist(err) {
		raw, err := os.ReadFile(path)
		return strings.TrimSpace(string(raw)), err
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := f.WriteString(token); err != nil {
		return "", err
	}
	h.svc.log.Info("Littly admin token initialized", "path", path)
	return token, nil
}

func secureEqual(a, b string) bool {
	return a != "" && b != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// requestIsHTTPS reports whether this request reached the app over TLS, either
// directly or through a reverse proxy that set X-Forwarded-Proto. The session
// cookie must be marked Secure only when the browser is actually on HTTPS: a
// Secure cookie is dropped over plain HTTP, which silently breaks login on a
// direct-IP deployment.
func requestIsHTTPS(c echo.Context) bool {
	if c.Request().TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(c.Request().Header.Get("X-Forwarded-Proto")), "https")
}

func sessionMAC(secret, body string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(body))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func (h *Handler) publicOrigins(c echo.Context) []string {
	if configured := strings.TrimSpace(os.Getenv("LITTLY_PUBLIC_ORIGIN")); configured != "" {
		var out []string
		for _, part := range strings.Split(configured, ",") {
			if v := strings.TrimRight(strings.TrimSpace(part), "/"); v != "" {
				out = append(out, v)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	scheme := "http"
	if c.Request().TLS != nil {
		scheme = "https"
	}
	return []string{scheme + "://" + c.Request().Host}
}

func (h *Handler) publicOrigin(c echo.Context) string {
	return h.publicOrigins(c)[0]
}

func (h *Handler) originAllowed(c echo.Context, origin string) bool {
	for _, allowed := range h.publicOrigins(c) {
		if strings.EqualFold(origin, allowed) {
			return true
		}
	}
	return false
}

func (h *Handler) sessionSecret(token string) string {
	st := h.svc.st.Snapshot()
	epoch, _ := st.Meta["auth.session_epoch"].(string)
	return token + "\x00" + epoch
}

func (h *Handler) authorized(c echo.Context) bool {
	token, err := h.adminToken()
	if err != nil {
		return false
	}
	if secureEqual(strings.TrimPrefix(c.Request().Header.Get("Authorization"), "Bearer "), token) {
		return true
	}
	cookie, err := c.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	body, sig, ok := strings.Cut(cookie.Value, ".")
	if !ok || !secureEqual(sig, sessionMAC(h.sessionSecret(token), body)) {
		return false
	}
	expiry, err := strconv.ParseInt(body, 10, 64)
	return err == nil && time.Now().Unix() < expiry
}

// Protect the entire API, including console compatibility handlers. A separate
// bridge identity can only submit inbound messages and voice turns/end events.
func (h *Handler) authenticate(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		path := c.Request().URL.Path
		if strings.HasPrefix(path, "/littly/api/") {
			c.Response().Header().Set("Cache-Control", "no-store")
		}
		if path == "/littly/api/auth/login" || path == "/littly/api/auth/logout" {
			if origin := c.Request().Header.Get("Origin"); origin != "" && !h.originAllowed(c, origin) {
				return c.JSON(403, map[string]string{"error": "origin_not_allowed"})
			}
			if c.Request().Header.Get("Sec-Fetch-Site") == "cross-site" {
				return c.JSON(403, map[string]string{"error": "cross_site_request_forbidden"})
			}
		}
		if !strings.HasPrefix(path, "/littly/api/") {
			return next(c)
		}
		if path == "/littly/api/auth/login" || path == "/littly/api/auth/status" || path == "/littly/api/auth/session" || path == "/littly/api/auth/logout" || path == "/littly/api/ready" {
			return next(c)
		}
		if path == "/littly/api/channel/inbound" || path == "/littly/api/channel/bind-owner" || path == "/littly/api/call/turn" || path == "/littly/api/call/config" || path == "/littly/api/call/ended" {
			bridge := strings.TrimSpace(os.Getenv("LITTLY_BRIDGE_TOKEN"))
			if secureEqual(c.Request().Header.Get("X-Littly-Bridge-Token"), bridge) {
				return next(c)
			}
		}
		if !h.authorized(c) {
			return c.JSON(http.StatusUnauthorized, map[string]any{"error": "authentication_required"})
		}
		isSafeMethod := c.Request().Method == http.MethodGet || c.Request().Method == http.MethodHead || c.Request().Method == http.MethodOptions
		cookieAuth := c.Request().Header.Get("Authorization") == ""
		if cookieAuth && !isSafeMethod && c.Request().Header.Get("Origin") == "" {
			return c.JSON(http.StatusForbidden, map[string]string{"error": "origin_required"})
		}
		if c.Request().Header.Get("Sec-Fetch-Site") == "cross-site" && c.Request().Method != http.MethodGet && c.Request().Method != http.MethodHead {
			return c.JSON(http.StatusForbidden, map[string]string{"error": "cross_site_request_forbidden"})
		}
		if origin := c.Request().Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !h.originAllowed(c, u.Scheme+"://"+u.Host) {
				return c.JSON(http.StatusForbidden, map[string]any{"error": "origin_not_allowed"})
			}
		}
		return next(c)
	}
}
func (h *Handler) authStatus(c echo.Context) error {
	if !h.authorized(c) {
		return c.JSON(200, map[string]any{"authenticated": false, "user": nil})
	}
	return c.JSON(200, map[string]any{"authenticated": true, "user": map[string]any{"id": "owner", "username": h.svc.Person().DisplayName, "role": "admin"}})
}
func (h *Handler) authLogin(c echo.Context) error {
	var body struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := c.Bind(&body); err != nil {
		return c.JSON(400, map[string]string{"error": "bad_json"})
	}
	token, err := h.adminToken()
	if err != nil {
		return fmt.Errorf("initialize authentication: %w", err)
	}
	input := body.Token
	if input == "" {
		input = body.Password
	}
	if !secureEqual(input, token) {
		return c.JSON(401, map[string]string{"error": "invalid_credentials"})
	}
	expiry := time.Now().Add(24 * time.Hour)
	encoded := strconv.FormatInt(expiry.Unix(), 10)
	c.SetCookie(&http.Cookie{Name: sessionCookie, Value: encoded + "." + sessionMAC(h.sessionSecret(token), encoded), Path: "/", Expires: expiry, HttpOnly: true, Secure: requestIsHTTPS(c), SameSite: http.SameSiteStrictMode})
	return h.authSessionResponse(c)
}
func (h *Handler) authSessionResponse(c echo.Context) error {
	return c.JSON(200, map[string]any{"ok": true, "authenticated": true, "user": map[string]any{"id": "owner", "username": h.svc.Person().DisplayName, "role": "admin"}})
}
func (h *Handler) authLogout(c echo.Context) error {
	if !h.authorized(c) {
		return c.JSON(401, map[string]string{"error": "authentication_required"})
	}
	fresh := make([]byte, 32)
	if _, err := rand.Read(fresh); err != nil {
		return err
	}
	if err := h.svc.st.Mutate(func(st *store.State) error {
		if st.Meta == nil {
			st.Meta = map[string]any{}
		}
		st.Meta["auth.session_epoch"] = hex.EncodeToString(fresh)
		return nil
	}); err != nil {
		return err
	}
	c.SetCookie(&http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode})
	return c.JSON(200, map[string]bool{"ok": true})
}
