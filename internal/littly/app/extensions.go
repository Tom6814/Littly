package app

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

// Extensions are capabilities the host ships and the person may turn on or off.
//
// There is deliberately no plugin loader and no third-party code execution here:
// an extension is a declared capability implemented by this binary. Its identity
// and permissions live in code, so a state file cannot invent one. If a future
// SDK allows external code, it must come with its own isolation and review.
type extensionDef struct {
	ID           string
	Version      string
	Title        string
	Description  string
	Capabilities []string
}

func builtinExtensions() []extensionDef {
	return []extensionDef{
		{
			ID: "rss", Version: "1", Title: "订阅源（RSS / Atom）",
			Description:  "让她只读抓取公开的 RSS/Atom 源，把标题、链接和时间带回来。她不会因此获得发帖或改动的能力。",
			Capabilities: []string{"net:http", "tool:rss_read"},
		},
		{
			ID: "reading", Version: "1", Title: "阅读清单",
			Description:  "把她想读的链接记进自己的工作台，之后能再找回来。只写她自己的目录，不联网、不代表她读过。",
			Capabilities: []string{"workspace:write", "tool:reading_save", "tool:reading_list"},
		},
	}
}

func extensionDefByID(id string) (extensionDef, bool) {
	for _, def := range builtinExtensions() {
		if def.ID == id {
			return def, true
		}
	}
	return extensionDef{}, false
}

func extensionStateMap(st *store.State) map[string]store.Extension {
	out := map[string]store.Extension{}
	for _, e := range st.Extensions {
		out[e.ID] = e
	}
	return out
}

// extensionViews merges the host's declared extensions with the stored
// enable state. A capability that exists in code but was never toggled shows as
// installed-but-off, not as missing.
func (s *Service) extensionViews() []map[string]any {
	st := s.st.Snapshot()
	state := extensionStateMap(&st)
	out := make([]map[string]any, 0, len(builtinExtensions()))
	for _, def := range builtinExtensions() {
		cur := state[def.ID]
		view := map[string]any{
			"id": def.ID, "version": def.Version, "title": def.Title,
			"description": def.Description, "capabilities": def.Capabilities,
			"enabled": cur.Enabled, "failure": cur.Failure,
			"enabled_at": cur.EnabledAt, "updated_at": cur.UpdatedAt,
		}
		if def.ID == "rss" {
			view["config"] = store.RSSConfig{MaxItems: rssConfiguredLimit(cur)}
		}
		out = append(out, view)
	}
	return out
}

func (s *Service) extensionEnabled(id string) bool {
	st := s.st.Snapshot()
	cur, ok := extensionStateMap(&st)[id]
	return ok && cur.Enabled
}

// SetExtensionEnabled turns one host extension on or off. Unknown ids are
// rejected instead of being created: installed identity is not user data.
func (s *Service) SetExtensionEnabled(id string, enabled bool) error {
	s.extensionMu.Lock()
	defer s.extensionMu.Unlock()
	def, ok := extensionDefByID(id)
	if !ok {
		return fmt.Errorf("unknown extension %q", id)
	}
	now := nowUTC()
	err := s.st.Mutate(func(st *store.State) error {
		for i := range st.Extensions {
			if st.Extensions[i].ID != id {
				continue
			}
			st.Extensions[i].Version = def.Version
			st.Extensions[i].Enabled = enabled
			st.Extensions[i].UpdatedAt = now
			st.Extensions[i].Failure = ""
			if enabled {
				st.Extensions[i].EnabledAt = &now
				s.st.AppendEvent(st, "extension", "启用了扩展："+def.Title, "", "", "")
			} else {
				st.Extensions[i].EnabledAt = nil
				s.st.AppendEvent(st, "extension", "停用了扩展："+def.Title, "", "", "")
			}
			return nil
		}
		e := store.Extension{ID: id, Version: def.Version, Enabled: enabled, UpdatedAt: now}
		if enabled {
			e.EnabledAt = &now
		}
		st.Extensions = append(st.Extensions, e)
		verb := "停用了扩展："
		if enabled {
			verb = "启用了扩展："
		}
		s.st.AppendEvent(st, "extension", verb+def.Title, "", "", "")
		return nil
	})
	if err == nil && id == "rss" && !enabled {
		for _, cancel := range s.rssCalls {
			cancel()
		}
	}
	return err
}

// beginRSSCall serializes admission with toggles. A request admitted before
// disable is canceled; one arriving afterwards cannot start.
func (s *Service) beginRSSCall(parent context.Context) (context.Context, func(), error) {
	s.extensionMu.Lock()
	defer s.extensionMu.Unlock()
	if !s.extensionEnabled("rss") {
		return nil, nil, fmt.Errorf("rss extension is disabled")
	}
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	s.rssCallID++
	id := s.rssCallID
	if s.rssCalls == nil {
		s.rssCalls = map[uint64]context.CancelFunc{}
	}
	s.rssCalls[id] = cancel
	return ctx, func() {
		cancel()
		s.extensionMu.Lock()
		delete(s.rssCalls, id)
		s.extensionMu.Unlock()
	}, nil
}

// recordExtensionFailure keeps the last reason an extension failed, so a
// disabled-by-error capability is visible instead of silently missing.
func (s *Service) recordExtensionFailure(id string, cause error) {
	if cause == nil {
		return
	}
	now := nowUTC()
	_ = s.st.Mutate(func(st *store.State) error {
		for i := range st.Extensions {
			if st.Extensions[i].ID == id {
				st.Extensions[i].Failure = truncate(cause.Error(), 200)
				st.Extensions[i].UpdatedAt = now
				return nil
			}
		}
		return nil
	})
}

func (s *Service) clearExtensionFailure(id string) {
	_ = s.st.Mutate(func(st *store.State) error {
		for i := range st.Extensions {
			if st.Extensions[i].ID == id && st.Extensions[i].Failure != "" {
				st.Extensions[i].Failure = ""
				st.Extensions[i].UpdatedAt = nowUTC()
			}
		}
		return nil
	})
}

// RSS reading -----------------------------------------------------------------

const (
	rssMaxBytes = 512 << 10
	rssMaxItems = 20
)

type rssItem struct {
	Title     string `json:"title"`
	Link      string `json:"link"`
	Published string `json:"published,omitempty"`
}

type feedDoc struct {
	XMLName xml.Name
	// RSS
	Channel struct {
		Title string `xml:"title"`
		Items []struct {
			Title   string `xml:"title"`
			Link    string `xml:"link"`
			PubDate string `xml:"pubDate"`
			Date    string `xml:"date"`
		} `xml:"item"`
	} `xml:"channel"`
	// Atom
	Title   string `xml:"title"`
	Entries []struct {
		Title     string `xml:"title"`
		Updated   string `xml:"updated"`
		Published string `xml:"published"`
		Links     []struct {
			Href string `xml:"href,attr"`
			Rel  string `xml:"rel,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

// toolRSSRead fetches one public feed and returns a bounded list of entries.
// It never writes anything except the extension's last-failure field.
func (s *Service) toolRSSRead(ctx context.Context, rawurl string, limit int) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawurl))
	if err != nil {
		return "", err
	}
	if err := validateFeedURL(u); err != nil {
		return "", err
	}
	return s.readFeed(ctx, rawurl, limit, publicFeedClient())
}

// The explicit client parameter lets parser tests use local fixtures; production
// always enters through toolRSSRead with the public-only transport.
func (s *Service) readFeed(ctx context.Context, rawurl string, limit int, client *http.Client) (string, error) {
	if !s.extensionEnabled("rss") {
		return "", fmt.Errorf("%s: 扩展 rss 未启用", ToolReasonNotPermitted)
	}
	if !s.Config().Workbench.AllowNetwork {
		return "", fmt.Errorf("network is disabled")
	}
	rawurl = strings.TrimSpace(rawurl)
	if !strings.HasPrefix(rawurl, "http://") && !strings.HasPrefix(rawurl, "https://") {
		return "", fmt.Errorf("only http(s) feed urls are allowed")
	}
	configured := s.rssItemLimit()
	if limit <= 0 || limit > configured {
		limit = configured
	}
	reqCtx, cancel, err := s.beginRSSCall(ctx)
	if err != nil {
		return "", err
	}
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawurl, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml, text/xml;q=0.9, */*;q=0.5")
	resp, err := client.Do(req)
	if err != nil {
		s.recordExtensionFailure("rss", err)
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		err = fmt.Errorf("feed returned status %d", resp.StatusCode)
		s.recordExtensionFailure("rss", err)
		return "", err
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, rssMaxBytes+1))
	if err != nil {
		s.recordExtensionFailure("rss", err)
		return "", err
	}
	if len(body) > rssMaxBytes {
		err = fmt.Errorf("feed is larger than %d bytes", rssMaxBytes)
		s.recordExtensionFailure("rss", err)
		return "", err
	}
	var doc feedDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		s.recordExtensionFailure("rss", err)
		return "", fmt.Errorf("not a readable RSS/Atom feed: %w", err)
	}
	if doc.XMLName.Local != "rss" && doc.XMLName.Local != "feed" {
		return "", fmt.Errorf("not an RSS/Atom document")
	}
	title := strings.TrimSpace(doc.Channel.Title)
	if title == "" {
		title = strings.TrimSpace(doc.Title)
	}
	items := make([]rssItem, 0, limit)
	for _, it := range doc.Channel.Items {
		items = append(items, rssItem{
			Title: truncate(strings.TrimSpace(it.Title), 300), Link: strings.TrimSpace(it.Link),
			Published: firstNonEmpty(it.PubDate, it.Date),
		})
		if len(items) >= limit {
			break
		}
	}
	for _, en := range doc.Entries {
		if len(items) >= limit {
			break
		}
		link := ""
		for _, l := range en.Links {
			if l.Rel == "" || l.Rel == "alternate" {
				link = l.Href
				break
			}
		}
		items = append(items, rssItem{
			Title: truncate(strings.TrimSpace(en.Title), 300), Link: link,
			Published: firstNonEmpty(en.Published, en.Updated),
		})
	}
	if len(items) == 0 && title == "" {
		s.recordExtensionFailure("rss", fmt.Errorf("feed has no entries"))
		return "", fmt.Errorf("feed has no entries")
	}
	if err := reqCtx.Err(); err != nil {
		return "", err
	}
	s.clearExtensionFailure("rss")
	kind := "rss"
	if strings.EqualFold(doc.XMLName.Local, "feed") {
		kind = "atom"
	}
	out, err := json.Marshal(map[string]any{
		"feed":  map[string]any{"title": truncate(title, 200), "kind": kind, "url": rawurl},
		"items": items, "count": len(items), "untrusted": true,
	})
	if err != nil {
		return "", err
	}
	return string(out), nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// HTTP surface ---------------------------------------------------------------

func (h *Handler) extensions(c echo.Context) error {
	return c.JSON(http.StatusOK, map[string]any{
		"extensions": h.svc.extensionViews(),
		// The tool is only usable when network access is allowed; saying so up
		// front avoids a toggle that silently does nothing.
		"network_allowed": h.svc.Config().Workbench.AllowNetwork,
	})
}

func (h *Handler) extensionToggle(c echo.Context) error {
	id := strings.TrimSpace(c.Param("id"))
	if _, ok := extensionDefByID(id); !ok {
		return echo.NewHTTPError(http.StatusNotFound, "unknown extension")
	}
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := consoleBody(c, &body); err != nil {
		return err
	}
	if body.Enabled == nil {
		return echo.NewHTTPError(http.StatusBadRequest, "enabled is required")
	}
	if err := h.svc.SetExtensionEnabled(id, *body.Enabled); err != nil {
		return err
	}
	for _, view := range h.svc.extensionViews() {
		if view["id"] == id {
			return c.JSON(http.StatusOK, view)
		}
	}
	return echo.NewHTTPError(http.StatusInternalServerError, "extension state missing")
}

// Reading list -----------------------------------------------------------------

const (
	readingListPath   = "home/reading/list.jsonl"
	readingMaxBytes   = 1 << 20
	readingMaxEntries = 500
)

type readingEntry struct {
	At    string `json:"at"`
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
	Note  string `json:"note,omitempty"`
}

func (s *Service) readingPath() (string, error) {
	p, err := s.workspacePath(readingListPath)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	return p, nil
}

func (s *Service) readingByteLimit() int64 {
	if configured := s.Config().Workbench.MaxFileBytes; configured > 0 && configured < readingMaxBytes {
		return configured
	}
	return readingMaxBytes
}

// readReadingList bounds the read before allocation and refuses malformed
// records instead of silently dropping them during the next save.
func (s *Service) readReadingList() ([]readingEntry, error) {
	root, err := os.OpenRoot(s.Config().Workbench.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	f, err := root.Open(readingListPath)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, s.readingByteLimit()+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > s.readingByteLimit() {
		return nil, fmt.Errorf("reading list exceeds %d bytes", s.readingByteLimit())
	}
	out := []readingEntry{}
	for i, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var e readingEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil || e.URL == "" {
			return nil, fmt.Errorf("reading list has an invalid record at line %d", i+1)
		}
		out = append(out, e)
		if len(out) > readingMaxEntries {
			return nil, fmt.Errorf("reading list exceeds %d entries", readingMaxEntries)
		}
	}
	return out, nil
}

// Replace the complete bounded list with an atomic rename inside an os.Root.
// Neither a symlink in the workspace nor a failed write can redirect the write
// outside the workspace or leave an appended half-record behind.
func (s *Service) writeReadingList(entries []readingEntry) error {
	var data []byte
	for _, entry := range entries {
		line, err := json.Marshal(entry)
		if err != nil {
			return err
		}
		data = append(data, line...)
		data = append(data, '\n')
		if int64(len(data)) > s.readingByteLimit() {
			return fmt.Errorf("reading list would exceed %d bytes", s.readingByteLimit())
		}
	}
	root, err := os.OpenRoot(s.Config().Workbench.Dir)
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.MkdirAll("home/reading", 0o755); err != nil {
		return err
	}
	tmp := "home/reading/.list-" + store.NewID("tmp")
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return root.Rename(tmp, readingListPath)
}

// toolReadingSave appends one link. A repeated url is reported, not duplicated:
// "I saved it twice" and "I saved two things" are different facts.
func (s *Service) toolReadingSave(rawurl, title, note string) (string, error) {
	// Serialize the check/dedup/write with disabling the extension as well.
	s.extensionMu.Lock()
	defer s.extensionMu.Unlock()
	if !s.extensionEnabled("reading") {
		return "", fmt.Errorf("%s: 扩展 reading 未启用", ToolReasonNotPermitted)
	}
	rawurl = strings.TrimSpace(rawurl)
	u, err := url.Parse(rawurl)
	if err != nil || u.Hostname() == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || len(rawurl) > 2000 {
		return "", fmt.Errorf("reading link must be a valid http(s) URL without credentials, at most 2000 bytes")
	}
	entries, err := s.readReadingList()
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if e.URL == rawurl {
			return jsonResult(map[string]any{"saved": false, "duplicate": true, "url": rawurl, "count": len(entries)}), nil
		}
	}
	if len(entries) >= readingMaxEntries {
		return "", fmt.Errorf("reading list is full (%d entries)", readingMaxEntries)
	}
	e := readingEntry{
		At: s.Now().Format(time.RFC3339), URL: rawurl,
		Title: truncate(strings.TrimSpace(title), 300), Note: truncate(strings.TrimSpace(note), 500),
	}
	if err := s.writeReadingList(append(entries, e)); err != nil {
		return "", err
	}
	return jsonResult(map[string]any{"saved": true, "url": e.URL, "count": len(entries) + 1}), nil
}

// toolReadingList returns the newest entries first.
func (s *Service) toolReadingList(limit int) (string, error) {
	s.extensionMu.Lock()
	defer s.extensionMu.Unlock()
	if !s.extensionEnabled("reading") {
		return "", fmt.Errorf("%s: 扩展 reading 未启用", ToolReasonNotPermitted)
	}
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	entries, err := s.readReadingList()
	if err != nil {
		return "", err
	}
	out := []readingEntry{}
	for i := len(entries) - 1; i >= 0 && len(out) < limit; i-- {
		out = append(out, entries[i])
	}
	return jsonResult(map[string]any{"items": out, "count": len(entries)}), nil
}
