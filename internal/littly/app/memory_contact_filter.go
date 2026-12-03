package app

import (
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

// Contact filters narrow an already authorized view. Accept the old sender
// parameter and the page's contactId, but never silently pick one if they differ.
func memoryContactFilter(c echo.Context) (string, error) {
	if bot := strings.TrimSpace(c.QueryParam("botId")); bot != "" && bot != OwnerID {
		return "", consoleError(403)
	}
	sender := strings.TrimSpace(c.QueryParam("sender"))
	contact := strings.TrimSpace(c.QueryParam("contactId"))
	if sender != "" && contact != "" && sender != contact {
		return "", echo.NewHTTPError(400, "conflicting contact filters")
	}
	if contact != "" {
		return contact, nil
	}
	return sender, nil
}
func memoryMatchesContact(m store.Memory, id string) bool {
	return id == "" || m.VisibilityPeopleID == id || consoleIncludes(m.PeopleIDs, id)
}

// memoryVisibleInHistory applies the original audience ACL without requiring
// an archived row to remain active. A tombstone is non-active by design.
func memoryVisibleInHistory(m store.Memory, viewer string) bool {
	m.Status = "active"
	return memoryVisible(m, viewer)
}
