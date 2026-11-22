package app

import (
	"os"
	"strings"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func (h *Handler) channelBindOwner(c echo.Context) error {
	if !secureEqual(c.Request().Header.Get("X-Littly-Bridge-Token"), os.Getenv("LITTLY_BRIDGE_TOKEN")) {
		return c.JSON(403, map[string]string{"error": "bridge_identity_required"})
	}
	var input struct {
		Channel            string `json:"channel"`
		OwnerExternalID    string `json:"owner_external_id"`
		PreviousExternalID string `json:"previous_external_id"`
	}
	if err := c.Bind(&input); err != nil {
		return jsonErr(c, 400, "bad owner binding", err)
	}
	if input.Channel != "wechat" {
		return c.JSON(400, map[string]string{"error": "unsupported_binding_channel"})
	}
	err := h.svc.st.Mutate(func(st *store.State) error {
		if st.Meta == nil {
			st.Meta = map[string]any{}
		}
		current, _ := st.Meta["wechat_owner_external_id"].(string)
		if input.OwnerExternalID == "" {
			if input.PreviousExternalID != "" && current != input.PreviousExternalID {
				return nil
			}
			delete(st.Meta, "wechat_owner_external_id")
		} else {
			st.Meta["wechat_owner_external_id"] = strings.TrimSpace(input.OwnerExternalID)
		}
		return nil
	})
	if err != nil {
		return jsonErr(c, 500, "persist owner binding", err)
	}
	return c.JSON(200, map[string]bool{"ok": true})
}
