package app

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

var bvIDRe = regexp.MustCompile(`BV[0-9A-Za-z]{10}`)

var biliHTTP = &http.Client{Timeout: 15 * time.Second}

func biliGet(ctx context.Context, path string) (map[string]any, error) {
	return biliGetFrom(ctx, "https://api.bilibili.com", path)
}
func biliGetFrom(ctx context.Context, base, path string) (map[string]any, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0")
	req.Header.Set("Referer", "https://www.bilibili.com/")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9")
	resp, err := biliHTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("bilibili HTTP request failed (status %d)", resp.StatusCode)
	}
	var out map[string]any
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 4<<20))
	decoder.UseNumber()
	if err := decoder.Decode(&out); err != nil {
		return nil, err
	}
	code, ok := out["code"].(json.Number)
	if !ok || code.String() != "0" {
		message := "unspecified API error"
		if raw, ok := out["message"].(string); ok && strings.TrimSpace(raw) != "" {
			message = truncate(raw, 160)
		}
		return nil, fmt.Errorf("bilibili API rejected response (code %s: %s)", func() string {
			if ok {
				return code.String()
			}
			return "missing"
		}(), message)
	}
	data, _ := out["data"].(map[string]any)
	if data == nil {
		return nil, fmt.Errorf("bilibili empty data")
	}
	return data, nil
}

func (s *Service) fetchBili(ctx context.Context, path string) (map[string]any, error) {
	if s.biliAPI != nil {
		return s.biliAPI(ctx, path)
	}
	return biliGet(ctx, path)
}

func cleanBiliTitle(s string) string {
	s = regexp.MustCompile(`<[^>]+>`).ReplaceAllString(s, "")
	return strings.TrimSpace(html.UnescapeString(s))
}

func fmtNum(v any) string {
	f := biliNumber(v)
	if f >= 100000000 {
		return fmt.Sprintf("%.1f亿", f/1e8)
	}
	if f >= 10000 {
		return fmt.Sprintf("%.1f万", f/1e4)
	}
	return fmt.Sprintf("%.0f", f)
}

func (s *Service) biliHot(ctx context.Context, limit int) (string, error) {
	if limit <= 0 || limit > 30 {
		limit = 10
	}
	data, err := s.fetchBili(ctx, fmt.Sprintf("/x/web-interface/popular?ps=%d&pn=1", limit))
	if err != nil {
		return "", err
	}
	list, _ := data["list"].([]any)
	var b strings.Builder
	b.WriteString("B 站热门（自己刷到的）：\n")
	for i, raw := range list {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		stat, _ := m["stat"].(map[string]any)
		fmt.Fprintf(&b, "%d. %s | %s | 播放%s | %s\n   %s\n", i+1, m["bvid"], cleanBiliTitle(fmt.Sprint(m["title"])), fmtNum(stat["view"]), fmt.Sprint(biliObject(m["owner"])["name"]), fmt.Sprint(m["desc"]))
	}
	return b.String(), nil
}

func (s *Service) biliSearch(ctx context.Context, keyword string, limit int) (string, error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return "", fmt.Errorf("keyword required")
	}
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	data, err := s.fetchBili(ctx, "/x/web-interface/search/type?search_type=video&keyword="+url.QueryEscape(keyword))
	if err != nil {
		// Public API gets -412 without a browser cookie; fall back to her real
		// browser for the search page (same as a human browsing Bilibili).
		if out, berr := s.Browse(ctx, "https://search.bilibili.com/all?keyword="+url.QueryEscape(keyword), false); berr == nil {
			if text, _ := out["text"].(string); strings.TrimSpace(text) != "" {
				return "B 站搜索（浏览器看到的）「" + keyword + "」：\n" + truncate(text, 5000), nil
			}
		}
		return "", err
	}
	list, _ := data["result"].([]any)
	var b strings.Builder
	fmt.Fprintf(&b, "B 站搜索「%s」：\n", keyword)
	n := 0
	for _, raw := range list {
		m, _ := raw.(map[string]any)
		if m == nil || m["bvid"] == nil {
			continue
		}
		n++
		fmt.Fprintf(&b, "%d. %s | %s | UP %s | 播放%s\n   https://www.bilibili.com/video/%s\n", n, m["bvid"], cleanBiliTitle(fmt.Sprint(m["title"])), fmt.Sprint(m["author"]), fmtNum(m["play"]), m["bvid"])
		if n >= limit {
			break
		}
	}
	if n == 0 {
		b.WriteString("（没搜到）\n")
	}
	return b.String(), nil
}

func (s *Service) biliVideo(ctx context.Context, bvid string) (string, error) {
	bvid = strings.TrimSpace(bvid)
	if m := bvIDRe.FindString(bvid); m != "" {
		bvid = m
	}
	if !bvIDRe.MatchString(bvid) || len(bvid) != 12 {
		return "", fmt.Errorf("invalid Bilibili video ID")
	}
	data, err := s.fetchBili(ctx, "/x/web-interface/view?bvid="+url.QueryEscape(bvid))
	if err != nil {
		// Public Bilibili APIs commonly reject server IPs (e.g. -412). Reuse
		// Littly's guarded persistent workspace browser rather than inventing auth.
		page, browserErr := s.Browse(ctx, "https://www.bilibili.com/video/"+bvid, false)
		if browserErr != nil {
			return "", fmt.Errorf("B站视频接口暂不可用（%v）；浏览器页面回退失败（%v）", err, browserErr)
		}
		title, _ := page["title"].(string)
		text, _ := page["text"].(string)
		title = cleanBiliTitle(strings.TrimSuffix(title, "_哔哩哔哩_bilibili"))
		text = strings.TrimSpace(text)
		if title == "" && text == "" {
			return "", fmt.Errorf("B站接口拒绝请求，视频网页未提供可读正文")
		}
		if len([]rune(text)) > 8000 {
			text = string([]rune(text)[:8000]) + "…"
		}
		if title == "" {
			title = bvid
		}
		return fmt.Sprintf("视频：%s（%s）\n来源：B站网页公开内容\n%s\n链接：https://www.bilibili.com/video/%s", title, bvid, text, bvid), nil
	}
	stat, _ := data["stat"].(map[string]any)
	owner, _ := data["owner"].(map[string]any)
	dur := biliNumber(data["duration"])
	pub := biliNumber(data["pubdate"])
	var b strings.Builder
	fmt.Fprintf(&b, "视频：%s（%s）\nUP：%s\n时长：%d分%d秒 | 播放%s 弹幕%s 评论%s 点赞%s\n发布：%s\n%s\n链接：https://www.bilibili.com/video/%s\n",
		cleanBiliTitle(fmt.Sprint(data["title"])), bvid, fmt.Sprint(owner["name"]), int(dur)/60, int(dur)%60,
		fmtNum(stat["view"]), fmtNum(stat["danmaku"]), fmtNum(stat["reply"]), fmtNum(stat["like"]),
		time.Unix(int64(pub), 0).Format("2006-01-02"), fmt.Sprint(data["desc"]), bvid)
	return b.String(), nil
}

func (s *Service) biliComments(ctx context.Context, bvid string, limit int) (string, error) {
	bvid = strings.TrimSpace(bvid)
	if m := bvIDRe.FindString(bvid); m != "" {
		bvid = m
	}
	if bvid == "" {
		return "", fmt.Errorf("bvid required")
	}
	if limit <= 0 || limit > 20 {
		limit = 10
	}
	view, err := s.fetchBili(ctx, "/x/web-interface/view?bvid="+url.QueryEscape(bvid))
	if err != nil {
		return "", err
	}
	aid, ok := view["aid"].(json.Number)
	if !ok || aid.String() == "0" {
		return "", fmt.Errorf("cannot resolve aid")
	}
	data, err := s.fetchBili(ctx, fmt.Sprintf("/x/v2/reply?type=1&oid=%s&sort=2&ps=%d&pn=1", url.QueryEscape(aid.String()), limit))
	if err != nil {
		return "", err
	}
	replies, _ := data["replies"].([]any)
	var b strings.Builder
	fmt.Fprintf(&b, "视频 %s 的热门评论：\n", bvid)
	for i, raw := range replies {
		m, _ := raw.(map[string]any)
		if m == nil {
			continue
		}
		member, _ := m["member"].(map[string]any)
		content, _ := m["content"].(map[string]any)
		fmt.Fprintf(&b, "%d. %s：%s（赞%s）\n", i+1, fmt.Sprint(member["uname"]), strings.TrimSpace(fmt.Sprint(content["message"])), fmtNum(m["like"]))
		if i+1 >= limit {
			break
		}
	}
	if len(replies) == 0 {
		b.WriteString("（没有评论）\n")
	}
	return b.String(), nil
}

func (s *Service) xView(ctx context.Context, target string) (string, error) {
	target = strings.TrimSpace(target)
	if target == "" {
		return "", fmt.Errorf("query or url required")
	}
	u := target
	if !strings.HasPrefix(u, "http") {
		u = "https://x.com/search?q=" + url.QueryEscape(u)
	}
	out, err := s.Browse(ctx, u, false)
	if err != nil {
		return "", err
	}
	text, _ := out["text"].(string)
	return "X 页面（浏览器看到的）：\n" + truncate(text, 4000), nil
}

func biliObject(v any) map[string]any { m, _ := v.(map[string]any); return m }
func biliNumber(v any) float64 {
	switch n := v.(type) {
	case json.Number:
		f, _ := n.Float64()
		return f
	case float64:
		return n
	}
	return 0
}
func normalizeBVID(v string) (string, error) {
	m := bvIDRe.FindString(strings.TrimSpace(v))
	if m == "" {
		return "", fmt.Errorf("invalid Bilibili video ID")
	}
	return m, nil
}
