package app

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

// RegisterConsole mounts the v1 console contract. Authentication is owned by the
// server's Littly middleware, including stream and download requests.
func (h *Handler) RegisterConsole(e *echo.Echo) {
	e.Any("/littly/api/console/*", h.consoleRoute)
}

func consoleOK(c echo.Context, value any) error {
	return c.JSON(http.StatusOK, map[string]any{"data": value})
}
func consoleError(status int) error   { return echo.NewHTTPError(status) }
func consoleInternal(err error) error { return echo.NewHTTPError(500).SetInternal(err) }
func consoleBody(c echo.Context, out any) error {
	if err := json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, 4<<20)).Decode(out); err != nil {
		return echo.NewHTTPError(400).SetInternal(err)
	}
	return nil
}

// ConsoleState is serialized as a typed document inside State.Meta. Native
// messages, people, memories and outbox remain in their canonical collections.
type consoleState struct {
	DeletedMessages map[string]bool     `json:"deletedMessages"`
	Settings        map[string]any      `json:"settings"`
	FirstMessage    string              `json:"firstMessage"`
	Onboarded       bool                `json:"onboarded"`
	WorldEntries    []consoleWorldEntry `json:"worldEntries"`
	Photos          []consolePhoto      `json:"photos"`
	Schedules       []consoleSchedule   `json:"schedules"`
	MCP             []consoleMCPServer  `json:"mcp"`
	Mail            consoleMailAccount  `json:"mail"`
	Growth          consoleGrowth       `json:"growth"`
	// CallPromises holds what she said she would do on a phone call and has not
	// done. It lives here because it belongs to the appointment domain, not to
	// memory, and it must survive every console write.
	CallPromises []map[string]any `json:"call_promises,omitempty"`
}

func readConsole(st *store.State) (consoleState, error) {
	d := consoleState{DeletedMessages: map[string]bool{}, Settings: map[string]any{}, WorldEntries: []consoleWorldEntry{}}
	if raw, ok := st.Meta["console.v1"]; ok {
		b, err := json.Marshal(raw)
		if err != nil {
			return d, err
		}
		if err := json.Unmarshal(b, &d); err != nil {
			return d, err
		}
	}
	if d.DeletedMessages == nil {
		d.DeletedMessages = map[string]bool{}
	}
	if d.Settings == nil {
		d.Settings = map[string]any{}
	}
	return d, nil
}

// writeConsole stores the console state.
//
// It overlays the struct onto the existing map instead of replacing it. Replacing
// silently dropped every key the struct does not model — a call promise or any
// future field disappeared the first time anything else touched the console —
// and that loss is invisible because the write otherwise succeeds.
func writeConsole(st *store.State, d consoleState) {
	if st.Meta == nil {
		st.Meta = map[string]any{}
	}
	merged := map[string]any{}
	if raw, ok := st.Meta["console.v1"].(map[string]any); ok {
		for k, v := range raw {
			merged[k] = v
		}
	}
	if b, err := json.Marshal(d); err == nil {
		var overlay map[string]any
		if json.Unmarshal(b, &overlay) == nil {
			for k, v := range overlay {
				merged[k] = v
			}
		}
	}
	st.Meta["console.v1"] = merged
}
func (h *Handler) mutateConsole(fn func(*consoleState, *store.State) error) error {
	return h.svc.st.Mutate(func(st *store.State) error {
		d, err := readConsole(st)
		if err != nil {
			return err
		}
		if err = fn(&d, st); err != nil {
			return err
		}
		writeConsole(st, d)
		return nil
	})
}
func (h *Handler) consoleRoute(c echo.Context) error {
	path := strings.Trim(c.Param("*"), "/")
	// Single-person installation: never silently accept another bot identity.
	if id := c.QueryParam("botId"); id != "" && id != "owner" {
		return consoleError(404)
	}
	switch {
	case path == "whispers" || strings.HasPrefix(path, "whispers/"):
		return h.consoleWhispers(c, path)
	case path == "settings/vision":
		return h.consoleVisionSettings(c)
	case path == "relations":
		return h.consoleRelations(c)
	case path == "relations/focus":
		return h.consoleRelationshipFocus(c)
	case path == "relations/profile":
		return h.consoleProfileItems(c)
	case path == "relations/heart-trace":
		return h.consoleHeartTraces(c)
	case path == "insights":
		return h.consoleInsights(c)
	case path == "ai/providers":
		if c.Request().Method == "POST" {
			return h.consoleAIProviderWrite(c)
		}
		return h.consoleAIProviders(c)
	case path == "memory/entries" || path == "memory/search" || path == "memory/domains" || path == "memories":
		return h.consoleData(c, path)
	case strings.HasSuffix(path, "/history") && strings.HasPrefix(path, "memory/entries/"):
		id := strings.TrimSuffix(strings.TrimPrefix(path, "memory/entries/"), "/history")
		return h.consoleMemoryVersions(c, id)
	case strings.HasPrefix(path, "memory/entries/") || strings.HasPrefix(path, "memories/"):
		return h.consoleMemoryMutation(c, path)
	case path == "memory/profile":
		return h.consoleMemoryProfile(c)
	case path == "memory/dream/status":
		return h.consoleMemoryDreamStatus(c)
	case path == "memory/staging":
		return h.consoleMemoryStaging(c)
	case path == "memory/staging/consolidate":
		return h.consoleMemoryConsolidate(c)
	case path == "memory/migrate":
		// There is no in-app migration for legacy memories. Reporting success
		// would tell the operator their old data was handled when nothing ran.
		return c.JSON(http.StatusNotImplemented, map[string]any{
			"code":   "memory.migration_unavailable",
			"detail": "这个版本没有内置的旧记忆迁移；请使用备份/导出，并在单独的数据迁移步骤中处理。",
		})
	case path == "today":
		return consoleOK(c, h.todayPayload())
	case path == "stats/activity":
		return h.consoleActivityStats(c)
	case strings.HasPrefix(path, "bind/"):
		return h.consoleBinding(c, path)
	case strings.HasPrefix(path, "qq/") || strings.HasPrefix(path, "snowluma/"):
		return h.consoleQQ(c, path)
	case strings.HasPrefix(path, "bili/qr/"):
		return h.consoleBiliQR(c, path)
	case strings.HasPrefix(path, "bili/") || strings.HasPrefix(path, "x/"):
		return h.consoleSocial(c, path)
	case strings.HasPrefix(path, "call/"):
		return h.consoleCall(c, path)
	case strings.HasPrefix(path, "mcp/"):
		return h.consoleMCP(c, path)
	case strings.HasPrefix(path, "debug/"):
		return h.consoleDebug(c, path)
	case path == "plugins" && c.Request().Method == "GET":
		// There is no extension runtime yet. A fixed empty list would look like
		// "nothing installed" while the capability does not exist at all.
		return c.JSON(http.StatusNotImplemented, map[string]any{
			"code":   "plugins.unavailable",
			"detail": "这个版本还没有扩展机制；插件页不提供安装或启用。",
		})
	case path == "channels" && c.Request().Method == "GET":
		return h.consoleChannels(c)
	case strings.HasPrefix(path, "mail/attachment/"):
		return h.consoleMailAttachment(c, path)
	case strings.HasPrefix(path, "mail/"):
		return h.consoleMail(c, path)
	case strings.HasPrefix(path, "growth"):
		return h.consoleGrowthRoute(c, path)
	case path == "stream":
		return h.consoleStream(c)
	case path == "messages" || strings.HasPrefix(path, "messages/") || path == "conversations" || strings.HasPrefix(path, "chat"):
		return h.consoleChat(c, path)
	case path == "bots" || strings.HasPrefix(path, "bots/") || strings.HasPrefix(path, "settings/") || strings.HasPrefix(path, "onboarding") || path == "persona-rules":
		return h.consoleSettings(c, path)
	case path == "characters/import-png" || path == "characters/owner/export-png":
		return h.consolePNG(c, path)
	case path == "characters" || strings.HasPrefix(path, "characters/") || strings.HasPrefix(path, "world-entries"):
		return h.consoleContent(c, path)
	case strings.HasPrefix(path, "photos") || strings.HasPrefix(path, "scheduled-messages"):
		return h.consoleMediaSchedule(c, path)
	case strings.HasPrefix(path, "diaries") || strings.HasPrefix(path, "contacts") || strings.HasPrefix(path, "memor") || strings.HasPrefix(path, "relations"):
		return h.consoleData(c, path)
	}
	// Unsupported operations must fail; returning an empty object here makes the
	// legacy client interpret SMTP sends, installs and account actions as success.
	return consoleError(http.StatusNotImplemented)
}
