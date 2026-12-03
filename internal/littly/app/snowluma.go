package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/felinics/memoh/internal/littly/store"
	"math"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// SnowLumaStatus is the minimal state exposed to the UI and health checks.
type SnowLumaStatus struct {
	Enabled   bool   `json:"enabled"`
	Connected bool   `json:"connected"`
	Account   string `json:"account"`
	WSURL     string `json:"ws_url"`
	SelfID    int64  `json:"self_id,omitempty"`
	LastError string `json:"last_error,omitempty"`
	LastEvent string `json:"last_event,omitempty"`
	State     string `json:"state,omitempty"`
}

type SnowLumaClient struct {
	mu         sync.Mutex
	conn       *websocket.Conn
	writeMu    sync.Mutex
	status     SnowLumaStatus
	stop       chan struct{}
	seen       map[string]time.Time
	selfID     int64
	accountRef string
	verified   bool
	generation uint64
	pending    map[string]chan error
	ctx        context.Context
	cancel     context.CancelFunc
}

func (s *Service) startSnowLuma() {
	s.mu.Lock()
	cfg := s.cfg.Channels.SnowLuma
	if s.snowluma != nil || !cfg.Enabled {
		s.mu.Unlock()
		return
	}
	c := &SnowLumaClient{stop: make(chan struct{}), seen: map[string]time.Time{}, accountRef: cfg.AccountRef}
	c.status = SnowLumaStatus{Enabled: true, WSURL: cfg.WSURL, Account: cfg.AccountRef}
	s.snowluma = c
	s.mu.Unlock()
	go c.loop(s)
}

func (s *Service) stopSnowLuma() {
	s.mu.Lock()
	c := s.snowluma
	s.snowluma = nil
	s.mu.Unlock()
	if c != nil {
		close(c.stop)
		c.mu.Lock()
		if c.cancel != nil {
			c.cancel()
		}
		if c.conn != nil {
			_ = c.conn.Close()
		}
		c.mu.Unlock()
	}
}

func (s *Service) snowLumaStatus() SnowLumaStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snowLumaStatusLocked()
}

func (s *Service) snowLumaStatusLocked() SnowLumaStatus {
	if s.snowluma == nil {
		return SnowLumaStatus{Enabled: s.cfg.Channels.SnowLuma.Enabled, WSURL: s.cfg.Channels.SnowLuma.WSURL, Account: s.cfg.Channels.SnowLuma.AccountRef, State: "disabled"}
	}
	s.snowluma.mu.Lock()
	defer s.snowluma.mu.Unlock()
	st := s.snowluma.status
	if st.LastError == "account_mismatch" {
		st.State = "account_mismatch"
	} else if st.Connected {
		st.State = "connected"
	} else if strings.Contains(st.LastError, "connection refused") {
		st.State = "waiting_login"
	} else if st.Enabled {
		st.State = "disconnected"
	}
	return st
}

func (c *SnowLumaClient) loop(s *Service) {
	backoff := 5 * time.Second
	for {
		select {
		case <-c.stop:
			return
		default:
		}
		cfg := s.Config().Channels.SnowLuma
		u := cfg.WSURL
		if cfg.Token != "" {
			sep := "?"
			if strings.Contains(u, "?") {
				sep = "&"
			}
			u += sep + "access_token=" + url.QueryEscape(cfg.Token)
		}
		conn, _, err := websocket.DefaultDialer.Dial(u, nil)
		if err != nil {
			c.setStatus(false, err.Error())
			select {
			case <-c.stop:
				return
			case <-time.After(backoff):
			}
			if backoff < time.Minute {
				backoff *= 2
			}
			continue
		}
		c.mu.Lock()
		c.conn = conn
		c.ctx, c.cancel = context.WithCancel(context.Background())
		c.mu.Unlock()
		c.mu.Lock()
		c.verified = false
		c.generation++
		c.mu.Unlock()
		c.setStatus(false, "verifying_account")
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		backoff = 5 * time.Second
		// Verify identity; the account must never silently switch.
		c.send(map[string]any{"action": "get_login_info", "params": map[string]any{}, "echo": "login"})
		for {
			var ev map[string]any
			if err := conn.ReadJSON(&ev); err != nil {
				break
			}
			c.handle(s, ev)
		}
		c.mu.Lock()
		if c.conn == conn {
			c.conn = nil
		}
		c.mu.Unlock()
		_ = conn.Close()
		c.mu.Lock()
		if c.cancel != nil {
			c.cancel()
		}
		mismatch := c.status.LastError == "account_mismatch"
		c.verified = false
		c.generation++
		for id, ch := range c.pending {
			ch <- errors.New("connection closed")
			delete(c.pending, id)
		}
		c.mu.Unlock()
		if mismatch {
			return
		}
		c.setStatus(false, "disconnected")
		select {
		case <-c.stop:
			return
		case <-time.After(3 * time.Second):
		}
	}
}

func (c *SnowLumaClient) setStatus(connected bool, errText string) {
	c.mu.Lock()
	c.status.Connected = connected
	if errText != "" {
		c.status.LastError = errText
	}
	if connected {
		c.status.LastError = ""
	}
	if c.selfID != 0 {
		c.status.SelfID = c.selfID
	}
	c.mu.Unlock()
}

func (c *SnowLumaClient) send(v any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	c.mu.Lock()
	conn := c.conn
	c.mu.Unlock()
	if conn == nil {
		return errors.New("snowluma disconnected")
	}
	_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return conn.WriteJSON(v)
}

func (c *SnowLumaClient) handle(s *Service, ev map[string]any) {
	if ev["post_type"] == "meta_event" || ev["post_type"] == "notice" {
		return
	}
	if ev["post_type"] == "message_sent" {
		return
	}
	// Correlate OneBot action acknowledgements before processing messages.
	if echo, ok := ev["echo"].(string); ok && echo != "login" {
		c.mu.Lock()
		ch := c.pending[echo]
		if ch != nil {
			delete(c.pending, echo)
		}
		c.mu.Unlock()
		if ch != nil {
			ret, hasRet := asInt64(ev["retcode"])
			if ev["status"] == "ok" && (!hasRet || ret == 0) {
				ch <- nil
			} else {
				ch <- errors.New("onebot delivery rejected")
			}
			return
		}
	}
	if ev["echo"] == "login" {
		data, _ := ev["data"].(map[string]any)
		uid, ok := asInt64(data["user_id"])
		if ev["status"] == "failed" {
			ok = false
		}
		if ret, has := asInt64(ev["retcode"]); has && ret != 0 {
			ok = false
		}
		c.mu.Lock()
		if !ok || uid <= 0 || (c.accountRef != "" && c.accountRef != strconv.FormatInt(uid, 10)) {
			c.verified = false
			c.status.Connected = false
			c.status.LastError = "account_mismatch"
			if c.conn != nil {
				_ = c.conn.Close()
			}
			c.mu.Unlock()
			return
		}
		c.selfID = uid
		c.verified = true
		c.status.SelfID = uid
		c.status.Connected = true
		c.status.LastError = ""
		if c.conn != nil {
			_ = c.conn.SetReadDeadline(time.Time{})
		}
		c.mu.Unlock()
		return
	}
	c.mu.Lock()
	verified, account, generation := c.verified, c.selfID, c.generation
	turnCtx := c.ctx
	if turnCtx == nil {
		turnCtx = context.Background()
	}
	c.mu.Unlock()
	if !verified {
		return
	}
	if ev["post_type"] != "message" {
		return
	}
	msgType, _ := ev["message_type"].(string)
	if msgType != "private" && msgType != "group" {
		return
	}
	selfID, _ := asInt64(ev["self_id"])
	if selfID != account {
		return
	}
	userID, ok := asInt64(ev["user_id"])
	if !ok || userID <= 0 || userID == selfID {
		return
	}
	groupID, _ := asInt64(ev["group_id"])
	if msgType == "group" && groupID <= 0 {
		return
	}
	msgID := fmt.Sprintf("%v", ev["message_id"])
	key := fmt.Sprintf("%s:%s:%s", msgType, strconv.FormatInt(groupID, 10), msgID)
	if !c.firstSeen(key) {
		return
	}
	text, atBot := extractOneBotText(ev["message"], selfID)
	if msgType == "group" && s.Config().Channels.SnowLuma.GroupAtOnly && !atBot {
		return
	}
	if strings.TrimSpace(text) == "" {
		return
	}
	channel := "snowluma"
	ext := strconv.FormatInt(userID, 10)
	if msgType == "group" {
		ext = fmt.Sprintf("group:%d:user:%d", groupID, userID)
	}
	nick := ""
	if sender, ok := ev["sender"].(map[string]any); ok {
		nick, _ = sender["nickname"].(string)
	}
	if handled, err := s.ConsumeBinding(turnCtx, channel, ext, text); handled {
		if err != nil {
			s.log.Warn("littly: QQ binding rejected")
		}
		return
	}
	person, err := s.ResolveChannelPerson(channel, ext, nick)
	if err != nil {
		s.log.Warn("littly: snowluma ensure contact", "err", err)
		return
	}
	c.mu.Lock()
	c.status.LastEvent = time.Now().Format(time.RFC3339)
	c.mu.Unlock()
	go func() {
		reply, err := s.HandleChannelChatWithType(turnCtx, person, "snowluma:"+ext, channel, msgType, text)
		if err != nil || !reply.Replied || strings.TrimSpace(reply.Reply) == "" {
			return
		}
		c.mu.Lock()
		live := c.verified && c.generation == generation
		c.mu.Unlock()
		if live {
			_ = c.sendOneBotReply(msgType, userID, groupID, reply.Reply)
		}
	}()
}

func (c *SnowLumaClient) firstSeen(key string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	for k, t := range c.seen {
		if now.Sub(t) > time.Hour {
			delete(c.seen, k)
		}
	}
	if _, ok := c.seen[key]; ok {
		return false
	}
	c.seen[key] = now
	return true
}

func (c *SnowLumaClient) sendOneBotReply(msgType string, userID, groupID int64, text string) error {
	if msgType == "group" {
		msg := []map[string]any{{"type": "at", "data": map[string]any{"qq": strconv.FormatInt(userID, 10)}}, {"type": "text", "data": map[string]any{"text": " " + text}}}
		return c.sendConfirmed(map[string]any{"action": "send_group_msg", "params": map[string]any{"group_id": groupID, "message": msg}})
	}
	return c.sendConfirmed(map[string]any{"action": "send_private_msg", "params": map[string]any{"user_id": userID, "message": text}})
}

func (c *SnowLumaClient) sendConfirmed(action map[string]any) error {
	echo := store.NewID("qqsend")
	ch := make(chan error, 1)
	c.mu.Lock()
	if !c.verified {
		c.mu.Unlock()
		return errors.New("snowluma account unverified")
	}
	if c.pending == nil {
		c.pending = map[string]chan error{}
	}
	c.pending[echo] = ch
	c.mu.Unlock()
	defer func() { c.mu.Lock(); delete(c.pending, echo); c.mu.Unlock() }()
	action["echo"] = echo
	if err := c.send(action); err != nil {
		return err
	}
	select {
	case err := <-ch:
		return err
	case <-c.stop:
		return errors.New("snowluma stopped")
	case <-time.After(10 * time.Second):
		return errors.New("onebot acknowledgement timeout")
	}
}

func (s *Service) snowlumaSend(peopleID, content string) error {
	s.mu.Lock()
	c, cfg := s.snowluma, s.cfg.Channels.SnowLuma
	s.mu.Unlock()
	if c == nil || !cfg.Enabled {
		return deliveryUnavailable("snowluma disabled")
	}
	ext := ""
	if peopleID == "owner" {
		ext = cfg.OwnerExternalID
		if ext == "" {
			_ = s.st.View(func(st *store.State) error { ext = ownerIdentities(st)["snowluma"]; return nil })
		}
	} else if p, ok := s.st.GetPerson(peopleID); ok && p.Channel == "snowluma" {
		ext = p.ExternalID
	}
	var gid, uid int64
	if strings.HasPrefix(ext, "group:") {
		if n, _ := fmt.Sscanf(ext, "group:%d:user:%d", &gid, &uid); n != 2 || gid <= 0 || uid <= 0 {
			return deliveryUnavailable("invalid QQ group target")
		}
		return c.sendOneBotReply("group", uid, gid, content)
	}
	uid, err := strconv.ParseInt(ext, 10, 64)
	if err != nil || uid <= 0 {
		return deliveryUnavailable("QQ recipient not found")
	}
	return c.sendOneBotReply("private", uid, 0, content)
}

func asInt64(v any) (int64, bool) {
	switch x := v.(type) {
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) || x != math.Trunc(x) || math.Abs(x) > 9007199254740991 {
			return 0, false
		}
		return int64(x), true
	case int64:
		return x, true
	case int:
		return int64(x), true
	case string:
		n, err := strconv.ParseInt(x, 10, 64)
		return n, err == nil
	case json.Number:
		n, err := x.Int64()
		return n, err == nil
	default:
		return 0, false
	}
}

func extractOneBotText(message any, selfID int64) (text string, atBot bool) {
	switch m := message.(type) {
	case string:
		text = m
		if selfID != 0 && strings.Contains(m, fmt.Sprintf("[CQ:at,qq=%d]", selfID)) {
			atBot = true
		}
		return text, atBot
	case []any:
		var b strings.Builder
		for _, seg := range m {
			sm, ok := seg.(map[string]any)
			if !ok {
				continue
			}
			typ, _ := sm["type"].(string)
			data, _ := sm["data"].(map[string]any)
			switch typ {
			case "text":
				if s, ok := data["text"].(string); ok {
					b.WriteString(s)
				}
			case "at":
				if q, ok := asInt64(data["qq"]); ok && q == selfID {
					atBot = true
				}
			case "image":
				b.WriteString("[图片]")
			}
		}
		return b.String(), atBot
	}
	return "", false
}
