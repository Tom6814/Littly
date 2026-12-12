package server

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/felinics/memoh/internal/littly/brain"
	"github.com/felinics/memoh/internal/littly/life"
)

// API is the narrow local HTTP surface for the v3 runtime. It is intentionally
// small: chat, current state, and explicit background-job triggers. It is not
// a general administration backend.
type API struct {
	runtime    *Runtime
	model      brain.ChatModel
	ownerToken string
}

func NewAPI(runtime *Runtime, model brain.ChatModel, ownerToken string) *API {
	return &API{runtime: runtime, model: model, ownerToken: ownerToken}
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v3/chat", a.withAuth(a.handleChat))
	mux.HandleFunc("GET /v3/now", a.withAuth(a.handleNow))
	mux.HandleFunc("POST /v3/life/tick", a.withAuth(a.handleLifeTick))
	mux.HandleFunc("POST /v3/dream", a.withAuth(a.handleDream))
	mux.HandleFunc("POST /v3/growth", a.withAuth(a.handleGrowth))
	mux.HandleFunc("POST /v3/growth/apply", a.withAuth(a.handleApplyGrowth))
	return mux
}

func (a *API) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.ownerToken != "" && r.Header.Get("Authorization") != "Bearer "+a.ownerToken {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

type chatAPIRequest struct {
	RequestKey        string   `json:"request_key"`
	ConversationID    string   `json:"conversation_id"`
	ConversationType  string   `json:"conversation_type"`
	Channel           string   `json:"channel"`
	ActorID           string   `json:"actor_id"`
	PeerID            string   `json:"peer_id"`
	ParticipantIDs    []string `json:"participant_ids"`
	AudienceScope     string   `json:"audience_scope"`
	AudiencePeopleIDs []string `json:"audience_people_ids"`
	Content           string   `json:"content"`
}

func (a *API) handleChat(w http.ResponseWriter, r *http.Request) {
	var input chatAPIRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(input.RequestKey) == "" {
		writeError(w, http.StatusBadRequest, "request_key is required")
		return
	}
	result, err := a.runtime.HandleMessage(r.Context(), brain.IncomingMessage{
		RequestKey: input.RequestKey, ConversationID: input.ConversationID, ConversationType: input.ConversationType,
		Channel: input.Channel, ActorID: input.ActorID, PeerID: input.PeerID,
		ParticipantIDs: input.ParticipantIDs, AudienceScope: input.AudienceScope,
		AudiencePeopleIDs: input.AudiencePeopleIDs, Content: input.Content,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) handleNow(w http.ResponseWriter, r *http.Request) {
	state, err := a.runtime.Now.Current(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func (a *API) handleLifeTick(w http.ResponseWriter, r *http.Request) {
	result, err := a.runtime.TickLife(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) handleDream(w http.ResponseWriter, r *http.Request) {
	result, err := a.runtime.DreamRunner(a.model).RunNext(r.Context(), life.DreamRequest{})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) handleGrowth(w http.ResponseWriter, r *http.Request) {
	result, err := a.runtime.GrowthRunner(a.model).Run(r.Context(), life.GrowthRequest{})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) handleApplyGrowth(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ProposalID string `json:"proposal_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || strings.TrimSpace(input.ProposalID) == "" {
		writeError(w, http.StatusBadRequest, "proposal_id is required")
		return
	}
	if err := a.runtime.ApplyGrowthProposal(r.Context(), input.ProposalID); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	state, err := a.runtime.Self.Current(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, state)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	if message == "" {
		message = http.StatusText(status)
	}
	writeJSON(w, status, map[string]any{"error": message, "status": status})
}
