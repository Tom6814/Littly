package app

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func (h *Handler) contactsRoute(c echo.Context) error {
	path := "contacts"
	if id := c.Param("id"); id != "" {
		path += "/" + id
	}
	return h.contactsHTTP(c, path, false)
}
func (h *Handler) contactsHTTP(c echo.Context, path string, compat bool) error {
	respond := func(value any) error {
		if compat {
			return consoleOK(c, value)
		}
		return c.JSON(200, value)
	}
	method := c.Request().Method
	if path == "contacts" && method == http.MethodGet {
		out := []any{}
		for _, p := range h.svc.st.Snapshot().People {
			out = append(out, consoleContact(p))
		}
		return respond(map[string]any{"contacts": out})
	}
	if !strings.HasPrefix(path, "contacts/") {
		return echo.ErrMethodNotAllowed
	}
	id := strings.TrimPrefix(path, "contacts/")
	if method == http.MethodGet {
		p, ok := h.svc.st.GetPerson(id)
		if !ok {
			return echo.ErrNotFound
		}
		return respond(map[string]any{"contact": consoleContact(p)})
	}
	if method != http.MethodPatch {
		return echo.ErrMethodNotAllowed
	}
	var body struct {
		Name     *string         `json:"name"`
		Brief    *string         `json:"brief"`
		Profile  json.RawMessage `json:"profile"`
		Blocked  *bool           `json:"blocked"`
		IsOwner  *bool           `json:"isOwner"`
		Timezone *string         `json:"timezone"`
	}
	if err := consoleBody(c, &body); err != nil {
		return err
	}
	if body.Timezone != nil {
		zone := strings.TrimSpace(*body.Timezone)
		if zone != "" {
			if _, err := time.LoadLocation(zone); err != nil {
				return echo.NewHTTPError(400, "unknown contact timezone")
			}
		}
		body.Timezone = &zone
	}
	var out store.Person
	// Validate and apply to the current row in one mutation. In particular a
	// timezone edit must neither commit ahead of a rejected block nor overwrite
	// name/notes with the stale snapshot returned by a separate timezone setter.
	err := h.svc.st.Mutate(func(st *store.State) error {
		for i := range st.People {
			p := &st.People[i]
			if p.ID != id {
				continue
			}
			owner := p.ID == OwnerID || p.Relationship == "owner"
			if body.IsOwner != nil && *body.IsOwner != owner {
				return echo.NewHTTPError(400, "contact identity cannot be promoted or reassigned")
			}
			if owner && body.Blocked != nil && *body.Blocked {
				return echo.NewHTTPError(400, "owner cannot be blocked")
			}
			if body.Name != nil {
				p.DisplayName = *body.Name
			}
			if body.Brief != nil {
				p.Brief = *body.Brief
			}
			if len(body.Profile) > 0 {
				p.Notes = string(body.Profile)
			}
			if body.Timezone != nil {
				p.TimezoneExplicit = *body.Timezone != ""
				if p.TimezoneExplicit {
					p.Timezone = *body.Timezone
				}
			}
			if body.Blocked != nil {
				if *body.Blocked {
					p.Tier = TierBlocked
				} else if p.Tier == TierBlocked {
					p.Tier = TierAcquaintance
				}
			}
			p.UpdatedAt = h.svc.Now()
			out = *p
			if st.Person != nil && st.Person.ID == id {
				*st.Person = out
			}
			return nil
		}
		return echo.ErrNotFound
	})
	if err != nil {
		return err
	}
	if out.CardPath != "" {
		if _, err := h.svc.vault.WritePersonCard(out, h.svc.recentNotes(out.ID)); err != nil {
			return consoleInternal(err)
		}
	}
	if err := h.svc.rebuildAcquaintances(); err != nil {
		return consoleInternal(err)
	}
	return respond(map[string]any{"contact": consoleContact(out)})
}
