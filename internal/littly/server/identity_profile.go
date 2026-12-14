package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/felinics/memoh/internal/littly/persona"
)

type identityProfileRequest struct {
	Name      string `json:"name"`
	Nickname  string `json:"nickname"`
	BirthDate string `json:"birth_date"`
}

func identityProfileForResponse(rt *Runtime, instanceID string) (persona.IdentityProfile, error) {
	profile, found, err := rt.Persona.IdentityProfile(context.Background(), instanceID)
	if err != nil {
		return persona.IdentityProfile{}, err
	}
	if !found {
		profile = persona.DefaultIdentityProfile(instanceID, rt.Clock.Now())
	}
	return profile, nil
}

func (a *API) handleIdentityProfileGet(w http.ResponseWriter, r *http.Request) {
	if a.runtime == nil || a.runtime.Persona == nil {
		writeError(w, http.StatusNotImplemented, "persona store not configured")
		return
	}
	profile, err := identityProfileForResponse(a.runtime, a.runtime.ConversationInstanceID())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, profile)
}

func (a *API) handleIdentityProfilePut(w http.ResponseWriter, r *http.Request) {
	if a.runtime == nil || a.runtime.Persona == nil {
		writeError(w, http.StatusNotImplemented, "persona store not configured")
		return
	}
	var req identityProfileRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	instanceID := a.runtime.ConversationInstanceID()
	now := a.runtime.Clock.Now()
	profile := persona.NormalizeIdentityProfile(persona.IdentityProfile{
		Name: strings.TrimSpace(req.Name), Nickname: strings.TrimSpace(req.Nickname), BirthDate: strings.TrimSpace(req.BirthDate),
	}, instanceID, now)
	if existing, found, err := a.runtime.Persona.IdentityProfile(r.Context(), instanceID); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	} else if found {
		profile.CreatedAt = existing.CreatedAt
	}
	if err := persona.ValidateIdentityProfile(profile); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := a.runtime.Persona.PutIdentityProfile(r.Context(), profile); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	a.runtime.SetIdentityProfile(profile)
	writeJSON(w, http.StatusOK, profile)
}
