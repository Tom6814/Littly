package app

import (
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
	"sort"
	"strconv"
	"strings"
)

func (h *Handler) memoryRecordsRoute(c echo.Context) error {
	path := "memories"
	if rest := strings.TrimPrefix(c.Param("*"), "/"); rest != "" {
		path += "/" + rest
	}
	if strings.HasPrefix(path, "memories/") {
		return h.memoryMutationHTTP(c, path, false)
	}
	return h.memoryRecordsHTTP(c, path, false)
}
func (h *Handler) memoryIndexRoute(c echo.Context) error {
	path := "memory/" + c.Param("view")
	if c.Param("view") == "staging" {
		if c.Request().Method != "GET" {
			return consoleError(405)
		}
		return h.memoryStagingHTTP(c, false)
	}
	if c.Param("view") == "profile" {
		return h.memoryProfileHTTP(c, false)
	}
	return h.memoryRecordsHTTP(c, path, false)
}
func (h *Handler) memoryEntryRoute(c echo.Context) error {
	path := "memory/entries/" + c.Param("id")
	if action := c.Param("action"); action != "" {
		if action == "history" {
			return h.memoryVersionsHTTP(c, c.Param("id"), false)
		}
		path += "/" + action
	}
	return h.memoryMutationHTTP(c, path, false)
}
func (h *Handler) memoryRecordsHTTP(c echo.Context, path string, compat bool) error {
	respond := func(value any) error {
		if compat {
			return consoleOK(c, value)
		}
		return c.JSON(200, value)
	}
	method := c.Request().Method
	st := h.svc.st.Snapshot()
	if path == "memories" && method == "POST" {
		var body struct {
			Title      string `json:"title"`
			Content    string `json:"content"`
			Body       string `json:"body"`
			Domain     string `json:"domain"`
			Category   string `json:"category"`
			Sender     string `json:"sender"`
			Importance int    `json:"importance"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if body.Content == "" {
			body.Content = body.Body
		}
		if strings.TrimSpace(body.Content) == "" {
			return consoleError(400)
		}
		if body.Title == "" {
			body.Title = truncate(body.Content, 30)
		}
		if body.Domain == "" {
			body.Domain = body.Category
		}
		if body.Domain == "" {
			body.Domain = "life"
		}
		if body.Importance == 0 {
			body.Importance = 3
		}
		if body.Importance < 1 || body.Importance > 5 {
			return consoleError(400)
		}
		if body.Sender == "" {
			body.Sender = "owner"
		}
		if body.Sender != "owner" {
			return consoleError(403)
		}
		if body.Sender != "" {
			if _, ok := h.svc.st.GetPerson(body.Sender); !ok {
				return consoleError(404)
			}
		}
		receipt, err := h.svc.SubmitMemory(c.Request().Context(), MemoryCommand{
			Intent: IntentImport, Title: body.Title, Body: body.Content,
			Domain: body.Domain, Kind: "episodic", Assertion: "user_statement",
			Importance: body.Importance, Visibility: "relationship", VisibilityPeopleID: body.Sender,
			PeopleIDs: []string{body.Sender}, EventTime: h.svc.Now(), EventTimeKnown: true,
			TimePrecision: store.PrecisionMinute,
			RequestKey:    "console:create:" + body.Sender + ":" + body.Title + ":" + body.Content,
			Origin:        "console",
		})
		if err != nil {
			return consoleInternal(err)
		}
		for _, m := range h.svc.st.Snapshot().Memories {
			if m.ID == receipt.MemoryID {
				return respond(map[string]any{"memory": consoleMemory(m), "receipt": receipt})
			}
		}
		return respond(map[string]any{"memory": nil, "receipt": receipt})
	}
	if (path == "memories" || path == "memory/entries" || path == "memory/search" || path == "memory/domains") && method == "GET" {
		out := []any{}
		domains := map[string]int{}
		query := strings.ToLower(c.QueryParam("q"))
		sender, err := memoryContactFilter(c)
		if err != nil {
			return err
		}
		domain := c.QueryParam("domain")
		history, _, historyErr := consoleMemoryRecords(&st)
		if historyErr != nil {
			return consoleInternal(historyErr)
		}
		for _, m := range st.Memories {
			if domain == "history" {
				continue
			}
			if !memoryVisible(m, "owner") {
				continue
			}
			if !memoryMatchesContact(m, sender) {
				continue
			}
			if domain != "" && domain != m.Domain {
				continue
			}
			if query != "" && !strings.Contains(strings.ToLower(m.Title+" "+m.Body), query) {
				continue
			}
			domains[m.Domain]++
			out = append(out, consoleMemoryView(m, &st, nil))
		}
		if domain == "history" || c.QueryParam("includeDeleted") == "true" || path == "memory/domains" {
			for _, record := range history {
				m := record.Memory
				if !memoryVisibleInHistory(m, "owner") {
					continue
				}
				if !memoryMatchesContact(m, sender) {
					continue
				}
				if query != "" && !strings.Contains(strings.ToLower(m.Title+" "+m.Body), query) {
					continue
				}
				domains["history"]++
				if domain == "history" || c.QueryParam("includeDeleted") == "true" {
					copy := record
					out = append(out, consoleMemoryView(m, &st, &copy))
				}
			}
		}
		total := len(out)
		offset := 0
		if raw := c.QueryParam("offset"); raw != "" {
			value, err := strconv.Atoi(raw)
			if err != nil || value < 0 {
				return consoleError(400)
			}
			offset = value
		}
		if offset > len(out) {
			offset = len(out)
		}
		limit := consoleLimit(c, 200)
		end := offset + limit
		if end > len(out) {
			end = len(out)
		}
		out = out[offset:end]
		switch path {
		case "memories":
			return respond(map[string]any{"memories": out})
		case "memory/search":
			return respond(map[string]any{"available": true, "results": out})
		case "memory/domains":
			ds := []any{}
			for d, count := range domains {
				ds = append(ds, map[string]any{"domain": d, "label": d, "count": count})
			}
			sort.Slice(ds, func(i, j int) bool {
				return ds[i].(map[string]any)["domain"].(string) < ds[j].(map[string]any)["domain"].(string)
			})
			return respond(map[string]any{"available": true, "domains": ds})
		default:
			return respond(map[string]any{"available": true, "entries": out, "total": total})
		}
	}
	return consoleError(405)
}
