package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

func jsQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

func (s *Service) xPost(ctx context.Context, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("text required")
	}
	script := xResponseObserver + `
	const ta = document.querySelector('[data-testid="tweetTextarea_0"]') || document.querySelector('[contenteditable="true"]');
	if (!ta) return { ok:false, error:'没有找到发帖框（可能未登录 X 或页面未加载）' };
	ta.focus();
	document.execCommand('insertText', false, ` + jsQuote(text) + `);
	await new Promise(r=>setTimeout(r,600));
	const btn = [...document.querySelectorAll('[data-testid="tweetButtonInline"],[data-testid="tweetButton"]')].find(b=>!b.disabled);
	if (!btn) return { ok:false, error:'没有找到发送按钮' };
 const response = observeXResponse('CreateTweet');
 btn.click();
 const observed = await response;
 if (!observed || typeof observed !== 'object') return {ok:false,status:'unknown',code:'social.result_unconfirmed',retry_safe:false};
 const result = observed.data?.create_tweet?.tweet_results?.result;
 const tweet = result?.tweet || result;
 if (observed.errors?.length) return {ok:false,status:'rejected',code:'social.response_rejected',retry_safe:false};
 if (!tweet?.rest_id || tweet?.legacy?.full_text !== ` + jsQuote(text) + `) return {ok:false,status:'unknown',code:'social.result_unconfirmed',retry_safe:false};
 return {ok:true,status:'api_confirmed',id:tweet.rest_id,url:'https://x.com/i/status/'+tweet.rest_id,visibility_verified:false};
	`
	out, err := s.socialWrite(ctx, "x", "post", "https://x.com/compose/post", script)
	if err != nil {
		return "", err
	}
	return socialResult(out)
}

func biliScriptOnVideo(bvid, body string) string {
	return `
	const csrf = (document.cookie.match(/(?:^|; )bili_jct=([^;]+)/)||[])[1] || '';
	if (!csrf) return { ok:false, error:'未登录 B 站（缺少 bili_jct cookie）' };
	` + body
}

func (s *Service) biliAccount(ctx context.Context) (string, error) {
	script := `
	const r = await fetch('https://api.bilibili.com/x/web-interface/nav', { credentials:'include' });
	const d = await r.json();
	if (!d || d.code !== 0 || !d.data || !d.data.isLogin) return { ok:false, error:'B 站未登录', code:d && d.code };
	return { ok:true, status:'read', uname:d.data.uname, mid:d.data.mid, sign:d.data.sign, level:d.data.level_info && d.data.level_info.current_level, coins:d.data.coins, vip:d.data.vipStatus===1 };
	`
	out, err := s.BrowserEval(ctx, "https://www.bilibili.com", script, false)
	if err != nil {
		return "", err
	}
	return socialResult(out)
}

func (s *Service) biliComment(ctx context.Context, bvid, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("text required")
	}
	script := biliScriptOnVideo(bvid, `
	const r = await fetch('https://api.bilibili.com/x/v2/reply/add', { method:'POST', credentials:'include', headers:{'Content-Type':'application/x-www-form-urlencoded'}, body:new URLSearchParams({ oid:String(window.__aid||0), type:'1', message:`+jsQuote(text)+`, csrf }) });
	const d = await r.json();
	return { ok:r.ok&&d.code===0, code:d.code, status:r.ok&&d.code===0?"api_confirmed":"rejected", visibility_verified:false, id:d.data?.rpid_str||d.data?.rpid };
	`)
	bvid, err := normalizeBVID(bvid)
	if err != nil {
		return "", err
	}
	data, err := biliGet(ctx, "/x/web-interface/view?bvid="+bvid)
	if err != nil {
		return "", err
	}
	aid := fmt.Sprint(data["aid"])
	if aid == "" || aid == "<nil>" || aid == "0" {
		return "", fmt.Errorf("cannot resolve aid")
	}
	script = strings.Replace(script, "String(window.__aid||0)", jsQuote(aid), 1)
	out, err := s.socialWrite(ctx, "bilibili", "video_write", "https://www.bilibili.com/video/"+bvid, script)
	if err != nil {
		return "", err
	}
	return socialResult(out)
}

func (s *Service) biliLike(ctx context.Context, bvid string, like bool) (string, error) {
	bvid, err := normalizeBVID(bvid)
	if err != nil {
		return "", err
	}
	l := "2"
	if like {
		l = "1"
	}
	script := biliScriptOnVideo(bvid, `
	const r = await fetch('https://api.bilibili.com/x/web-interface/archive/like', { method:'POST', credentials:'include', headers:{'Content-Type':'application/x-www-form-urlencoded'}, body:new URLSearchParams({ bvid:`+jsQuote(bvid)+`, like:'`+l+`', csrf }) });
	const d = await r.json();
	return { ok:r.ok&&d.code===0, code:d.code, status:r.ok&&d.code===0?"api_confirmed":"rejected", visibility_verified:false, id:d.data?.rpid_str||d.data?.rpid };
	`)
	out, err := s.socialWrite(ctx, "bilibili", "video_write", "https://www.bilibili.com/video/"+bvid, script)
	if err != nil {
		return "", err
	}
	return socialResult(out)
}

func (s *Service) biliProfile(ctx context.Context, uname, sign string) (string, error) {
	if strings.TrimSpace(uname) == "" && strings.TrimSpace(sign) == "" {
		return "", fmt.Errorf("profile fields required")
	}
	script := `
	const csrf = (document.cookie.match(/(?:^|; )bili_jct=([^;]+)/)||[])[1] || '';
	if (!csrf) return { ok:false, error:'未登录 B 站' };
	const body = new URLSearchParams({ csrf });
	if (` + jsQuote(uname) + `) body.set('uname', ` + jsQuote(uname) + `);
	if (` + jsQuote(sign) + `) body.set('usersign', ` + jsQuote(sign) + `);
	const r = await fetch('https://api.bilibili.com/x/member/web/update', { method:'POST', credentials:'include', body });
	const d = await r.json();
	return { ok:r.ok&&d.code===0, code:d.code, status:r.ok&&d.code===0?"api_confirmed":"rejected", visibility_verified:false, id:d.data?.rpid_str||d.data?.rpid };
	`
	out, err := s.socialWrite(ctx, "bilibili", "profile", "https://member.bilibili.com/platform/home", script)
	if err != nil {
		return "", err
	}
	return socialResult(out)
}

func (s *Service) biliPost(ctx context.Context, text string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return "", fmt.Errorf("text required")
	}
	script := `
	const csrf = (document.cookie.match(/(?:^|; )bili_jct=([^;]+)/)||[])[1] || '';
	if (!csrf) return { ok:false, error:'未登录 B 站' };
	const dynReq = { content: { contents: [{ raw_text: ` + jsQuote(text) + `, type: 1, biz_id: '' }] }, scene: 1, attach_card: null, upload_id: '', meta: { app_meta: { from: 'web' } } };
	const r = await fetch('https://api.bilibili.com/x/dynamic/feed/create/dyn?platform=web&csrf=' + encodeURIComponent(csrf), { method:'POST', credentials:'include', headers:{'Content-Type':'application/json'}, body: JSON.stringify({ dyn_req: dynReq }) });
	const d = await r.json();
	return { ok:r.ok&&d.code===0, code:d.code, status:r.ok&&d.code===0?"api_confirmed":"rejected", visibility_verified:false, id:d.data?.dyn_id_str };
	`
	out, err := s.socialWrite(ctx, "bilibili", "post", "https://t.bilibili.com", script)
	if err != nil {
		return "", err
	}
	return socialResult(out)
}

func (s *Service) xProfile(ctx context.Context, name, bio string) (string, error) {
	if strings.TrimSpace(name) == "" && strings.TrimSpace(bio) == "" {
		return "", fmt.Errorf("name or bio required")
	}
	script := xResponseObserver + `
	const setVal = (el, val) => {
	  if (!el || !val) return false;
	  const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
	  const setter = Object.getOwnPropertyDescriptor(proto, 'value')?.set;
	  setter ? setter.call(el, val) : (el.value = val);
	  el.dispatchEvent(new Event('input', { bubbles: true }));
	  el.dispatchEvent(new Event('change', { bubbles: true }));
	  return true;
	};
	const name = document.querySelector('input[name="displayName"]') || document.querySelector('input[autocomplete="name"]');
	const bio = document.querySelector('textarea[name="description"]') || document.querySelector('textarea');
	if (!name && !bio) return { ok:false, error:'没有找到资料编辑表单（可能未登录 X）' };
	setVal(name, ` + jsQuote(name) + `);
	setVal(bio, ` + jsQuote(bio) + `);
	await new Promise(r=>setTimeout(r,600));
	const btn = [...document.querySelectorAll('[data-testid="Profile_Save_Button"],button')].find(b=>/save|保存/i.test(b.textContent||''));
	if (!btn) return { ok:false, error:'没有找到保存按钮' };
 const response = observeXResponse('update_profile');
 btn.click();
 const observed = await response;
 if (!observed || typeof observed !== 'object') return {ok:false,status:'unknown',code:'social.result_unconfirmed',retry_safe:false};
 if (observed.errors?.length) return {ok:false,status:'rejected',code:'social.response_rejected',retry_safe:false};
 if (!observed.id_str || (` + jsQuote(name) + ` && observed.name !== ` + jsQuote(name) + `) || (` + jsQuote(bio) + ` && observed.description !== ` + jsQuote(bio) + `)) return {ok:false,status:'unknown',code:'social.result_unconfirmed',retry_safe:false};
 return {ok:true,status:'api_confirmed',account_id:observed.id_str,visibility_verified:false};
	`
	out, err := s.socialWrite(ctx, "x", "profile", "https://x.com/settings/profile", script)
	if err != nil {
		return "", err
	}
	return socialResult(out)
}

// Observe only the response to the operation initiated in this page. A click or
// an empty shim response never constitutes platform confirmation.
const xResponseObserver = `
const observeXResponse = (operation) => new Promise(resolve => {
 let settled=false;
 const originalFetch=window.fetch;
 const originalOpen=XMLHttpRequest.prototype.open;
 const originalSend=XMLHttpRequest.prototype.send;
 const finish=value=>{if(settled)return;settled=true;clearTimeout(timer);window.fetch=originalFetch;XMLHttpRequest.prototype.open=originalOpen;XMLHttpRequest.prototype.send=originalSend;resolve(value)};
 const accept=(url,status,body)=>{if(String(url).includes(operation)){if(status>=200&&status<300)finish(body);else finish({errors:[{code:status}]})}};
 const timer=setTimeout(()=>finish(null),10000);
 window.fetch=async function(...args){const r=await originalFetch.apply(this,args);const u=typeof args[0]==='string'?args[0]:args[0]?.url; if(String(u).includes(operation)) {try{accept(u,r.status,await r.clone().json())}catch{finish(null)}}return r};
 XMLHttpRequest.prototype.open=function(method,url,...rest){this.__littlyURL=url;return originalOpen.call(this,method,url,...rest)};
 XMLHttpRequest.prototype.send=function(...args){this.addEventListener('load',()=>{if(String(this.__littlyURL).includes(operation)){try{accept(this.__littlyURL,this.status,this.responseType==='json'?this.response:JSON.parse(this.responseText))}catch{finish(null)}}},{once:true});return originalSend.apply(this,args)};
});
`
