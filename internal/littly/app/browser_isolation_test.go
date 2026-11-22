package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestPublicBrowserContextDisposedOnConnectionClose(t *testing.T) {
	s := newTestService(t)
	var disposed atomic.Bool
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/version" {
			json.NewEncoder(w).Encode(cdpTarget{WebSocketDebuggerURL: "ws://localhost/devtools/browser/owner"})
			return
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			var msg struct {
				ID     int            `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			if ws.ReadJSON(&msg) != nil {
				if strings.Contains(r.URL.Path, "browser") {
					disposed.Store(true)
				}
				return
			}
			result := map[string]any{}
			switch msg.Method {
			case "Target.createBrowserContext":
				if msg.Params["disposeOnDetach"] != true {
					t.Error("context can leak")
				}
				result["browserContextId"] = "isolated"
			case "Target.createTarget":
				if msg.Params["browserContextId"] != "isolated" {
					t.Error("borrowed default profile")
				}
				result["targetId"] = "page"
			}
			ws.WriteJSON(map[string]any{"id": msg.ID, "result": result})
		}
	}))
	defer server.Close()
	s.cfg.Workbench.BrowserURL = server.URL
	c, cleanup, err := s.openBrowserTarget(context.Background(), true)
	if err != nil {
		t.Fatal(err)
	}
	if c == nil {
		t.Fatal("missing page")
	}
	cleanup()
	deadline := time.Now().Add(time.Second)
	for !disposed.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !disposed.Load() {
		t.Fatal("context owner remained attached")
	}
}
