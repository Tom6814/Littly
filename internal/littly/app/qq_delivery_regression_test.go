package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestQQDeliveryUsesPersonTargetAndWaitsForPlatformReceipt(t *testing.T) {
	up := websocket.Upgrader{}
	observed := make(chan map[string]any, 1)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		var action map[string]any
		if ws.ReadJSON(&action) != nil {
			return
		}
		observed <- action
		<-release
		_ = ws.WriteJSON(map[string]any{"echo": action["echo"], "status": "ok", "retcode": 0, "data": map[string]any{"message_id": 123}})
	}))
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	s := newTestService(t)
	p, err := s.EnsureContact("snowluma", "4242", "friend")
	if err != nil {
		t.Fatal(err)
	}
	c := &SnowLumaClient{conn: ws, verified: true, stop: make(chan struct{}), pending: map[string]chan error{}}
	s.mu.Lock()
	s.snowluma = c
	s.cfg.Channels.SnowLuma.Enabled = true
	s.cfg.Channels.SnowLuma.OwnerExternalID = "9999"
	s.mu.Unlock()
	go func() {
		var response map[string]any
		if ws.ReadJSON(&response) == nil {
			c.handle(s, response)
		}
	}()
	done := make(chan error, 1)
	go func() { done <- s.deliverChannel(context.Background(), "snowluma", p.ID, "", "hello") }()
	select {
	case action := <-observed:
		b, _ := json.Marshal(action["params"])
		if !strings.Contains(string(b), "4242") || strings.Contains(string(b), "9999") {
			t.Fatalf("wrong target: %s", b)
		}
	case <-time.After(time.Second):
		t.Fatal("missing action")
	}
	select {
	case err := <-done:
		t.Fatalf("delivery returned before receipt: %v", err)
	default:
	}
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("receipt not correlated")
	}
}
