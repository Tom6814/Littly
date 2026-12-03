package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestWebTranscriptHidesSystemAndToolControlMessages(t *testing.T) {
	s := newTestService(t)
	for i, msg := range []store.Message{
		{ID: "control-system", PeopleID: OwnerID, ConversationID: "web:owner", Channel: "web", Role: "system", Content: "预约内部调度指令 SECRET-CONTROL"},
		{ID: "human", PeopleID: OwnerID, ConversationID: "web:owner", Channel: "web", Role: "user", Content: "主人消息"},
		{ID: "tool", PeopleID: OwnerID, ConversationID: "web:owner", Channel: "web", Role: "tool", Content: "预约工具原始返回 SECRET-TOOL"},
		{ID: "assistant", PeopleID: OwnerID, ConversationID: "web:owner", Channel: "web", Role: "assistant", Content: "正常回复"},
	} {
		msg.At = s.Now().Add(time.Duration(i) * time.Second)
		if _, err := s.st.AppendMessage(t.Context(), msg); err != nil {
			t.Fatal(err)
		}
	}
	e := echo.New()
	NewHandler(s).Register(e)
	request := authenticatedTestRequest(http.MethodGet, "/littly/api/messages?sender=owner", nil)
	response := httptest.NewRecorder()
	e.ServeHTTP(response, request)
	if response.Code != 200 {
		t.Fatalf("messages=%d %s", response.Code, response.Body.String())
	}
	var body struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Messages) != 2 || body.Messages[0]["role"] != "user" || body.Messages[1]["role"] != "assistant" {
		t.Fatalf("unexpected transcript rows: %+v", body.Messages)
	}
	if strings.Contains(response.Body.String(), "SECRET") || strings.Contains(response.Body.String(), "预约内部") {
		t.Fatal("private execution control leaked into the web transcript")
	}
}
