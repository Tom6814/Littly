package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func TestRSSConfigurationPersistsWithoutEnabling(t *testing.T) {
	dir := t.TempDir()
	first := newServiceAt(t, dir)
	if err := first.configureRSS(store.RSSConfig{MaxItems: 3}); err != nil {
		t.Fatal(err)
	}
	if first.extensionEnabled("rss") {
		t.Fatal("config save enabled the extension")
	}
	first.Stop()
	second := newServiceAt(t, dir)
	defer second.Stop()
	if second.rssItemLimit() != 3 {
		t.Fatalf("limit after restart=%d", second.rssItemLimit())
	}
	if second.extensionEnabled("rss") {
		t.Fatal("restart enabled the extension")
	}
	enableRSS(t, second)
	if err := second.SetExtensionEnabled("rss", false); err != nil {
		t.Fatal(err)
	}
	if second.rssItemLimit() != 3 {
		t.Fatal("toggle lost configuration")
	}
}

func TestRSSConfiguredLimitBoundsToolRequests(t *testing.T) {
	s := newTestService(t)
	enableRSS(t, s)
	if err := s.configureRSS(store.RSSConfig{MaxItems: 1}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<rss><channel><title>Feed</title><item><title>first</title></item><item><title>second</title></item></channel></rss>`)
	}))
	defer server.Close()
	for _, limit := range []int{0, 20, 100} {
		out, err := s.readFeed(context.Background(), server.URL, limit, http.DefaultClient)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, `"count":1`) || strings.Contains(out, `second`) {
			t.Fatalf("limit %d bypassed configuration: %s", limit, out)
		}
	}
}

func TestExtensionConfigRejectsInvalidOrPermissionFields(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)
	for _, body := range []string{`{"max_items":0}`, `{"max_items":21}`, `{"max_items":1.5}`, `{"max_items":2,"enabled":true}`, `{"max_items":2,"capabilities":["shell"]}`, `{"max_items":2} {}`} {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPut, "/littly/api/extensions/rss/config", strings.NewReader(body)))
		if rec.Code != 400 {
			t.Errorf("body=%s code=%d", body, rec.Code)
		}
	}
	if s.rssItemLimit() != rssMaxItems || s.extensionEnabled("rss") {
		t.Fatal("invalid config changed extension state")
	}
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPut, "/littly/api/extensions/rss/config", strings.NewReader(`{"max_items":2}`)))
	if rec.Code != 200 || s.rssItemLimit() != 2 {
		t.Fatalf("save %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "/littly/api/extensions/rss/config", strings.NewReader(`{"max_items":3}`)))
	if rec.Code != 401 {
		t.Fatalf("unauthorized config write code=%d", rec.Code)
	}
}
