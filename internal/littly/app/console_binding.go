package app

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

type consoleBindToken struct {
	Channel   string     `json:"channel"`
	CodeHash  string     `json:"codeHash"`
	Target    string     `json:"target"`
	ExpiresAt time.Time  `json:"expiresAt"`
	UsedAt    *time.Time `json:"usedAt,omitempty"`
}

func consoleBindChannel(channel string) string {
	switch channel {
	case "tg":
		return "telegram"
	case "qq", "qqp":
		return "snowluma"
	case "weixin":
		return "wechat"
	}
	return channel
}
func consoleReadBindings(st *store.State) ([]consoleBindToken, map[string]string, error) {
	tokens := []consoleBindToken{}
	identities := map[string]string{}
	if raw, ok := st.Meta["console.bind_tokens"]; ok {
		b, err := json.Marshal(raw)
		if err != nil {
			return nil, nil, err
		}
		if err = json.Unmarshal(b, &tokens); err != nil {
			return nil, nil, err
		}
	}
	if raw, ok := st.Meta["console.owner_identities"]; ok {
		b, err := json.Marshal(raw)
		if err != nil {
			return nil, nil, err
		}
		if err = json.Unmarshal(b, &identities); err != nil {
			return nil, nil, err
		}
	}
	return tokens, identities, nil
}
func (h *Handler) consoleBinding(c echo.Context, path string) error {
	method := c.Request().Method
	if path == "bind/status" && method == "GET" {
		st := h.svc.st.Snapshot()
		tokens, identities, err := consoleReadBindings(&st)
		if err != nil {
			return consoleInternal(err)
		}
		items := []map[string]any{}
		for channel, id := range identities {
			items = append(items, map[string]any{"channel": channel, "externalId": id})
		}
		pending := []map[string]any{}
		for _, t := range tokens {
			if t.UsedAt == nil && t.ExpiresAt.After(nowUTC()) {
				pending = append(pending, map[string]any{"channel": t.Channel, "kind": t.Channel + "_code", "expiresAt": t.ExpiresAt})
			}
		}
		return consoleOK(c, map[string]any{"identities": items, "items": items, "pending": pending})
	}
	if strings.HasPrefix(path, "bind/") && strings.HasSuffix(path, "/code") && method == "POST" {
		parts := strings.Split(path, "/")
		if len(parts) != 3 {
			return consoleError(404)
		}
		channel := consoleBindChannel(parts[1])
		switch channel {
		case "wechat", "snowluma", "telegram", "discord", "feishu", "slack":
		default:
			return consoleError(400)
		}
		random := make([]byte, 8)
		if _, err := rand.Read(random); err != nil {
			return consoleInternal(err)
		}
		code := strings.ToUpper(hex.EncodeToString(random))
		digest := sha256.Sum256([]byte(code))
		row := consoleBindToken{Channel: channel, CodeHash: hex.EncodeToString(digest[:]), Target: "owner", ExpiresAt: nowUTC().Add(5 * time.Minute)}
		err := h.svc.st.Mutate(func(st *store.State) error {
			tokens, _, err := consoleReadBindings(st)
			if err != nil {
				return err
			}
			out := []consoleBindToken{}
			for _, old := range tokens {
				if old.Channel != channel && old.UsedAt == nil && old.ExpiresAt.After(nowUTC()) {
					out = append(out, old)
				}
			}
			out = append(out, row)
			if st.Meta == nil {
				st.Meta = map[string]any{}
			}
			st.Meta["console.bind_tokens"] = out
			return nil
		})
		if err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"channel": channel, "kind": channel + "_code", "code": code, "expiresAt": row.ExpiresAt, "instruction": "在对应渠道私聊她发送：绑定 " + code})
	}
	if path == "bind/unbind" && method == "POST" {
		var body struct {
			Channel    string `json:"channel"`
			ExternalID string `json:"externalId"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		channel := consoleBindChannel(body.Channel)
		if channel == "wechat" {
			if current, _ := h.svc.st.Snapshot().Meta["wechat_owner_external_id"].(string); current == body.ExternalID {
				return consoleError(409)
			}
		}
		if body.ExternalID == "" {
			return consoleError(400)
		}
		err := h.svc.st.Mutate(func(st *store.State) error {
			_, identities, err := consoleReadBindings(st)
			if err != nil {
				return err
			}
			if identities[channel] != body.ExternalID {
				return consoleError(404)
			}
			delete(identities, channel)
			st.Meta["console.owner_identities"] = identities
			return nil
		})
		if err != nil {
			return err
		}
		return consoleOK(c, map[string]any{"ok": true, "unbound": body})
	}
	return consoleError(501)
}
