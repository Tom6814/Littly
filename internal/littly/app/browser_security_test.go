package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/gorilla/websocket"
)

func TestBrowserTargetCleanupAfterDialFailure(t *testing.T) {
	s := newTestService(t)
	var closed atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/json/close/") {
			closed.Add(1)
			return
		}
		if r.URL.Path == "/json/new" {
			json.NewEncoder(w).Encode(cdpTarget{ID: "owned", WebSocketDebuggerURL: "ws://localhost/devtools/page/owned"})
			return
		}
		http.Error(w, "no websocket", 400)
	}))
	defer server.Close()
	s.cfg.Workbench.BrowserURL = server.URL
	if _, _, err := s.openBrowserTarget(context.Background()); err == nil {
		t.Fatal("expected failed websocket")
	}
	if closed.Load() != 1 {
		t.Fatalf("target leaked: closed=%d", closed.Load())
	}
}

func TestCookieResultAndCancellation(t *testing.T) {
	for _, test := range []struct {
		name      string
		result    any
		cancel    bool
		wantError bool
	}{
		{"empty shim", map[string]any{}, false, true},
		{"explicit rejection", map[string]any{"success": false}, false, true},
		{"accepted", map[string]any{"success": true}, false, false},
		{"canceled", nil, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			s := newTestService(t)
			var closed atomic.Int32
			upgrader := websocket.Upgrader{}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/json/new":
					json.NewEncoder(w).Encode(cdpTarget{ID: "owned", WebSocketDebuggerURL: "ws://localhost/devtools/page/owned"})
				case strings.HasPrefix(r.URL.Path, "/json/close/"):
					closed.Add(1)
				default:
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
							return
						}
						if msg.Method == "Network.setCookie" {
							if _, ok := msg.Params["expires"].(float64); !ok {
								t.Error("cookie must survive browser restart")
							}
							if test.cancel {
								for {
									if _, _, err := ws.ReadMessage(); err != nil {
										return
									}
								}
							}
						}
						ws.WriteJSON(map[string]any{"id": msg.ID, "result": test.result})
					}
				}
			}))
			defer server.Close()
			s.cfg.Workbench.BrowserURL = server.URL
			ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
			defer cancel()
			start := time.Now()
			n, err := s.SetBrowserCookies(ctx, []BrowserCookie{{Name: "auth_token", Value: "SECRET", Domain: ".x.com"}})
			if (err != nil) != test.wantError {
				t.Fatalf("count=%d err=%v", n, err)
			}
			if time.Since(start) > time.Second {
				t.Fatal("cancellation was not prompt")
			}
			if closed.Load() != 1 {
				t.Fatal("target not cleaned")
			}
		})
	}
}

func TestBrowserAccountAndPrivateBoundaries(t *testing.T) {
	for _, raw := range []string{"http://x.com", "https://evil-x.com", "https://x.com.evil.test", "https://127.0.0.1", "https://[::1]", "https://x.com:8080", "https://user:password@x.com"} {
		if err := validateBrowserURL(context.Background(), raw, true); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	s := newTestService(t)
	if _, err := s.SetBrowserCookies(context.Background(), []BrowserCookie{{Name: "a", Domain: "evil.test"}}); err == nil {
		t.Fatal("accepted foreign cookie")
	}
}

func TestSocialResultDoesNotPromoteEmptyOrUnknown(t *testing.T) {
	if _, err := socialResult(map[string]any{"result": nil}); err == nil {
		t.Fatal("empty response accepted")
	}
	out, err := socialResult(map[string]any{"result": map[string]any{"ok": false, "status": "unknown", "retry_safe": false}})
	if err != nil || !strings.Contains(out, `"ok":false`) {
		t.Fatalf("%s %v", out, err)
	}
	if strings.Contains(xResponseObserver, "ok:true") {
		t.Fatal("observer cannot independently declare success")
	}
}

func TestBiliResponseShapeAndExactID(t *testing.T) {
	original := biliHTTP
	defer func() { biliHTTP = original }()
	for _, test := range []struct {
		body   string
		status int
		bad    bool
	}{
		{`{}`, 200, true}, {`{"data":{}}`, 200, true}, {`{"code":0,"data":{}}`, 500, true},
		{`{"code":0,"data":{"aid":9007199254740993}}`, 200, false},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(test.status); w.Write([]byte(test.body)) }))
		biliHTTP = &http.Client{Transport: rewriteBiliTransport{base: server.URL}}
		data, err := biliGet(context.Background(), "/fixture")
		server.Close()
		if (err != nil) != test.bad {
			t.Fatalf("body=%s err=%v", test.body, err)
		}
		if !test.bad && data["aid"].(json.Number).String() != "9007199254740993" {
			t.Fatal("ID rounded")
		}
	}
}

type rewriteBiliTransport struct{ base string }

func (r rewriteBiliTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	u := *req.URL
	clone.URL = &u
	host := strings.TrimPrefix(r.base, "http://")
	clone.URL.Scheme = "http"
	clone.URL.Host = host
	return http.DefaultTransport.RoundTrip(clone)
}

func TestXObserverActualResponsesAndCleanup(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	script := `
 global.window=global;
 class XHR{open(){}send(){}};global.XMLHttpRequest=XHR;
 const originalFetch=async()=>({status:200,clone:()=>({json:async()=>({data:{create_tweet:{tweet_results:{result:{rest_id:'123',legacy:{full_text:'hello'}}}}}})})});
 global.fetch=originalFetch;
 ` + xResponseObserver + `
 (async()=>{
  const originalOpen=XHR.prototype.open;
  const pending=observeXResponse('CreateTweet');
  await fetch('https://x.com/i/api/graphql/fixture/CreateTweet');
  const value=await pending;
  if(value.data.create_tweet.tweet_results.result.rest_id!=='123')throw Error('missing actual response');
  if(fetch!==originalFetch||XHR.prototype.open!==originalOpen)throw Error('observer leaked');
  global.fetch=async()=>({status:200,clone:()=>({json:async()=>({})})});
  const empty=observeXResponse('CreateTweet');await fetch('https://x.com/i/api/graphql/fixture/CreateTweet');
  const response=await empty;if(response.data)throw Error('empty response became a tweet');
  global.fetch=async()=>({status:429,clone:()=>({json:async()=>({})})});
  const failed=observeXResponse('CreateTweet');await fetch('https://x.com/i/api/graphql/fixture/CreateTweet');
  if(!(await failed).errors)throw Error('HTTP rejection ignored');
 })().catch(e=>{console.error(e);process.exitCode=1});`
	cmd := exec.Command(node, "-e", script)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("observer: %v: %s", err, output)
	}
}

func TestSocialWriteBudgetIsAtomicPerAccount(t *testing.T) {
	s := newTestService(t)
	var accepted atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if s.reserveSocialWrite("x:hashed-account", "post") == nil {
				accepted.Add(1)
			}
		}()
	}
	wg.Wait()
	if accepted.Load() != 5 {
		t.Fatalf("concurrent budget accepted %d", accepted.Load())
	}
	if err := s.reserveSocialWrite("x:other-hash", "profile"); err != nil {
		t.Fatal("other account shares budget")
	}
}

func TestSocialQuotaSurvivesAuditEvictionAndRestart(t *testing.T) {
	s := newTestService(t)
	for i := 0; i < 5; i++ {
		if err := s.reserveSocialWrite("x:account", "post"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.st.Mutate(func(st *store.State) error {
		for i := 0; i < 2100; i++ {
			s.st.AppendEvent(st, "unrelated", "activity", "", "", "")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.reserveSocialWrite("x:account", "profile"); err == nil {
		t.Fatal("audit eviction reset account quota")
	}
	reopened, err := store.Open(s.st.Dir())
	if err != nil {
		t.Fatal(err)
	}
	s.st = reopened
	if err := s.reserveSocialWrite("x:account", "post"); err == nil {
		t.Fatal("restart reset account quota")
	}
	if err := s.reserveSocialWrite("bilibili:other", "post"); err != nil {
		t.Fatal(err)
	}
}

func TestSocialQuotaRollingWindowAndLegacyMigration(t *testing.T) {
	s := newTestService(t)
	if err := s.st.Mutate(func(st *store.State) error {
		for i := 0; i < 5; i++ {
			st.Events = append(st.Events, store.Event{Kind: "social_write", Detail: "x:legacy", At: time.Now().UTC()})
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.reserveSocialWrite("x:legacy", "post"); err == nil {
		t.Fatal("upgrade discarded legacy reservations")
	}
	if err := s.reserveSocialWrite("x:new", "post"); err != nil {
		t.Fatal(err)
	}
	if err := s.st.Mutate(func(st *store.State) error {
		st.Events = nil
		st.Meta["social_write_quota_v1"] = map[string][]time.Time{
			"x:old":    {time.Now().Add(-2 * time.Hour)},
			"x:future": {time.Now().Add(time.Hour), time.Now().Add(time.Hour), time.Now().Add(time.Hour), time.Now().Add(time.Hour), time.Now().Add(time.Hour)},
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if err := s.reserveSocialWrite("x:old", "post"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.reserveSocialWrite("x:old", "post"); err == nil {
		t.Fatal("rolling allowance exceeds limit")
	}
	if err := s.reserveSocialWrite("x:future", "post"); err == nil {
		t.Fatal("clock rollback reset quota")
	}
}

func TestSocialQuotaMalformedStateFailsClosed(t *testing.T) {
	s := newTestService(t)
	if err := s.st.Mutate(func(st *store.State) error { st.Meta["social_write_quota_v1"] = "invalid"; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.reserveSocialWrite("x:account", "post"); err == nil {
		t.Fatal("corrupt quota granted writes")
	}
}
