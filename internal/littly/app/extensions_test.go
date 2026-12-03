package app

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/labstack/echo/v4"
)

func enableRSS(t *testing.T, s *Service) {
	t.Helper()
	if err := s.UpdateConfig(func(c *config.Config) { c.Workbench.AllowNetwork = true }); err != nil {
		t.Fatal(err)
	}
	if err := s.SetExtensionEnabled("rss", true); err != nil {
		t.Fatal(err)
	}
}

// A shipped extension is installed-but-off until the person turns it on; while
// off, its tool must not exist for the model.
func TestRSSExtensionIsOffUntilEnabled(t *testing.T) {
	s := newTestService(t)
	views := s.extensionViews()
	if len(views) < 2 {
		t.Fatalf("host extensions missing: %+v", views)
	}
	for _, view := range views {
		if view["id"] == "rss" && view["enabled"] == true {
			t.Fatalf("rss enabled by default: %+v", view)
		}
	}
	specs := s.toolSpecs()
	for _, spec := range specs {
		if spec.Function.Name == "rss_read" {
			t.Fatal("disabled extension exposed its tool")
		}
	}
	if _, err := s.toolRSSRead(context.Background(), "https://example.test/feed.xml", 5); err == nil {
		t.Fatal("disabled extension still fetched")
	}

	enableRSS(t, s)
	found := false
	for _, spec := range s.toolSpecs() {
		if spec.Function.Name == "rss_read" {
			found = true
		}
	}
	if !found {
		t.Fatal("enabled extension did not expose its tool")
	}
}

// RSS items are returned without HTML execution, bounded, and marked as
// untrusted external data.
func TestRSSReadParsesBoundedFeed(t *testing.T) {
	s := newTestService(t)
	enableRSS(t, s)
	feed := `<?xml version="1.0"?><rss version="2.0"><channel><title>示例源</title>
	  <item><title>第一条</title><link>https://example.test/1</link><pubDate>Sat, 28 Nov 2026 10:00:00 GMT</pubDate></item>
	  <item><title>第二条</title><link>https://example.test/2</link><pubDate>Fri, 27 Nov 2026 10:00:00 GMT</pubDate></item>
	</channel></rss>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml")
		fmt.Fprint(w, feed)
	}))
	defer srv.Close()

	out, err := s.readFeed(context.Background(), srv.URL, 1, http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "第一条") || strings.Contains(out, "第二条") {
		t.Fatalf("limit not applied or content missing: %s", out)
	}
	if !strings.Contains(out, `"untrusted":true`) {
		t.Fatalf("external feed not marked untrusted: %s", out)
	}
}

func TestRSSReadParsesAtom(t *testing.T) {
	s := newTestService(t)
	enableRSS(t, s)
	feed := `<?xml version="1.0"?><feed xmlns="http://www.w3.org/2005/Atom"><title>Atom 源</title>
	  <entry><title>一条</title><link rel="alternate" href="https://example.test/a"/><updated>2026-11-28T10:00:00Z</updated></entry>
	</feed>`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, feed) }))
	defer srv.Close()

	out, err := s.readFeed(context.Background(), srv.URL, 5, http.DefaultClient)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "Atom 源") || !strings.Contains(out, "https://example.test/a") {
		t.Fatalf("atom parse: %s", out)
	}
}

func TestRSSReadRejectsOversizeAndGarbage(t *testing.T) {
	s := newTestService(t)
	enableRSS(t, s)
	big := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<rss><channel><title>big</title>")
		fmt.Fprint(w, strings.Repeat("x", rssMaxBytes+10))
	}))
	defer big.Close()
	if _, err := s.readFeed(context.Background(), big.URL, 5, http.DefaultClient); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("oversize err=%v", err)
	}

	garbage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "not xml") }))
	defer garbage.Close()
	if _, err := s.readFeed(context.Background(), garbage.URL, 5, http.DefaultClient); err == nil {
		t.Fatal("garbage parsed as a feed")
	}
	found := false
	for _, view := range s.extensionViews() {
		if view["id"] == "rss" && view["failure"] != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("failure not recorded: %+v", s.extensionViews())
	}
}

func TestExtensionAPITogglesKnownOnly(t *testing.T) {
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).Register(e)

	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodGet, "/littly/api/extensions", nil))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"id":"rss"`) {
		t.Fatalf("list: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPost, "/littly/api/extensions/rss", strings.NewReader(`{"enabled":true}`)))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"enabled":true`) {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	e.ServeHTTP(rec, authenticatedTestRequest(http.MethodPost, "/littly/api/extensions/nope", strings.NewReader(`{"enabled":true}`)))
	if rec.Code != 404 {
		t.Fatalf("unknown extension: %d", rec.Code)
	}
}

// The second host extension reuses the same contract: enabling it exposes its
// tools, no core loop or navigation change was needed.
func TestReadingListExtension(t *testing.T) {
	s := newTestService(t)
	hasSpec := func(name string) bool {
		for _, spec := range s.toolSpecs() {
			if spec.Function.Name == name {
				return true
			}
		}
		return false
	}
	if hasSpec("reading_save") {
		t.Fatal("disabled extension exposed reading_save")
	}
	if err := s.SetExtensionEnabled("reading", true); err != nil {
		t.Fatal(err)
	}
	if !hasSpec("reading_save") || !hasSpec("reading_list") {
		t.Fatal("enabled extension did not expose its tools")
	}

	out, err := s.toolReadingSave("https://example.test/a", "一篇", "想读")
	if err != nil || !strings.Contains(out, `"saved":true`) {
		t.Fatalf("save: %v %s", err, out)
	}
	out, err = s.toolReadingSave("https://example.test/a", "一篇", "想读")
	if err != nil || !strings.Contains(out, `"duplicate":true`) || !strings.Contains(out, `"count":1`) {
		t.Fatalf("duplicate save: %v %s", err, out)
	}
	if _, err := s.toolReadingSave("file:///etc/passwd", "", ""); err == nil {
		t.Fatal("non-http link accepted")
	}

	list, err := s.toolReadingList(5)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(list, "https://example.test/a") || !strings.Contains(list, `"count":1`) {
		t.Fatalf("list: %s", list)
	}
	path, err := s.readingPath()
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatalf("reading list not written: %v", statErr)
	}
}

// Turning the extension off removes its tools and refuses calls without
// touching the saved list.
func TestReadingListSurvivesDisable(t *testing.T) {
	s := newTestService(t)
	if err := s.SetExtensionEnabled("reading", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.toolReadingSave("https://example.test/keep", "", ""); err != nil {
		t.Fatal(err)
	}
	if err := s.SetExtensionEnabled("reading", false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.toolReadingList(5); err == nil {
		t.Fatal("disabled extension still lists")
	}
	if err := s.SetExtensionEnabled("reading", true); err != nil {
		t.Fatal(err)
	}
	out, err := s.toolReadingList(5)
	if err != nil || !strings.Contains(out, "https://example.test/keep") {
		t.Fatalf("saved links lost after disable: %v %s", err, out)
	}
}
