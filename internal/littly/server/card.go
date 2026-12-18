package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"image/png"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/qr"

	"github.com/tom6814/littly/internal/littly/persona"
)

const maxCardAvatarBytes = 2 << 20

type cardContact = persona.CardContactMethod

type cardResponse struct {
	Name        string        `json:"name"`
	Nickname    string        `json:"nickname,omitempty"`
	AvatarURL   string        `json:"avatar_url,omitempty"`
	Contacts    []cardContact `json:"contacts"`
	UpdatedAt   time.Time     `json:"updated_at,omitempty"`
	Initialized bool          `json:"initialized"`
}

type cardSettingsRequest struct {
	Contacts []persona.CardContactMethod `json:"contacts"`
}

func (a *API) cardProfile(ctx context.Context) (persona.CardProfile, error) {
	profile, found, err := a.runtime.Persona.CardProfile(ctx, a.runtime.InstanceID)
	if err != nil {
		return persona.CardProfile{}, err
	}
	if !found {
		profile = persona.DefaultCardProfile(a.runtime.InstanceID, a.runtime.Clock.Now())
	}
	return profile, nil
}

func (a *API) cardResponse(ctxReq *http.Request, includeHidden bool) (cardResponse, error) {
	profile, err := a.cardProfile(ctxReq.Context())
	if err != nil {
		return cardResponse{}, err
	}
	identity, err := identityProfileForResponse(a.runtime, a.runtime.InstanceID)
	if err != nil {
		return cardResponse{}, err
	}
	contacts := make([]persona.CardContactMethod, 0, len(profile.Contacts))
	for _, contact := range profile.Contacts {
		if includeHidden || contact.Visible {
			contacts = append(contacts, contact)
		}
	}
	initialized := false
	if a.setup != nil {
		initialized = a.setup.Status().Initialized
	}
	resp := cardResponse{
		Name: identity.Name, Nickname: identity.Nickname, Contacts: contacts, UpdatedAt: profile.UpdatedAt, Initialized: initialized,
	}
	if profile.AvatarContentType != "" {
		resp.AvatarURL = fmt.Sprintf("/v3/card/avatar?v=%d", profile.UpdatedAt.Unix())
	}
	return resp, nil
}

func (a *API) handleCardPublic(w http.ResponseWriter, r *http.Request) {
	resp, err := a.cardResponse(r, false)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *API) handleCardSettings(w http.ResponseWriter, r *http.Request) {
	resp, err := a.cardResponse(r, true)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (a *API) handleCardSettingsPut(w http.ResponseWriter, r *http.Request) {
	var req cardSettingsRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 128*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid card settings json"})
		return
	}
	profile, err := a.cardProfile(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	createdAt := profile.CreatedAt
	profile = persona.NormalizeCardProfile(persona.CardProfile{
		InstanceID: a.runtime.InstanceID, AvatarContentType: profile.AvatarContentType,
		Contacts: req.Contacts, CreatedAt: createdAt,
	}, a.runtime.InstanceID, a.runtime.Clock.Now())
	if err := persona.ValidateCardProfile(profile); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := a.runtime.Persona.PutCardProfile(r.Context(), profile); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	a.handleCardSettings(w, r)
}

func cardAvatarPath(dataDir string) string {
	return filepath.Join(dataDir, "card-avatar")
}

func supportedAvatarType(contentType string) bool {
	switch strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0])) {
	case "image/png", "image/jpeg", "image/webp":
		return true
	default:
		return false
	}
}

func validAvatarBytes(contentType string, body []byte) bool {
	switch contentType {
	case "image/png":
		return len(body) > 8 && bytes.Equal(body[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	case "image/jpeg":
		return len(body) > 3 && body[0] == 0xff && body[1] == 0xd8 && body[2] == 0xff
	case "image/webp":
		return len(body) > 12 && string(body[:4]) == "RIFF" && string(body[8:12]) == "WEBP"
	default:
		return false
	}
}

func (a *API) handleCardAvatarPost(w http.ResponseWriter, r *http.Request) {
	contentType := strings.ToLower(strings.TrimSpace(strings.Split(r.Header.Get("content-type"), ";")[0]))
	if !supportedAvatarType(contentType) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "avatar must be png, jpeg or webp"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxCardAvatarBytes+1))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "read avatar failed"})
		return
	}
	if len(body) == 0 || len(body) > maxCardAvatarBytes {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "avatar must be smaller than 2 MiB"})
		return
	}
	if !validAvatarBytes(contentType, body) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "avatar bytes do not match content type"})
		return
	}
	path := cardAvatarPath(a.runtime.DataDir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, body, 0o600); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	profile, err := a.cardProfile(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	profile = persona.NormalizeCardProfile(persona.CardProfile{
		InstanceID: a.runtime.InstanceID, AvatarContentType: contentType,
		Contacts: profile.Contacts, CreatedAt: profile.CreatedAt,
	}, a.runtime.InstanceID, a.runtime.Clock.Now())
	if err := a.runtime.Persona.PutCardProfile(r.Context(), profile); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	a.handleCardSettings(w, r)
}

func (a *API) handleCardAvatarDelete(w http.ResponseWriter, r *http.Request) {
	profile, err := a.cardProfile(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	_ = os.Remove(cardAvatarPath(a.runtime.DataDir))
	profile = persona.NormalizeCardProfile(persona.CardProfile{
		InstanceID: a.runtime.InstanceID, Contacts: profile.Contacts, CreatedAt: profile.CreatedAt,
	}, a.runtime.InstanceID, a.runtime.Clock.Now())
	if err := a.runtime.Persona.PutCardProfile(r.Context(), profile); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	a.handleCardSettings(w, r)
}

func (a *API) handleCardAvatar(w http.ResponseWriter, r *http.Request) {
	profile, err := a.cardProfile(r.Context())
	if err != nil || profile.AvatarContentType == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "avatar not found"})
		return
	}
	body, err := os.ReadFile(cardAvatarPath(a.runtime.DataDir))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "avatar not found"})
		return
	}
	w.Header().Set("content-type", profile.AvatarContentType)
	w.Header().Set("cache-control", "public, max-age=300")
	w.Header().Set("x-content-type-options", "nosniff")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (a *API) handleCardQR(w http.ResponseWriter, r *http.Request) {
	profile, err := a.cardProfile(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	for _, contact := range profile.Contacts {
		if contact.ID != id || !contact.Visible || contact.QRText == "" {
			continue
		}
		code, err := qr.Encode(contact.QRText, qr.M, qr.Auto)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		code, err = barcode.Scale(code, 256, 256)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		w.Header().Set("content-type", "image/png")
		w.Header().Set("cache-control", "public, max-age=300")
		w.Header().Set("x-content-type-options", "nosniff")
		w.WriteHeader(http.StatusOK)
		_ = png.Encode(w, code)
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]string{"error": "qr code not found"})
}
