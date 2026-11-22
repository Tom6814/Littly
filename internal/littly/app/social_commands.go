package app

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/felinics/memoh/internal/littly/store"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// SocialCommand is the console's argv boundary. It never invokes a shell or
// accepts caller-supplied JavaScript, credentials, output files or API URLs.
func (s *Service) SocialCommand(ctx context.Context, platform string, argv []string) (string, error) {
	command, err := parseSocialCommand(platform, argv)
	if err != nil {
		return "", err
	}
	if command.platform == "x" {
		return s.xCommand(ctx, command)
	}
	return s.biliCommand(ctx, command)
}

type socialCommand struct {
	platform, name string
	args           []string
	limit, page    int
}

var socialID = regexp.MustCompile(`^[1-9][0-9]{0,23}$`)
var xUsername = regexp.MustCompile(`^[A-Za-z0-9_]{1,15}$`)

func parseSocialCommand(platform string, argv []string) (socialCommand, error) {
	c := socialCommand{platform: platform, limit: 20, page: 1}
	if platform == "bili" {
		c.platform = "bilibili"
	}
	if c.platform != "x" && c.platform != "bilibili" {
		return c, fmt.Errorf("unsupported social platform")
	}
	if len(argv) == 0 || len(argv) > 32 {
		return c, fmt.Errorf("social command required")
	}
	c.name = argv[0]
	positional := false
	for i := 1; i < len(argv); i++ {
		a := argv[i]
		if len(a) > 16000 || strings.ContainsRune(a, 0) {
			return c, fmt.Errorf("invalid social argument")
		}
		if a == "--" {
			positional = true
			continue
		}
		if !positional && strings.HasPrefix(a, "-") {
			if a != "--limit" && a != "--count" && a != "-n" && a != "--page" {
				return c, fmt.Errorf("unsupported social option")
			}
			i++
			if i >= len(argv) {
				return c, fmt.Errorf("option value required")
			}
			n, err := strconv.Atoi(argv[i])
			if err != nil || n < 1 || n > 50 {
				return c, fmt.Errorf("invalid social page size")
			}
			if a == "--page" {
				c.page = n
			} else {
				c.limit = n
			}
			continue
		}
		c.args = append(c.args, a)
	}
	reads := "status whoami account hot rank feed timeline search video detail comments user user-videos my-dynamics favorites following watch-later history"
	writes := "post dynamic-post comment reply profile like unlike follow unfollow delete dynamic-delete coin triple favorite unfavorite"
	if c.platform == "x" {
		reads = "status whoami account feed timeline search show tweet view detail user user-posts likes followers following bookmarks favorites list article"
		writes = "post reply quote profile like unlike retweet unretweet repost unrepost bookmark unbookmark favorite unfavorite follow unfollow delete"
	}
	if !wordIn(c.name, reads+" "+writes) {
		return c, fmt.Errorf("unsupported social command: %s", c.name)
	}
	return c, nil
}

// SocialCommandIsWrite classifies the parsed operation, including legacy aliases.
// Unknown or malformed commands return an error rather than being treated as reads.
func SocialCommandIsWrite(platform string, argv []string) (bool, error) {
	c, err := parseSocialCommand(platform, argv)
	if err != nil {
		return false, err
	}
	if c.platform == "x" {
		return wordIn(c.name, "post reply quote delete profile like unlike retweet unretweet repost unrepost bookmark unbookmark favorite unfavorite follow unfollow"), nil
	}
	return wordIn(c.name, "post dynamic-post comment reply profile like unlike follow unfollow delete dynamic-delete coin triple favorite unfavorite"), nil
}

func wordIn(word, list string) bool {
	for _, v := range strings.Fields(list) {
		if v == word {
			return true
		}
	}
	return false
}
func (c socialCommand) arg(i int) string {
	if i < len(c.args) {
		return strings.TrimSpace(c.args[i])
	}
	return ""
}
func (c socialCommand) need(min, max int) error {
	if len(c.args) < min || len(c.args) > max {
		return fmt.Errorf("invalid arguments for %s", c.name)
	}
	for _, v := range c.args {
		if strings.TrimSpace(v) == "" {
			return fmt.Errorf("empty social argument")
		}
	}
	return nil
}
func decimalID(raw string) (string, error) {
	if !socialID.MatchString(raw) {
		return "", fmt.Errorf("invalid platform ID")
	}
	return raw, nil
}
func xTargetID(raw string) (string, error) {
	if socialID.MatchString(raw) {
		return raw, nil
	}
	u, err := url.Parse(raw)
	if err == nil && (u.Hostname() == "x.com" || u.Hostname() == "twitter.com") {
		parts := strings.Split(strings.Trim(u.Path, "/"), "/")
		for i := 0; i+1 < len(parts); i++ {
			if parts[i] == "status" {
				return decimalID(parts[i+1])
			}
		}
	}
	return "", fmt.Errorf("tweet ID or X status URL required")
}
func username(raw string) (string, error) {
	raw = strings.TrimPrefix(raw, "@")
	if !xUsername.MatchString(raw) {
		return "", fmt.Errorf("invalid X username")
	}
	return raw, nil
}

func (s *Service) socialRead(ctx context.Context, target, script string) (string, error) {
	out, err := s.BrowserEval(ctx, target, script, false)
	if err != nil {
		return "", err
	}
	return socialResult(out)
}

func (s *Service) xCommand(ctx context.Context, c socialCommand) (string, error) {
	switch c.name {
	case "post":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		return s.xPost(ctx, c.arg(0))
	case "profile":
		if err := c.need(1, 2); err != nil {
			return "", err
		}
		return s.xProfile(ctx, c.arg(0), c.arg(1))
	case "status", "whoami", "account":
		if err := c.need(0, 0); err != nil {
			return "", err
		}
		return s.socialRead(ctx, "https://x.com/home", `const a=document.querySelector('[data-testid="AppTabBar_Profile_Link"]');const id=a?.getAttribute('href');return {ok:!!id,status:'read',username:id?.replace(/^\//,'')||'',code:id?undefined:'social.login_required'};`)
	case "reply", "quote":
		return s.xComposeCommand(ctx, c)
	case "like", "unlike", "retweet", "unretweet", "repost", "unrepost", "bookmark", "unbookmark", "favorite", "unfavorite", "follow", "unfollow", "delete":
		return s.xActionCommand(ctx, c)
	}
	target := "https://x.com/home"
	switch c.name {
	case "feed", "timeline":
		if err := c.need(0, 1); err != nil {
			return "", err
		}
		if c.arg(0) != "" {
			user, err := username(c.arg(0))
			if err != nil {
				return "", err
			}
			target = "https://x.com/" + user
		}
	case "bookmarks", "favorites":
		if err := c.need(0, 0); err != nil {
			return "", err
		}
		target = "https://x.com/i/bookmarks"
	case "search":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		target = "https://x.com/search?q=" + url.QueryEscape(c.arg(0)) + "&f=live"
	case "tweet", "show", "view", "detail":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		id, err := xTargetID(c.arg(0))
		if err != nil {
			return "", err
		}
		target = "https://x.com/i/status/" + id
	case "user", "user-posts", "likes", "followers", "following":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		user, err := username(c.arg(0))
		if err != nil {
			return "", err
		}
		target = "https://x.com/" + user
		if wordIn(c.name, "likes followers following") {
			target += "/" + c.name
		}
	case "list":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		id, err := decimalID(c.arg(0))
		if err != nil {
			return "", err
		}
		target = "https://x.com/i/lists/" + id
	case "article":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		id, err := decimalID(c.arg(0))
		if err != nil {
			return "", err
		}
		target = "https://x.com/i/articles/" + id
	default:
		return "", fmt.Errorf("unsupported X command: %s", c.name)
	}
	return s.socialRead(ctx, target, fmt.Sprintf(`
 const deadline=Date.now()+5000;
 while(!document.querySelector('article,[data-testid="UserCell"],[data-testid="UserName"]')&&Date.now()<deadline)await new Promise(r=>setTimeout(r,100));
 const entries=[...document.querySelectorAll('article,[data-testid="UserCell"]')].slice(0,%d).map(el=>({text:el.innerText,urls:[...el.querySelectorAll('a[href]')].map(a=>a.href).filter(h=>/^https:\/\/x\.com\//.test(h)).slice(0,20)}));
 const main=document.querySelector('main');const text=(main?.innerText||'').slice(0,20000);
 return {ok:!!text,status:'read',source:'browser_dom',url:location.href,entries,text,partial:true,code:text?undefined:'social.page_unavailable'};`, c.limit))
}

func (s *Service) xComposeCommand(ctx context.Context, c socialCommand) (string, error) {
	if err := c.need(2, 2); err != nil {
		return "", err
	}
	id, err := xTargetID(c.arg(0))
	if err != nil {
		return "", err
	}
	target := "https://x.com/intent/post?in_reply_to=" + id
	if c.name == "quote" {
		target = "https://x.com/compose/post"
	}
	text := c.arg(1)
	if c.name == "quote" {
		text += " https://x.com/i/status/" + id
	}
	script := xResponseObserver + `
 const deadline=Date.now()+5000;while(!document.querySelector('[data-testid="tweetTextarea_0"]')&&Date.now()<deadline)await new Promise(r=>setTimeout(r,100));
 const ta=document.querySelector('[data-testid="tweetTextarea_0"]');if(!ta)return {ok:false,status:'rejected',code:'social.compose_unavailable'};
 ta.focus();document.execCommand('insertText',false,` + jsQuote(text) + `);await new Promise(r=>setTimeout(r,300));
 const button=[...document.querySelectorAll('[data-testid="tweetButton"],[data-testid="tweetButtonInline"]')].find(b=>!b.disabled);
 if(!button)return {ok:false,status:'rejected',code:'social.compose_unavailable'};
 const response=observeXResponse('CreateTweet');button.click();const data=await response;
 const result=data?.data?.create_tweet?.tweet_results?.result;const tweet=result?.tweet||result;
 if(data?.errors?.length)return {ok:false,status:'rejected',code:'social.response_rejected',retry_safe:false};
 if(!tweet?.rest_id)return {ok:false,status:'unknown',code:'social.result_unconfirmed',retry_safe:false};
 const legacy=tweet.legacy||{};
 if(!String(legacy.full_text||'').includes(` + jsQuote(c.arg(1)) + `))return {ok:false,status:'unknown',code:'social.result_unconfirmed',retry_safe:false};
 `
	if c.name == "reply" {
		script += `if(String(legacy.in_reply_to_status_id_str)!==` + jsQuote(id) + `)return {ok:false,status:'unknown',code:'social.result_unconfirmed',retry_safe:false};`
	}
	if c.name == "quote" {
		script += `if(String(legacy.quoted_status_id_str)!==` + jsQuote(id) + `)return {ok:false,status:'unknown',code:'social.result_unconfirmed',retry_safe:false};`
	}
	script += `return {ok:true,status:'api_confirmed',id:tweet.rest_id,url:'https://x.com/i/status/'+tweet.rest_id,visibility_verified:false};`
	out, err := s.socialWrite(ctx, "x", c.name, target, script)
	if err != nil {
		return "", err
	}
	return socialResult(out)
}

func (s *Service) xActionCommand(ctx context.Context, c socialCommand) (string, error) {
	if err := c.need(1, 1); err != nil {
		return "", err
	}
	action := c.name
	switch action {
	case "favorite":
		action = "like"
	case "unfavorite":
		action = "unlike"
	case "repost":
		action = "retweet"
	case "unrepost":
		action = "unretweet"
	}
	target := ""
	selector := ""
	expected := ""
	operation := ""
	if action == "follow" || action == "unfollow" {
		user, err := username(c.arg(0))
		if err != nil {
			return "", err
		}
		target = "https://x.com/" + user
		selector = `[data-testid$="-follow"]`
		expected = `[data-testid$="-unfollow"]`
		operation = "friendships/create"
		if action == "unfollow" {
			selector, expected = expected, selector
			operation = "friendships/destroy"
		}
	} else {
		id, err := xTargetID(c.arg(0))
		if err != nil {
			return "", err
		}
		target = "https://x.com/i/status/" + id
		switch action {
		case "like":
			selector = `[data-testid="like"]`
			expected = `[data-testid="unlike"]`
			operation = "FavoriteTweet"
		case "unlike":
			selector = `[data-testid="unlike"]`
			expected = `[data-testid="like"]`
			operation = "UnfavoriteTweet"
		case "retweet":
			selector = `[data-testid="retweet"]`
			expected = `[data-testid="unretweet"]`
			operation = "CreateRetweet"
		case "unretweet":
			selector = `[data-testid="unretweet"]`
			expected = `[data-testid="retweet"]`
			operation = "DeleteRetweet"
		case "bookmark":
			selector = `[data-testid="bookmark"]`
			expected = `[data-testid="removeBookmark"]`
			operation = "CreateBookmark"
		case "unbookmark":
			selector = `[data-testid="removeBookmark"]`
			expected = `[data-testid="bookmark"]`
			operation = "DeleteBookmark"
		case "delete":
			return "", fmt.Errorf("X delete is unsupported: ownership and deletion readback are unavailable")
		}
	}
	// Target only the primary tweet, never a recommendation or reply action.
	id, _ := xTargetID(c.arg(0))
	scope := `[...document.querySelectorAll('article')].find(a=>[...a.querySelectorAll('a[href]')].some(link=>link.querySelector('time')&&new URL(link.href).pathname.endsWith('/status/` + id + `')))`
	if action == "follow" || action == "unfollow" {
		user, _ := username(c.arg(0))
		// Accessible labels identify the requested account; never act on a
		// recommendation's first follow button.
		scope = `[...document.querySelectorAll('main button[aria-label]')].find(b=>b.getAttribute('aria-label')?.toLowerCase().includes('@` + strings.ToLower(user) + `'))?.parentElement`
	}
	script := xResponseObserver + `
 const deadline=Date.now()+5000;while(!` + scope + `&&Date.now()<deadline)await new Promise(r=>setTimeout(r,100));
 const scope=` + scope + `;const button=scope?.querySelector(` + jsQuote(selector) + `);
 if(!button){if(scope?.querySelector(` + jsQuote(expected) + `))return {ok:true,status:'verified',changed:false,visibility_verified:true};return {ok:false,status:'rejected',code:'social.action_unavailable'};}
 const response=observeXResponse(` + jsQuote(operation) + `);button.click();await new Promise(r=>setTimeout(r,200));
 `
	if action == "retweet" || action == "unretweet" {
		script += `document.querySelector('[data-testid="retweetConfirm"],[data-testid="unretweetConfirm"]')?.click();`
	}
	if action == "unfollow" {
		script += `document.querySelector('[data-testid="confirmationSheetConfirm"]')?.click();`
	}
	script += `const data=await response;if(data?.errors?.length)return {ok:false,status:'rejected',code:'social.response_rejected',retry_safe:false};return {ok:false,status:'unknown',code:'social.result_unconfirmed',retry_safe:false};`
	out, err := s.socialWrite(ctx, "x", action, target, script)
	if err != nil {
		return "", err
	}
	result, _ := out["result"].(map[string]any)
	if result["status"] == "rejected" || result["status"] == "verified" {
		return socialResult(out)
	}
	// Read the state in a fresh target after the attempted mutation. An optimistic
	// local button toggle alone never establishes success.
	verify := `const deadline=Date.now()+5000;while(!` + scope + `?.querySelector(` + jsQuote(expected) + `)&&Date.now()<deadline)await new Promise(r=>setTimeout(r,100));const found=!!` + scope + `?.querySelector(` + jsQuote(expected) + `);return {ok:found,status:found?'verified':'unknown',source:'fresh_browser_readback',visibility_verified:found,retry_safe:false};`
	observed, e := s.BrowserEval(ctx, target, verify, false)
	if e != nil {
		return socialResult(out)
	}
	s.recordSocialReadback(c.platform, c.name, observed)
	return socialResult(observed)
}

func (s *Service) biliCommand(ctx context.Context, c socialCommand) (string, error) {
	switch c.name {
	case "hot":
		if err := c.need(0, 0); err != nil {
			return "", err
		}
		return s.biliHot(ctx, c.limit)
	case "search":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		return s.biliSearch(ctx, c.arg(0), c.limit)
	case "video", "detail":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		return s.biliVideo(ctx, c.arg(0))
	case "comments":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		return s.biliComments(ctx, c.arg(0), c.limit)
	case "status", "whoami", "account":
		if err := c.need(0, 0); err != nil {
			return "", err
		}
		return s.biliAccount(ctx)
	case "post", "dynamic-post":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		return s.biliPost(ctx, c.arg(0))
	case "comment", "reply":
		if err := c.need(2, 2); err != nil {
			return "", err
		}
		return s.biliComment(ctx, c.arg(0), c.arg(1))
	case "like", "unlike":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		return s.biliLike(ctx, c.arg(0), c.name == "like")
	case "profile":
		if err := c.need(1, 2); err != nil {
			return "", err
		}
		return s.biliProfile(ctx, c.arg(0), c.arg(1))
	case "follow", "unfollow", "delete", "dynamic-delete", "coin", "triple", "favorite", "unfavorite":
		return s.biliActionCommand(ctx, c)
	}
	endpoint := ""
	site := "https://www.bilibili.com"
	limit := strconv.Itoa(c.limit)
	page := strconv.Itoa(c.page)
	switch c.name {
	case "rank":
		if err := c.need(0, 0); err != nil {
			return "", err
		}
		endpoint = "/x/web-interface/ranking/v2?rid=0&type=all"
	case "feed", "timeline":
		if err := c.need(0, 0); err != nil {
			return "", err
		}
		endpoint = "/x/polymer/web-dynamic/v1/feed/all?type=all"
	case "my-dynamics":
		if err := c.need(0, 0); err != nil {
			return "", err
		}
		endpoint = "/x/polymer/web-dynamic/v1/feed/space?host_mid="
		site = "https://t.bilibili.com"
	case "favorites":
		if err := c.need(0, 1); err != nil {
			return "", err
		}
		endpoint = "/x/v3/fav/folder/created/list-all?up_mid="
		if c.arg(0) != "" {
			id, err := decimalID(c.arg(0))
			if err != nil {
				return "", err
			}
			endpoint = "/x/v3/fav/resource/list?media_id=" + id + "&pn=" + page + "&ps=" + limit + "&platform=web"
		}
	case "following":
		if err := c.need(0, 1); err != nil {
			return "", err
		}
		id := c.arg(0)
		if id != "" {
			var err error
			id, err = decimalID(id)
			if err != nil {
				return "", err
			}
		}
		endpoint = "/x/relation/followings?pn=" + page + "&ps=" + limit + "&vmid=" + id
	case "watch-later":
		if err := c.need(0, 0); err != nil {
			return "", err
		}
		endpoint = "/x/v2/history/toview"
	case "history":
		if err := c.need(0, 0); err != nil {
			return "", err
		}
		endpoint = "/x/web-interface/history/cursor?ps=" + limit
	case "user", "user-videos":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		id, err := decimalID(c.arg(0))
		if err != nil {
			return "", err
		}
		if c.name == "user-videos" {
			return s.socialRead(ctx, "https://space.bilibili.com/"+id+"/upload/video", biliDOMRead)
		}
		endpoint = "/x/space/acc/info?mid=" + id
	default:
		return "", fmt.Errorf("unsupported Bilibili command: %s", c.name)
	}
	script := `let endpoint=` + jsQuote(endpoint) + `;if(endpoint.endsWith('=')){const nav=await fetch('https://api.bilibili.com/x/web-interface/nav',{credentials:'include'});const n=await nav.json();if(!nav.ok||n.code!==0||!n.data?.isLogin)return {ok:false,status:'rejected',code:'social.login_required'};endpoint+=String(n.data.mid)}const r=await fetch('https://api.bilibili.com'+endpoint,{credentials:'include'});const d=await r.json();return {ok:r.ok&&d.code===0,status:'read',code:d.code,data:d.code===0?d.data:undefined};`
	return s.socialRead(ctx, site, script)
}

const biliDOMRead = `const deadline=Date.now()+5000;while(!document.querySelector('main,.bili-dyn-list,.video-list')&&Date.now()<deadline)await new Promise(r=>setTimeout(r,100));const text=(document.querySelector('main')||document.body)?.innerText?.slice(0,20000)||'';return {ok:!!text,status:'read',source:'browser_dom',partial:true,url:location.href,text};`

func (s *Service) biliActionCommand(ctx context.Context, c socialCommand) (string, error) {
	if err := c.need(1, 2); err != nil {
		return "", err
	}
	body := map[string]string{}
	endpoint := ""
	verify := ""
	switch c.name {
	case "favorite", "unfavorite":
		if err := c.need(2, 2); err != nil {
			return "", err
		}
		bvid, err := normalizeBVID(c.arg(0))
		if err != nil {
			return "", err
		}
		folder, err := decimalID(c.arg(1))
		if err != nil {
			return "", err
		}
		view, err := biliGet(ctx, "/x/web-interface/view?bvid="+bvid)
		if err != nil {
			return "", err
		}
		aid, ok := view["aid"].(json.Number)
		if !ok {
			return "", fmt.Errorf("video aid unavailable")
		}
		body = map[string]string{"rid": aid.String(), "type": "2"}
		if c.name == "favorite" {
			body["add_media_ids"] = folder
		} else {
			body["del_media_ids"] = folder
		}
		endpoint = "/x/v3/fav/resource/deal"
		verify = `const r=await fetch('https://api.bilibili.com/x/v3/fav/resource/list?media_id=` + folder + `&pn=1&ps=20&platform=web',{credentials:'include'});const d=await r.json();const present=r.ok&&d.code===0&&Array.isArray(d.data?.medias)&&d.data.medias.some(m=>String(m.id)===` + jsQuote(aid.String()) + `);return {ok:`
		if c.name == "favorite" {
			verify += `present,status:present?'verified':'unknown',visibility_verified:present,retry_safe:false};`
		} else {
			verify += `true,status:'api_confirmed',visibility_verified:false,retry_safe:false,readback:{first_page_present:present}};`
		}
	case "follow", "unfollow":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		id, err := decimalID(c.arg(0))
		if err != nil {
			return "", err
		}
		act := "1"
		if c.name == "unfollow" {
			act = "2"
		}
		body = map[string]string{"fid": id, "act": act, "re_src": "11"}
		endpoint = "/x/relation/modify"
		want := `d.data?.attribute===2||d.data?.attribute===6`
		if c.name == "unfollow" {
			want = `d.data?.attribute===0||d.data?.attribute===128`
		}
		verify = `const r=await fetch('https://api.bilibili.com/x/relation?fid=` + id + `',{credentials:'include'});const d=await r.json();return {ok:r.ok&&d.code===0&&(` + want + `),status:r.ok&&d.code===0&&(` + want + `)?'verified':'unknown',visibility_verified:r.ok&&d.code===0&&(` + want + `),retry_safe:false};`
	case "delete", "dynamic-delete":
		if err := c.need(1, 1); err != nil {
			return "", err
		}
		id, err := decimalID(c.arg(0))
		if err != nil {
			return "", err
		}
		endpoint = "/x/dynamic/feed/operate/remove"
		body = map[string]string{"dyn_id_str": id}
		// Detail errors may also mean moderation, rate limiting or denial. Keep
		// the accepted mutation separate from an unproven absence observation.
		verify = `const r=await fetch('https://api.bilibili.com/x/polymer/web-dynamic/v1/detail?id=` + id + `',{credentials:'include'});const d=await r.json();return {ok:true,status:'api_confirmed',visibility_verified:false,retry_safe:false,readback:{http_ok:r.ok,code:d.code,still_visible:r.ok&&d.code===0}};`
	case "coin", "triple":
		bvid, err := normalizeBVID(c.arg(0))
		if err != nil {
			return "", err
		}
		body = map[string]string{"bvid": bvid}
		if c.name == "coin" {
			coins := "1"
			if c.arg(1) != "" {
				coins = c.arg(1)
			}
			if coins != "1" && coins != "2" {
				return "", fmt.Errorf("coin count must be 1 or 2")
			}
			body["multiply"] = coins
			body["select_like"] = "0"
			endpoint = "/x/web-interface/coin/add"
		} else {
			if err := c.need(1, 1); err != nil {
				return "", err
			}
			endpoint = "/x/web-interface/archive/like/triple"
		}
		verify = `const r=await fetch('https://api.bilibili.com/x/web-interface/archive/coins?bvid=` + url.QueryEscape(bvid) + `',{credentials:'include'});const d=await r.json();return {ok:true,status:'api_confirmed',visibility_verified:false,retry_safe:false,readback:r.ok&&d.code===0?{coins:d.data?.multiply}:undefined};`
	}
	encoded, _ := json.Marshal(body)
	script := `const csrf=(document.cookie.match(/(?:^|; )bili_jct=([^;]+)/)||[])[1];if(!csrf)return {ok:false,status:'rejected',code:'social.login_required'};const body=new URLSearchParams(` + string(encoded) + `);body.set('csrf',csrf);const r=await fetch('https://api.bilibili.com` + endpoint + `',{method:'POST',credentials:'include',body});const d=await r.json();return {ok:r.ok&&d.code===0,status:r.ok&&d.code===0?'api_confirmed':'rejected',code:d.code,visibility_verified:false,retry_safe:false};`
	out, err := s.socialWrite(ctx, "bilibili", c.name, "https://www.bilibili.com", script)
	if err != nil {
		return "", err
	}
	result, _ := out["result"].(map[string]any)
	if result["ok"] != true {
		return socialResult(out)
	}
	observed, err := s.BrowserEval(ctx, "https://www.bilibili.com", verify, false)
	if err != nil {
		return socialResult(out)
	}
	s.recordSocialReadback(c.platform, c.name, observed)
	return socialResult(observed)
}

func (s *Service) recordSocialReadback(platform, action string, out map[string]any) {
	status := "unknown"
	if result, ok := out["result"].(map[string]any); ok {
		if value, ok := result["status"].(string); ok {
			status = value
		}
	}
	_ = s.st.Mutate(func(st *store.State) error {
		s.st.AppendEvent(st, "social_readback", platform+":"+action, status, "", "")
		return nil
	})
}
