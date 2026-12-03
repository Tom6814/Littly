package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestRSSRejectsLocalDestinations(t *testing.T) {
	s := newTestService(t)
	enableRSS(t, s)
	for _, raw := range []string{"http://127.0.0.1/feed", "http://[::1]/", "http://169.254.169.254/latest", "http://10.0.0.1/", "http://100.64.0.1/", "http://[::ffff:127.0.0.1]/", "http://user:pass@example.com/"} {
		if _, err := s.toolRSSRead(t.Context(), raw, 1); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

func TestRSSDialRejectsMixedDNSAndPinsPublicAddress(t *testing.T) {
	calls := 0
	dial := func(_ context.Context, _ string, address string) (net.Conn, error) {
		calls++
		if address != "8.8.8.8:443" {
			t.Errorf("dial resolved hostname again: %s", address)
		}
		return nil, errors.New("test stops before external connection")
	}
	lookup := func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}, {IP: net.ParseIP("127.0.0.1")}}, nil
	}
	_, err := publicFeedDial(lookup, dial)(t.Context(), "tcp", "feed.test:443")
	if err == nil || calls != 0 {
		t.Fatalf("mixed DNS err=%v dials=%d", err, calls)
	}
	lookup = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
	}
	_, err = publicFeedDial(lookup, dial)(t.Context(), "tcp", "feed.test:443")
	if err == nil || calls != 1 {
		t.Fatalf("public DNS err=%v dials=%d", err, calls)
	}
}

func TestRSSRedirectPolicy(t *testing.T) {
	client := publicFeedClient()
	for _, raw := range []string{"http://127.0.0.1/", "file:///etc/passwd", "http://user:pass@example.com/"} {
		u, _ := url.Parse(raw)
		if err := client.CheckRedirect(&http.Request{URL: u}, nil); err == nil {
			t.Errorf("redirect accepted %s", raw)
		}
	}
	transport := client.Transport.(*http.Transport)
	if transport.Proxy != nil {
		t.Fatal("feed client inherits a proxy")
	}
}

func TestRSSDisableCancelsInflightRequest(t *testing.T) {
	s := newTestService(t)
	enableRSS(t, s)
	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		<-r.Context().Done()
	}))
	defer server.Close()
	done := make(chan error, 1)
	go func() { _, err := s.readFeed(context.Background(), server.URL, 1, http.DefaultClient); done <- err }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("request never started")
	}
	if err := s.SetExtensionEnabled("rss", false); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "canceled") {
			t.Fatalf("err=%v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("disable did not cancel request")
	}
	if _, err := s.readFeed(t.Context(), server.URL, 1, http.DefaultClient); err == nil {
		t.Fatal("disabled extension started new request")
	}
	s.extensionMu.Lock()
	remaining := len(s.rssCalls)
	s.extensionMu.Unlock()
	if remaining != 0 {
		t.Fatalf("leaked %d active request registrations", remaining)
	}
}

func TestRSSProductionTransportNeverContactsLocalServer(t *testing.T) {
	s := newTestService(t)
	enableRSS(t, s)
	hit := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit <- struct{}{}; w.Write([]byte("<rss/>")) }))
	defer server.Close()
	if _, err := s.toolRSSRead(t.Context(), server.URL, 1); err == nil {
		t.Fatal("local server accepted")
	}
	select {
	case <-hit:
		t.Fatal("local server was contacted")
	default:
	}
}
