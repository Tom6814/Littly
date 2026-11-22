package app

import (
	"context"
	"encoding/json"
	"github.com/felinics/memoh/internal/littly/store"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/gorilla/websocket"
)

func TestSocialCommandArgumentBoundary(t *testing.T) {
	for _, args := range [][]string{nil, {"post", "hello", "--output", "/tmp/file"}, {"search", "x", "--image", "secret"}, {"hot", "--limit", "51"}, {"hot", "--page", "0"}, {"unknown"}, {"post", string([]byte{0})}} {
		if _, err := parseSocialCommand("x", args); err == nil {
			t.Fatalf("accepted %#v", args)
		}
	}
	c, err := parseSocialCommand("bili", []string{"search", "k", "--limit", "10", "--page", "2"})
	if err != nil || c.platform != "bilibili" || c.limit != 10 || c.page != 2 {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := xTargetID("https://evil.test/a/status/123"); err == nil {
		t.Fatal("accepted foreign status")
	}
	if id, err := xTargetID("https://x.com/alice/status/123?x=1"); err != nil || id != "123" {
		t.Fatal(id, err)
	}
	for _, raw := range []string{"alice/../../settings", "https://x.com/alice", "alice?x=1", "bad-name"} {
		if _, err := username(raw); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestSocialCommandWriteDisabledAtUnifiedBoundary(t *testing.T) {
	s := newTestService(t)
	if err := s.UpdateConfig(func(c *config.Config) {
		if c.Channels.Connections == nil {
			c.Channels.Connections = map[string]config.ChannelConnection{}
		}
		c.Channels.Connections["x"] = config.ChannelConnection{Credentials: map[string]any{"allow_writes": false}}
		c.Channels.Connections["bilibili"] = config.ChannelConnection{Credentials: map[string]any{"allow_writes": false}}
	}); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		platform string
		args     []string
	}{{"x", []string{"post", "hello"}}, {"x", []string{"like", "123"}}, {"x", []string{"follow", "alice"}}, {"bili", []string{"dynamic-post", "hello"}}, {"bili", []string{"unfollow", "123"}}, {"bili", []string{"dynamic-delete", "123"}}} {
		_, err := s.SocialCommand(context.Background(), test.platform, test.args)
		if err == nil || !strings.Contains(err.Error(), "writes disabled") {
			t.Fatalf("%s %v err=%v", test.platform, test.args, err)
		}
	}
}

// This fixture executes the exact generated JS in Node against mock DOM/fetch,
// rather than accepting a browser shim's fabricated result. No platform network.
func TestSocialCommandGeneratedScripts(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node unavailable")
	}
	s := newTestService(t)
	upgrader := websocket.Upgrader{}
	var scripts []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/new" {
			json.NewEncoder(w).Encode(cdpTarget{ID: "fixture", WebSocketDebuggerURL: "ws://localhost/page"})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/json/close") {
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
				return
			}
			result := any(map[string]any{})
			if msg.Method == "Runtime.evaluate" {
				expression, _ := msg.Params["expression"].(string)
				if expression == "({ready:document.readyState,url:location.href})" {
					result = map[string]any{"result": map[string]any{"value": map[string]string{"ready": "complete", "url": "https://x.com/home"}}}
				} else if expression == "document.title" {
					result = map[string]any{"result": map[string]any{"value": "fixture"}}
				} else {
					scripts = append(scripts, expression)
					fixture := socialNodeFixture + "\nPromise.resolve(" + expression + ").then(r=>process.stdout.write(JSON.stringify(r))).catch(e=>{console.error(e);process.exitCode=1})"
					output, err := exec.Command(node, "-e", fixture).CombinedOutput()
					if err != nil {
						t.Errorf("script failed: %v %s", err, output)
						return
					}
					var value any
					if err := json.Unmarshal(output, &value); err != nil {
						t.Errorf("invalid fixture JSON %s", output)
						return
					}
					result = map[string]any{"result": map[string]any{"value": value}}
				}
			}
			if ws.WriteJSON(map[string]any{"id": msg.ID, "result": result}) != nil {
				return
			}
		}
	}))
	defer server.Close()
	s.cfg.Workbench.BrowserURL = server.URL
	for _, test := range []struct {
		platform string
		args     []string
		want     string
	}{{"x", []string{"tweet", "123"}, "read"}, {"x", []string{"reply", "123", "hello"}, "api_confirmed"}, {"x", []string{"quote", "123", "hello"}, "api_confirmed"}, {"x", []string{"like", "123"}, "verified"}, {"bili", []string{"rank"}, "read"}, {"bili", []string{"favorites"}, "read"}, {"bili", []string{"follow", "123"}, "verified"}} {
		// Each test starts a separate account quota scope so this fixture tests JS,
		// while the durable quota concurrency tests independently enforce limits.
		s.st.Mutate(func(st *store.State) error { st.Meta["social_write_quota_v1"] = map[string][]time.Time{}; return nil })
		out, err := s.SocialCommand(context.Background(), test.platform, test.args)
		if err != nil {
			t.Fatalf("%s %v: %v", test.platform, test.args, err)
		}
		var result map[string]any
		if json.Unmarshal([]byte(out), &result) != nil || result["status"] != test.want {
			t.Fatalf("%s %v => %s", test.platform, test.args, out)
		}
	}
	if len(scripts) < 7 {
		t.Fatal("commands did not execute generated scripts")
	}
}

const socialNodeFixture = `
 global.window=global;global.location={href:'https://x.com/home'};
 const button={disabled:false,click(){void fetch('https://x.com/i/api/graphql/fixture/FavoriteTweet')}};
 const article={innerText:'hello',querySelector(s){if(s==='time')return {};return button},querySelectorAll(s){return [{href:'https://x.com/alice/status/123',querySelector(){return {}}}]}};
 global.document={title:'fixture',body:{innerText:'fixture'},cookie:'bili_jct=fixture',execCommand(){},querySelector(s){
  if(s.includes('AppTabBar_Profile_Link'))return {getAttribute(){return '/alice'}};
  if(s.includes('tweetTextarea'))return {focus(){}};
  if(s==='article'||s.includes('main'))return article;
  return button;
 },querySelectorAll(s){if(s.includes('main button'))return [{getAttribute(){return 'Follow @alice'},parentElement:article}];if(s==='article')return [article];if(s.includes('tweetButton'))return [{disabled:false,click(){void fetch('https://x.com/i/api/graphql/fixture/CreateTweet')}}];return [article]}};
 class XHR{open(){}send(){}};global.XMLHttpRequest=XHR;
 global.fetch=async function(url){let data={code:0,data:{isLogin:true,mid:123,attribute:2,list:[]}};
 if(String(url).includes('CreateTweet'))data={data:{create_tweet:{tweet_results:{result:{rest_id:'456',legacy:{full_text:'hello',in_reply_to_status_id_str:'123',quoted_status_id_str:'123'}}}}}};
 return {ok:true,status:200,json:async()=>data,clone(){return {json:async()=>data}}};};
`

func TestSocialCommandClassification(t *testing.T) {
	for _, test := range []struct {
		platform, command string
		write             bool
	}{{"x", "tweet", false}, {"x", "show", false}, {"x", "bookmarks", false}, {"x", "post", true}, {"x", "reply", true}, {"x", "unretweet", true}, {"x", "unfollow", true}, {"bili", "favorites", false}, {"bili", "my-dynamics", false}, {"bili", "dynamic-post", true}, {"bili", "dynamic-delete", true}, {"bili", "coin", true}, {"bili", "triple", true}} {
		write, err := SocialCommandIsWrite(test.platform, []string{test.command})
		if err != nil || write != test.write {
			t.Fatalf("%+v => %v %v", test, write, err)
		}
	}
	if _, err := SocialCommandIsWrite("x", []string{"invented"}); err == nil {
		t.Fatal("unknown treated as read")
	}
	s := newTestService(t)
	for _, test := range []struct {
		platform string
		args     []string
	}{{"x", []string{"delete", "123"}}, {"bili", []string{"audio", "BV1234567890"}}} {
		if _, err := s.SocialCommand(context.Background(), test.platform, test.args); err == nil {
			t.Fatal("unsupported command returned success")
		}
	}
}
