package app

import (
	"context"
	"encoding/json"
	"github.com/felinics/memoh/internal/littly/store"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestWechatDeliveryRequiresAuthenticatedTargetReceipt(t *testing.T) {
	s := newTestService(t)
	p, err := s.EnsureContact("wechat", "friend-openid", "friend")
	if err != nil {
		t.Fatal(err)
	}
	expectedTarget := "friend-openid"
	receipt := `{"ok":true,"clientId":"platform-message"}`
	status := 200
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Littly-Bridge-Token") != "offline-token" {
			t.Error("missing bridge identity")
		}
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["to"] != expectedTarget {
			t.Errorf("wrong target: %+v", body)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(receipt))
	}))
	defer srv.Close()
	t.Setenv("LITTLY_WECHAT_URL", srv.URL)
	t.Setenv("LITTLY_BRIDGE_TOKEN", "offline-token")
	if err = s.deliverChannel(context.Background(), "wechat", p.ID, "", "hello"); err != nil {
		t.Fatal(err)
	}
	receipt = `{"ok":true}`
	if err = s.deliverChannel(context.Background(), "wechat", p.ID, "", "hello"); err == nil {
		t.Fatal("missing receipt counted as sent")
	}
	status = 409
	receipt = `{"ok":false,"error":"window_expired"}`
	if err = s.deliverChannel(context.Background(), "wechat", p.ID, "", "hello"); err == nil {
		t.Fatal("expired window counted as sent")
	}
	if err = s.deliverChannel(context.Background(), "wechat", "owner", "", "hello"); err == nil {
		t.Fatal("guessed owner target")
	}
	status = 200
	receipt = `{"ok":true,"clientId":"owner-receipt"}`
	expectedTarget = "scanner-openid"
	if err = s.st.Mutate(func(st *store.State) error { st.Meta["wechat_owner_external_id"] = expectedTarget; return nil }); err != nil {
		t.Fatal(err)
	}
	if err = s.deliverChannel(context.Background(), "wechat", "owner", "", "hello"); err != nil {
		t.Fatal(err)
	}
}

func TestWechatBridgeRefusesRedirectWithoutForwardingToken(t *testing.T) {
	s := newTestService(t)
	var leaked atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { leaked.Add(1); w.WriteHeader(200) }))
	defer destination.Close()
	bridge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer bridge.Close()
	t.Setenv("LITTLY_WECHAT_URL", bridge.URL)
	t.Setenv("LITTLY_BRIDGE_TOKEN", "private-token")
	if err := s.wechatRequest(context.Background(), "/config", []byte(`{"enabled":false}`)); err == nil {
		t.Fatal("redirect accepted")
	}
	if leaked.Load() != 0 {
		t.Fatal("bridge token request reached redirect destination")
	}
}
