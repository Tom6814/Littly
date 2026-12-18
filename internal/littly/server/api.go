package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/tom6814/littly/internal/littly/acp"
	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/gateway"
	"github.com/tom6814/littly/internal/littly/life"
	"github.com/tom6814/littly/internal/littly/memory"
	"github.com/tom6814/littly/internal/littly/persona"
	"github.com/tom6814/littly/internal/littly/social"
	"github.com/tom6814/littly/internal/littly/store"
)

// API is the narrow local HTTP surface for the v3 runtime. It is intentionally
// small: chat, current state, and explicit background-job triggers. It is not
// a general administration backend.
//
//go:embed index.html
var localIndexHTML string

type API struct {
	runtime             *Runtime
	model               brain.ChatModel
	growthModel         brain.ChatModel
	tokenMu             sync.RWMutex
	ownerToken          string
	ownerTokenStore     *OwnerTokenStore
	webhookSecret       string
	setup               *SetupManager
	channelPluginsPath  string
	channelSettingsMu   sync.Mutex
	syncChannelContacts func(ctx context.Context, configs []gateway.PluginConfig) error
}

func littlyUIDistDir() string {
	if dir := strings.TrimSpace(os.Getenv("LITTLY_UI_DIST")); dir != "" {
		return dir
	}
	// The common local product checkout layout keeps the built Vue interface in
	// littly-ui/dist. Auto-detecting it makes the v3 binary a real first-run
	// product entry without forcing a reverse proxy or dev server.
	if st, err := os.Stat(filepath.Join("littly-ui", "dist", "index.html")); err == nil && !st.IsDir() {
		return filepath.Join("littly-ui", "dist")
	}
	return ""
}

func spaFileHandler(root string) http.HandlerFunc {
	fileServer := http.FileServer(http.Dir(root))
	return func(w http.ResponseWriter, r *http.Request) {
		cleaned := path.Clean("/" + r.URL.Path)
		if cleaned != "/" {
			candidate := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(cleaned, "/")))
			if st, err := os.Stat(candidate); err == nil && !st.IsDir() {
				if strings.HasPrefix(cleaned, "/assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				} else {
					w.Header().Set("Cache-Control", "no-cache")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, filepath.Join(root, "index.html"))
	}
}

func NewAPI(runtime *Runtime, model brain.ChatModel, ownerToken string) *API {
	return &API{runtime: runtime, model: model, ownerToken: ownerToken}
}

// WithGrowthModel installs an optional observer model for long-horizon Growth.
// When absent, Growth deliberately falls back to the same core Brain.
func (a *API) WithGrowthModel(model brain.ChatModel) *API {
	a.growthModel = model
	return a
}

// WithWebhookSecret enables the generic signed inbound webhook surface. The
// secret never becomes an implicit identity proof: external actor ids still
// resolve only through verified channel bindings.
func (a *API) WithWebhookSecret(secret string) *API {
	a.webhookSecret = secret
	return a
}

func (a *API) WithSetupManager(mgr *SetupManager) *API {
	a.setup = mgr
	return a
}

func (a *API) WithOwnerTokenStore(store *OwnerTokenStore) *API {
	a.ownerTokenStore = store
	return a
}

func (a *API) ownerTokenValue() string {
	a.tokenMu.RLock()
	defer a.tokenMu.RUnlock()
	return a.ownerToken
}

func (a *API) setOwnerToken(token string) {
	a.tokenMu.Lock()
	a.ownerToken = strings.TrimSpace(token)
	a.tokenMu.Unlock()
}

func (a *API) Handler() http.Handler {
	mux := http.NewServeMux()
	if uiDir := littlyUIDistDir(); uiDir != "" {
		mux.HandleFunc("GET /", spaFileHandler(uiDir))
	} else {
		mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("content-type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(localIndexHTML))
		})
	}
	mux.HandleFunc("POST /v3/chat", a.withAuth(a.handleChat))
	mux.HandleFunc("POST /v3/webhook/inbound", a.handleInboundWebhook)
	mux.HandleFunc("POST /v3/gateway/inbound", a.handleGatewayInbound)
	mux.HandleFunc("GET /v3/gateway/plugins", a.withAuth(a.handleGatewayPlugins))
	mux.HandleFunc("GET /v3/gateway/plugins/settings", a.withAuth(a.handleChannelPluginSettingsGet))
	mux.HandleFunc("PUT /v3/gateway/plugins/settings", a.withAuth(a.handleChannelPluginSettingsPut))
	mux.HandleFunc("GET /v3/now", a.withAuth(a.handleNow))
	mux.HandleFunc("GET /v3/status", a.withAuth(a.handleStatus))
	mux.HandleFunc("GET /v3/setup/status", a.withAuth(a.handleSetupStatus))
	mux.HandleFunc("POST /v3/setup/config", a.withAuth(a.handleSetupConfig))
	mux.HandleFunc("POST /v3/setup/test", a.withAuth(a.handleSetupTest))
	mux.HandleFunc("POST /v3/setup/complete", a.withAuth(a.handleSetupComplete))
	mux.HandleFunc("POST /v3/setup/identity-seed/parse", a.withAuth(a.handleSetupIdentitySeedParse))
	mux.HandleFunc("POST /v3/setup/identity-seed/confirm", a.withAuth(a.handleSetupIdentitySeedConfirm))
	mux.HandleFunc("GET /v3/setup/identity-seed", a.withAuth(a.handleSetupIdentitySeedGet))
	mux.HandleFunc("GET /v3/setup/identity-profile", a.withAuth(a.handleIdentityProfileGet))
	mux.HandleFunc("PUT /v3/setup/identity-profile", a.withAuth(a.handleIdentityProfilePut))
	mux.HandleFunc("GET /v3/card", a.handleCardPublic)
	mux.HandleFunc("GET /v3/card/avatar", a.handleCardAvatar)
	mux.HandleFunc("GET /v3/card/qr/{id}", a.handleCardQR)
	mux.HandleFunc("GET /v3/card/settings", a.withAuth(a.handleCardSettings))
	mux.HandleFunc("PUT /v3/card/settings", a.withAuth(a.handleCardSettingsPut))
	mux.HandleFunc("POST /v3/card/avatar", a.withAuth(a.handleCardAvatarPost))
	mux.HandleFunc("DELETE /v3/card/avatar", a.withAuth(a.handleCardAvatarDelete))
	mux.HandleFunc("GET /v3/identity-profile", a.withAuth(a.handleIdentityProfileGet))
	mux.HandleFunc("PUT /v3/identity-profile", a.withAuth(a.handleIdentityProfilePut))
	mux.HandleFunc("POST /v3/people", a.withAuth(a.handlePutPerson))
	mux.HandleFunc("GET /v3/people", a.withAuth(a.handlePeople))
	mux.HandleFunc("GET /v3/people/{id}/accounts", a.withAuth(a.handlePersonAccounts))
	mux.HandleFunc("GET /v3/relationships", a.withAuth(a.handleRelationships))
	mux.HandleFunc("POST /v3/accounts/bind", a.withAuth(a.handleBindAccount))
	mux.HandleFunc("GET /v3/accounts/lookup", a.withAuth(a.handleLookupAccount))
	mux.HandleFunc("POST /v3/presence", a.withAuth(a.handlePutPresence))
	mux.HandleFunc("GET /v3/channel/poll", a.withAuth(a.handleChannelPoll))
	mux.HandleFunc("GET /v3/history", a.withAuth(a.handleHistory))
	mux.HandleFunc("GET /v3/events/{id}", a.withAuth(a.handleEventByID))
	mux.HandleFunc("POST /v3/events/revise", a.withAuth(a.handleReviseEvent))
	mux.HandleFunc("GET /v3/memories", a.withAuth(a.handleMemories))
	mux.HandleFunc("GET /v3/knowledge", a.withAuth(a.handleKnowledge))
	mux.HandleFunc("GET /v3/debug/trace", a.withAuth(a.handleDebugTrace))
	mux.HandleFunc("GET /v3/debug/traces", a.withTraceAuth(a.handleReasoningTraces))
	mux.HandleFunc("GET /v3/debug/reasoning", a.withTraceAuth(a.handleReasoningTrace))
	mux.HandleFunc("GET /v3/debug/reasoning/health", a.withTraceAuth(a.handleReasoningTraceHealth))
	mux.HandleFunc("POST /v3/debug/reasoning/delete", a.withTraceAuth(a.handleDeleteReasoningTrace))
	mux.HandleFunc("GET /v3/goals", a.withAuth(a.handleGoals))
	mux.HandleFunc("GET /v3/activities", a.withAuth(a.handleActivities))
	mux.HandleFunc("GET /v3/self", a.withAuth(a.handleSelf))
	mux.HandleFunc("GET /v3/self/history", a.withAuth(a.handleSelfHistory))
	mux.HandleFunc("POST /v3/self/rollback", a.withAuth(a.handleRollbackSelf))
	mux.HandleFunc("GET /v3/channels", a.withAuth(a.handleChannels))
	mux.HandleFunc("GET /v3/budget", a.withAuth(a.handleBudget))
	mux.HandleFunc("POST /v3/goals/status", a.withAuth(a.handleGoalStatus))
	mux.HandleFunc("POST /v3/workspace", a.withAuth(a.handlePutWorkspace))
	mux.HandleFunc("GET /v3/workspace", a.withAuth(a.handleWorkspaceItems))
	mux.HandleFunc("POST /v3/knowledge", a.withAuth(a.handlePutKnowledge))
	mux.HandleFunc("POST /v3/projections/rebuild", a.withAuth(a.handleRebuildProjections))
	mux.HandleFunc("GET /v3/acp/tasks", a.withAuth(a.handleACPTasks))
	mux.HandleFunc("GET /v3/acp/detail", a.withAuth(a.handleACPDetail))
	mux.HandleFunc("POST /v3/acp/tasks", a.withAuth(a.handleSubmitACP))
	mux.HandleFunc("POST /v3/acp/tasks/run", a.withAuth(a.handleRunACP))
	mux.HandleFunc("GET /v3/acp/artifact", a.withAuth(a.handleACPArtifact))
	mux.HandleFunc("POST /v3/acp/tasks/approve", a.withAuth(a.handleApproveACP))
	mux.HandleFunc("POST /v3/acp/tasks/step", a.withAuth(a.handleStepACP))
	mux.HandleFunc("POST /v3/life/tick", a.withAuth(a.handleLifeTick))
	mux.HandleFunc("POST /v3/dream", a.withAuth(a.handleDream))
	mux.HandleFunc("POST /v3/growth", a.withAuth(a.handleGrowth))
	mux.HandleFunc("GET /v3/growth/proposals", a.withAuth(a.handleGrowthProposals))
	mux.HandleFunc("POST /v3/breakglass", a.withAuth(a.handleBreakGlass))
	return mux
}

func (a *API) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if token := a.ownerTokenValue(); token != "" && r.Header.Get("Authorization") != "Bearer "+token {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next(w, r)
	}
}

// Reasoning traces are controlled diagnostic evidence, not ordinary local
// runtime state. Unlike the development convenience of an unauthenticated
// ownerless local API, they always require an explicitly configured token.
func (a *API) traceAccessAllowed(r *http.Request) bool {
	token := a.ownerTokenValue()
	return token != "" && r.Header.Get("Authorization") == "Bearer "+token
}

func (a *API) withTraceAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.traceAccessAllowed(r) {
			writeError(w, http.StatusUnauthorized, "reasoning trace requires owner token authorization")
			return
		}
		next(w, r)
	}
}

type chatAPIRequest = gateway.InboundEnvelope

func (a *API) handleChat(w http.ResponseWriter, r *http.Request) {
	var input chatAPIRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	a.handleChatInput(w, r, input)
}

func (a *API) handleChatInput(w http.ResponseWriter, r *http.Request, input chatAPIRequest) {
	if strings.TrimSpace(input.RequestKey) == "" {
		writeError(w, http.StatusBadRequest, "request_key is required")
		return
	}
	directConversationID := ""
	if input.ConversationType != "group" {
		directConversationID = input.ConversationID
	}
	input.ActorID = a.resolvePersonID(r, input.Channel, input.ActorID, directConversationID)
	input.PeerID = a.resolvePersonID(r, input.Channel, input.PeerID, directConversationID)
	for index, id := range input.ParticipantIDs {
		input.ParticipantIDs[index] = a.resolvePersonID(r, input.Channel, id, "")
	}
	for index, id := range input.AudiencePeopleIDs {
		input.AudiencePeopleIDs[index] = a.resolvePersonID(r, input.Channel, id, "")
	}
	result, err := a.runtime.HandleMessage(r.Context(), brain.IncomingMessage{
		RequestKey: input.RequestKey, ConversationID: input.ConversationID, ConversationType: input.ConversationType,
		Channel: input.Channel, ActorID: input.ActorID, PeerID: input.PeerID,
		ParticipantIDs: input.ParticipantIDs, AudienceScope: input.AudienceScope,
		AudiencePeopleIDs: input.AudiencePeopleIDs, Content: input.Content,
		OccurredAt: input.OccurredAt, TimePrecision: input.TimePrecision,
		ExternalID: input.ExternalID, ReplyTo: input.ReplyTo, Metadata: input.Metadata,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Provider-native reasoning and raw streaming chunks are controlled
	// observability evidence. Ordinary chat callers receive her final speech and
	// harness outcome, not a side channel around the authenticated trace API.
	result.Response.Message.ReasoningContent = ""
	result.Response.StreamEventsJSON = nil
	writeJSON(w, http.StatusOK, result)
}

// handleInboundWebhook is the generic platform edge. Adapters sign the exact
// body as hex HMAC-SHA256(secret, timestamp + "." + body), where timestamp is
// the x-littly-timestamp header. Freshness plus request_key make retries safe
// without trusting the external id as a verified person.
func (a *API) handleInboundWebhook(w http.ResponseWriter, r *http.Request) {
	if a.webhookSecret == "" {
		writeError(w, http.StatusForbidden, "inbound webhook is not configured")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	timestampText := strings.TrimSpace(r.Header.Get("x-littly-timestamp"))
	timestamp, err := parseWebhookTimestamp(timestampText)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "invalid webhook timestamp")
		return
	}
	now := a.runtime.Clock.Now()
	if timestamp.After(now.Add(5*time.Minute)) || timestamp.Before(now.Add(-5*time.Minute)) {
		writeError(w, http.StatusUnauthorized, "stale webhook timestamp")
		return
	}
	mac := hmac.New(sha256.New, []byte(a.webhookSecret))
	_, _ = mac.Write([]byte(timestampText + "." + string(raw)))
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(strings.TrimSpace(r.Header.Get("x-littly-signature")))) {
		writeError(w, http.StatusUnauthorized, "invalid webhook signature")
		return
	}
	var input chatAPIRequest
	if err := json.Unmarshal(raw, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	a.handleChatInput(w, r, input)
}

func (a *API) gatewayRouter() *gateway.Router {
	if router, ok := a.runtime.Channel.(*gateway.Router); ok {
		return router
	}
	return nil
}

// handleGatewayInbound is the per-connector signed edge. The connector name is
// resolved from the semantic channel in the canonical envelope, then the exact
// body is checked with that connector's own secret.
func (a *API) handleGatewayInbound(w http.ResponseWriter, r *http.Request) {
	router := a.gatewayRouter()
	if router == nil {
		writeError(w, http.StatusForbidden, "channel gateway is not configured")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid body")
		return
	}
	var input chatAPIRequest
	if err := json.Unmarshal(raw, &input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	plugin, found := router.PluginForChannel(input.Channel)
	if !found {
		writeError(w, http.StatusForbidden, "no enabled connector for channel")
		return
	}
	reject := func(status int, message string) {
		router.RecordInbound(input.Channel, false, fmt.Errorf("%s", message))
		writeError(w, status, message)
	}
	timestampText := strings.TrimSpace(r.Header.Get("x-littly-timestamp"))
	timestamp, err := parseWebhookTimestamp(timestampText)
	if err != nil {
		reject(http.StatusUnauthorized, "invalid webhook timestamp")
		return
	}
	now := a.runtime.Clock.Now()
	if timestamp.After(now.Add(5*time.Minute)) || timestamp.Before(now.Add(-5*time.Minute)) {
		reject(http.StatusUnauthorized, "stale webhook timestamp")
		return
	}
	if !gateway.ValidSignature(plugin.Secret, timestampText, raw, r.Header.Get("x-littly-signature")) {
		reject(http.StatusUnauthorized, "invalid webhook signature")
		return
	}
	recorder := &statusRecordingWriter{ResponseWriter: w, status: http.StatusOK}
	a.handleChatInput(recorder, r, input)
	if recorder.status >= 400 {
		router.RecordInbound(input.Channel, false, fmt.Errorf("gateway inbound status %d", recorder.status))
		return
	}
	router.RecordInbound(input.Channel, true, nil)
}

type statusRecordingWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusRecordingWriter) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}

func (a *API) handleGatewayPlugins(w http.ResponseWriter, r *http.Request) {
	router := a.gatewayRouter()
	items := []gateway.PluginHealth{}
	if router != nil {
		items = router.Health()
	}
	writeJSON(w, http.StatusOK, map[string]any{"plugins": items})
}

func firstNonNilChatModel(first, fallback brain.ChatModel) brain.ChatModel {
	if first != nil {
		return first
	}
	return fallback
}

func parseWebhookTimestamp(raw string) (time.Time, error) {
	if unixSeconds, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return time.Unix(unixSeconds, 0).UTC(), nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, err
	}
	return parsed.UTC(), nil
}

func (a *API) handlePeople(w http.ResponseWriter, r *http.Request) {
	people, err := a.runtime.Social.People(r.Context(), "littly", 100)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if people == nil {
		people = []social.Person{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"people": people})
}

func (a *API) handleRelationships(w http.ResponseWriter, r *http.Request) {
	personID := strings.TrimSpace(r.URL.Query().Get("person_id"))
	if personID == "" {
		writeError(w, http.StatusBadRequest, "person_id is required")
		return
	}
	items, err := a.runtime.Social.RelationshipAssessments(r.Context(), "littly", personID, 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []social.RelationshipAssessment{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"assessments": items})
}

type personAPIRequest struct {
	ID           string `json:"id"`
	DisplayName  string `json:"display_name"`
	Nickname     string `json:"nickname"`
	Timezone     string `json:"timezone"`
	Tier         string `json:"tier"`
	Relationship string `json:"relationship"`
	Important    bool   `json:"important"`
	Brief        string `json:"brief"`
}

func (a *API) handlePutPerson(w http.ResponseWriter, r *http.Request) {
	var input personAPIRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	now := a.runtime.Clock.Now()
	person := social.Person{
		ID: input.ID, InstanceID: "littly", DisplayName: input.DisplayName, Nickname: input.Nickname,
		Timezone: input.Timezone, Tier: input.Tier, Relationship: input.Relationship,
		Important: input.Important, Brief: input.Brief, CreatedAt: now, UpdatedAt: now,
	}
	if err := a.runtime.Social.PutPerson(r.Context(), person); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, person)
}

type bindAccountAPIRequest struct {
	PersonID       string `json:"person_id"`
	Channel        string `json:"channel"`
	ExternalID     string `json:"external_id"`
	ConversationID string `json:"conversation_id"`
	Verified       bool   `json:"verified"`
}

func (a *API) handleBindAccount(w http.ResponseWriter, r *http.Request) {
	var input bindAccountAPIRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	now := a.runtime.Clock.Now()
	account := social.ChannelAccount{
		ID: "acct_" + input.Channel + "_" + input.ExternalID, InstanceID: "littly", PersonID: input.PersonID,
		Channel: input.Channel, ExternalID: input.ExternalID, ConversationID: input.ConversationID,
		Verified: input.Verified, CreatedAt: now, UpdatedAt: now,
	}
	if err := a.runtime.Social.BindAccount(r.Context(), account); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, account)
}

func (a *API) handleLookupAccount(w http.ResponseWriter, r *http.Request) {
	channel := r.URL.Query().Get("channel")
	externalID := r.URL.Query().Get("external_id")
	account, found, err := a.runtime.Social.AccountByExternal(r.Context(), "littly", channel, externalID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeJSON(w, http.StatusOK, map[string]any{"found": false})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"found": true, "account": account})
}

func (a *API) handleGoals(w http.ResponseWriter, r *http.Request) {
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	if status == "" {
		status = persona.GoalOpen
	}
	goals, err := a.runtime.Persona.Goals(r.Context(), persona.GoalQuery{InstanceID: "littly", Status: status, Limit: 50})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if goals == nil {
		goals = []persona.Goal{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"goals": goals})
}

func (a *API) handleGoalStatus(w http.ResponseWriter, r *http.Request) {
	var input struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if input.Status != persona.GoalDone && input.Status != persona.GoalCancelled && input.Status != persona.GoalOpen {
		writeError(w, http.StatusBadRequest, "status must be open, done or cancelled")
		return
	}
	goal, found, err := a.runtime.Persona.Goal(r.Context(), input.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "goal not found")
		return
	}
	now := a.runtime.Clock.Now()
	goal.Status = input.Status
	goal.UpdatedAt = now
	if input.Status == persona.GoalOpen {
		goal.CompletedAt = time.Time{}
	} else {
		goal.CompletedAt = now
	}
	if err := a.runtime.Persona.PutGoal(r.Context(), goal); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, goal)
}

func (a *API) handleStatus(w http.ResponseWriter, r *http.Request) {
	latestSeq, seqErr := a.runtime.Events.LatestChangeSeq(r.Context())
	dreamCursor, dreamErr := life.LatestDreamCursor(r.Context(), a.runtime.Events)
	proposals, growthErr := a.runtime.Persona.GrowthProposals(r.Context(), "littly", 5)
	if seqErr != nil || dreamErr != nil || growthErr != nil {
		writeError(w, http.StatusInternalServerError, "status projection unavailable")
		return
	}
	pending := 0
	for _, proposal := range proposals {
		if proposal.Status == persona.GrowthShadow {
			pending++
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"instance_id": "littly", "activity": a.runtime.Activity.Current(),
		"background_tokens_today": a.runtime.Budget.Spent(), "background_token_limit": a.runtime.Budget.DailyLimit,
		"background_budget_pressure": a.runtime.Budget.Pressure(), "latest_change_seq": latestSeq,
		"dream_cursor": dreamCursor, "pending_growth_proposals": pending,
	})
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
	result, err := a.runtime.RunDream(r.Context(), a.model, life.DreamRequest{})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (a *API) handleGrowthProposals(w http.ResponseWriter, r *http.Request) {
	proposals, err := a.runtime.Persona.GrowthProposals(r.Context(), "littly", 20)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if proposals == nil {
		proposals = []persona.GrowthProposal{}
	}
	for i := range proposals {
		proposals[i].PrivateNotes = ""
	}
	writeJSON(w, http.StatusOK, map[string]any{"proposals": proposals})
}

func (a *API) handleGrowth(w http.ResponseWriter, r *http.Request) {
	result, err := a.runtime.RunGrowth(r.Context(), firstNonNilChatModel(a.growthModel, a.model), life.GrowthRequest{})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Triggering Growth through the owner console may reveal that a revision
	// happened, but it does not turn her private notes into owner-readable
	// material. The stored proposal remains complete for audit/replay; only the
	// API representation is masked, exactly like the proposals list.
	result.Proposal.PrivateNotes = ""
	writeJSON(w, http.StatusOK, result)
}

func (a *API) resolvePersonID(r *http.Request, channel, externalOrPersonID, conversationID string) string {
	if externalOrPersonID == "" || externalOrPersonID == "littly" {
		return externalOrPersonID
	}
	// Channel input is external evidence, not proof of personhood. Even when a
	// caller types an existing natural person id such as "owner", that string is
	// still just an unverified external identifier on this channel; only a
	// verified account binding may collapse it into the person.
	account, found, err := a.runtime.Social.AccountByExternal(r.Context(), "littly", channel, externalOrPersonID)
	if err == nil && found && account.Verified {
		return account.PersonID
	}
	// Unverified channel identities are stable strangers, never silent person
	// impersonation. Still, a stranger is a real somebody in her social world:
	// bootstrap a minimal Person and unverified account edge so later evidence
	// can accumulate. Verified rebinding remains the only path that collapses
	// this external id into another natural person.
	personID := stableAPIID("external", channel+"\x00"+externalOrPersonID)
	now := a.runtime.Clock.Now()
	if _, found, err := a.runtime.Social.Person(r.Context(), "littly", personID); err == nil && !found {
		_ = a.runtime.Social.PutPerson(r.Context(), social.Person{
			ID: personID, InstanceID: "littly", DisplayName: externalOrPersonID, Tier: social.TierStranger,
			CreatedAt: now, UpdatedAt: now,
		})
	}
	accountID := stableAPIID("account", channel+"\x00"+externalOrPersonID)
	if existing, found, err := a.runtime.Social.AccountByExternal(r.Context(), "littly", channel, externalOrPersonID); err == nil &&
		(!found || (conversationID != "" && existing.ConversationID != conversationID)) {
		_ = a.runtime.Social.BindAccount(r.Context(), social.ChannelAccount{
			ID: accountID, InstanceID: "littly", PersonID: personID, Channel: channel,
			ExternalID: externalOrPersonID, ConversationID: conversationID, Verified: false, CreatedAt: now, UpdatedAt: now,
		})
	}
	return personID

}

type acpTaskAPIRequest struct {
	Goal           string   `json:"goal"`
	Inputs         []string `json:"inputs"`
	OutputArtifact string   `json:"output_artifact"`
	Constraints    []string `json:"constraints"`
	DoneWhen       []string `json:"done_when"`
	BudgetTokens   int64    `json:"budget_tokens"`
	MaxSteps       int      `json:"max_steps"`
	Risk           string   `json:"risk"`
	Approved       bool     `json:"approved"`
	IdempotencyKey string   `json:"idempotency_key"`
}

func (a *API) handleACPTasks(w http.ResponseWriter, r *http.Request) {
	contracts, err := a.runtime.Events.WorkContracts(r.Context(), store.WorkQuery{Kind: "acp_task", Limit: 30})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if contracts == nil {
		contracts = []store.WorkContract{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": contracts})
}

func (a *API) handleRunACP(w http.ResponseWriter, r *http.Request) {
	var input struct {
		TaskID string `json:"task_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || strings.TrimSpace(input.TaskID) == "" {
		writeError(w, http.StatusBadRequest, "task_id is required")
		return
	}
	contract, result, err := a.runtime.RunACPPlannerStep(r.Context(), a.model, input.TaskID)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": contract, "result": result})
}

func (a *API) handleACPArtifact(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.URL.Query().Get("task_id"))
	if taskID == "" {
		writeError(w, http.StatusBadRequest, "task_id is required")
		return
	}
	contract, found, err := a.runtime.Events.WorkContract(r.Context(), taskID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found || strings.TrimSpace(contract.OutputArtifact) == "" {
		writeError(w, http.StatusNotFound, "artifact not found")
		return
	}
	path, err := acp.ResolveWorkspacePath(a.runtime.WorkspaceRoot, contract.OutputArtifact)
	if err != nil {
		writeError(w, http.StatusBadRequest, "artifact escapes workspace")
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		writeError(w, http.StatusNotFound, "artifact is not available yet")
		return
	}
	truncated := false
	if len(raw) > 64*1024 {
		raw = raw[:64*1024]
		truncated = true
	}
	writeJSON(w, http.StatusOK, map[string]any{"task_id": taskID, "artifact": contract.OutputArtifact, "content": string(raw), "truncated": truncated})
}

func (a *API) handleSubmitACP(w http.ResponseWriter, r *http.Request) {
	var input acpTaskAPIRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	task, err := a.runtime.ACP.Submit(r.Context(), acp.TaskRequest{
		InstanceID: "littly", Goal: input.Goal, Inputs: input.Inputs, OutputArtifact: input.OutputArtifact,
		Constraints: input.Constraints, DoneWhen: input.DoneWhen, BudgetTokens: input.BudgetTokens,
		MaxSteps: input.MaxSteps, Risk: acp.RiskTier(input.Risk), Approved: input.Approved, IdempotencyKey: input.IdempotencyKey,
		Origin: "human_suggestion",
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (a *API) handleApproveACP(w http.ResponseWriter, r *http.Request) {
	var input struct {
		TaskID string `json:"task_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	task, err := a.runtime.ACP.Approve(r.Context(), input.TaskID)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := a.runtime.ReleaseACPProjectGoal(r.Context(), task); err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, task)
}

func (a *API) handleStepACP(w http.ResponseWriter, r *http.Request) {
	var input struct {
		TaskID string            `json:"task_id"`
		Kind   string            `json:"kind"`
		Target string            `json:"target"`
		Params map[string]string `json:"parameters"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	task, result, err := a.runtime.ACP.Step(r.Context(), input.TaskID, acp.Action{Kind: input.Kind, Target: input.Target, Parameters: input.Params})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error(), "task": task, "step": result})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": task, "step": result})
}

func (a *API) handleWorkspaceItems(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, err := a.runtime.Persona.WorkspaceItems(r.Context(), persona.WorkspaceQuery{
		InstanceID: "littly", Kind: r.URL.Query().Get("kind"), Text: r.URL.Query().Get("q"), Limit: limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []persona.WorkspaceItem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

func (a *API) handleActivities(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	events, err := a.runtime.Events.CurrentEvents(r.Context(), store.EventQuery{
		PersonID: "littly", Kinds: []string{store.EventKindActivity}, Limit: limit, Ascending: false,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if events == nil {
		events = []store.SourceEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"activities": events})
}

func (a *API) handleSelf(w http.ResponseWriter, r *http.Request) {
	state, err := a.runtime.Self.Current(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	state.PrivateSelf = ""
	writeJSON(w, http.StatusOK, state)
}

func (a *API) handleSelfHistory(w http.ResponseWriter, r *http.Request) {
	revisions, err := a.runtime.SelfRevisions(r.Context(), 50)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]map[string]any, 0, len(revisions))
	for index, revision := range revisions {
		diff := ""
		if index+1 < len(revisions) {
			diff = persona.DiffSelfText(revisions[index+1].PublicAddendum, revision.PublicAddendum)
		}
		items = append(items, map[string]any{"revision": revision, "diff_from_previous": diff})
	}
	writeJSON(w, http.StatusOK, map[string]any{"revisions": items})
}

func (a *API) handleRollbackSelf(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Version int64 `json:"version"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || input.Version <= 0 {
		writeError(w, http.StatusBadRequest, "valid version is required")
		return
	}
	state, err := a.runtime.RollbackSelf(r.Context(), input.Version)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"self": state})
}

func (a *API) handleACPDetail(w http.ResponseWriter, r *http.Request) {
	taskID := strings.TrimSpace(r.URL.Query().Get("task_id"))
	if taskID == "" {
		writeError(w, http.StatusBadRequest, "task_id is required")
		return
	}
	contract, found, err := a.runtime.Events.WorkContract(r.Context(), taskID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "acp task not found")
		return
	}
	receipts, err := a.runtime.Events.WorkReceipts(r.Context(), taskID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	activities, err := a.runtime.Events.CurrentEvents(r.Context(), store.EventQuery{
		PersonID: "littly", Kinds: []string{store.EventKindActivity}, Limit: 200, Ascending: true,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	related := []store.SourceEvent{}
	for _, event := range activities {
		if event.Payload["work_unit"] == taskID {
			related = append(related, event)
		}
	}
	if receipts == nil {
		receipts = []store.ChangeReceipt{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"task": contract, "receipts": receipts, "activities": related})
}

func (a *API) handleChannels(w http.ResponseWriter, r *http.Request) {
	channel := strings.TrimSpace(r.URL.Query().Get("channel"))
	writeJSON(w, http.StatusOK, brain.CapabilitiesFor(a.runtime.Channel, channel))
}

func (a *API) handleBudget(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"background_tokens_today":       a.runtime.Budget.Spent(),
		"daily_limit":                   a.runtime.Budget.DailyLimit,
		"pressure":                      a.runtime.Budget.Pressure(),
		"proactive_interruptions_today": a.runtime.Attention.Count(),
	})
}

type knowledgeAPIRequest struct {
	ID                     string   `json:"id"`
	Title                  string   `json:"title"`
	Text                   string   `json:"text"`
	Origin                 string   `json:"origin"`
	DocumentID             string   `json:"document_id"`
	Span                   string   `json:"span"`
	AudienceScope          string   `json:"audience_scope"`
	AudiencePeopleIDs      []string `json:"audience_people_ids"`
	AudienceConversationID string   `json:"audience_conversation_id"`
}

func (a *API) handlePutKnowledge(w http.ResponseWriter, r *http.Request) {
	var input knowledgeAPIRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	now := a.runtime.Clock.Now()
	if input.ID == "" {
		input.ID = stableAPIID("knowledge", input.DocumentID+"\x00"+input.Span+"\x00"+input.Text)
	}
	record := memory.KnowledgeRecord{
		ID: input.ID, InstanceID: "littly", Title: input.Title, Text: input.Text, Origin: input.Origin,
		DocumentID: input.DocumentID, Span: input.Span, AudienceScope: input.AudienceScope,
		AudiencePeopleIDs: input.AudiencePeopleIDs, AudienceConversationID: input.AudienceConversationID,
		CreatedAt: now, UpdatedAt: now,
	}
	if record.AudienceScope == "" {
		record.AudienceScope = store.AudienceAgentPrivate
	}
	if _, err := a.runtime.Events.AppendEvents(r.Context(), memory.KnowledgeIngestEvent(record, now)); err != nil {
		writeError(w, http.StatusInternalServerError, "knowledge ingest archive write failed")
		return
	}
	if err := a.runtime.Projections.PutKnowledge(r.Context(), record); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, record)
}

func (a *API) handleRebuildProjections(w http.ResponseWriter, r *http.Request) {
	stats, err := memory.RebuildProjections(r.Context(), a.runtime.Events, a.runtime.Projections, "littly")
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, stats)
}

type breakGlassAPIRequest struct {
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
	Limit  int       `json:"limit"`
}

// handleBreakGlass is deliberately not a convenience browsing endpoint. It
// requires owner-token configuration, records the privileged access before
// disclosure, and returns only a bounded window of inner material.
func (a *API) handleBreakGlass(w http.ResponseWriter, r *http.Request) {
	if a.ownerTokenValue() == "" {
		writeError(w, http.StatusForbidden, "break-glass requires an owner token")
		return
	}
	var input breakGlassAPIRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(input.Reason) == "" {
		writeError(w, http.StatusBadRequest, "break-glass reason is required")
		return
	}
	limit := input.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}
	now := a.runtime.Clock.Now()
	audit := store.SourceEvent{
		ID: stableAPIID("audit", input.Reason+"\x00"+now.UTC().Format(time.RFC3339Nano)), PersonID: "littly",
		ConversationID: "internal", ConversationType: "internal", ActorID: "owner", AudienceScope: store.AudienceAgentPrivate,
		Role: "system", Kind: store.EventKindAudit, Content: "owner 使用 break-glass 查看内心材料",
		Payload:    map[string]any{"reason": strings.TrimSpace(input.Reason), "limit": limit},
		OccurredAt: now, RecordedAt: now,
	}
	if _, err := a.runtime.Events.AppendEvents(r.Context(), audit); err != nil {
		writeError(w, http.StatusInternalServerError, "audit write failed; disclosure refused")
		return
	}
	items, err := a.runtime.Events.CurrentEvents(r.Context(), store.EventQuery{
		PersonID: "littly", Kinds: []string{store.EventKindDiary, store.EventKindWhisper}, Since: input.Since,
		Limit: limit, IncludeInactive: true,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if items == nil {
		items = []store.SourceEvent{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit_event_id": audit.ID, "items": items})
}

func stableAPIID(prefix, key string) string {
	sum := sha256.Sum256([]byte(key))
	return fmt.Sprintf("%s_%x", prefix, sum[:12])
}

type revisionAPIRequest struct {
	EventID string         `json:"event_id"`
	Kind    string         `json:"kind"`
	Content string         `json:"content"`
	Payload map[string]any `json:"payload"`
	Reason  string         `json:"reason"`
}

func (a *API) handleReviseEvent(w http.ResponseWriter, r *http.Request) {
	var input revisionAPIRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	revision, stale, err := a.runtime.ReviseEvent(r.Context(), RevisionInput{
		EventID: input.EventID, Kind: input.Kind, Content: input.Content, Payload: input.Payload, Reason: input.Reason,
	})
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revision": revision, "stale_memories": stale})
}

func (a *API) handleDebugTrace(w http.ResponseWriter, r *http.Request) {
	correlationID := strings.TrimSpace(r.URL.Query().Get("correlation_id"))
	if correlationID == "" {
		writeError(w, http.StatusBadRequest, "correlation_id is required")
		return
	}
	events, err := a.runtime.Events.CurrentEvents(r.Context(), store.EventQuery{PersonID: "littly", Limit: 500, IncludeInactive: true, Ascending: true})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	matchedEvents := []store.SourceEvent{}
	for _, event := range events {
		if event.CorrelationID == correlationID {
			matchedEvents = append(matchedEvents, event)
		}
	}
	turns, err := a.runtime.Events.Turns(r.Context(), store.TurnQuery{PersonID: "littly", Limit: 500, Ascending: true})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	matchedTurns := []store.ConversationTurn{}
	for _, turn := range turns {
		if turn.CorrelationID == correlationID {
			matchedTurns = append(matchedTurns, turn)
		}
	}
	contracts, err := a.runtime.Events.WorkContracts(r.Context(), store.WorkQuery{Limit: 500})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	matchedContracts := []store.WorkContract{}
	receipts := []store.ChangeReceipt{}
	for _, contract := range contracts {
		if contract.CorrelationID != correlationID {
			continue
		}
		matchedContracts = append(matchedContracts, contract)
		items, err := a.runtime.Events.WorkReceipts(r.Context(), contract.ID)
		if err == nil {
			receipts = append(receipts, items...)
		}
	}
	response := map[string]any{
		"correlation_id": correlationID, "events": matchedEvents, "turns": matchedTurns,
		"work_contracts": matchedContracts, "receipts": receipts,
	}
	if a.runtime.TraceStore != nil {
		if a.traceAccessAllowed(r) {
			if replay, traceErr := a.runtime.TraceStore.Trace(r.Context(), correlationID); traceErr == nil {
				response["reasoning_trace"] = replay
			}
		}
	}
	writeJSON(w, http.StatusOK, response)
}

func (a *API) ownerViewer(r *http.Request, conversationID string) memory.Viewer {
	viewer := memory.Viewer{PeopleID: "owner", ConversationID: conversationID}
	if accounts, err := a.runtime.Social.AccountsForPerson(r.Context(), "littly", "owner"); err == nil {
		for _, account := range accounts {
			if account.Verified {
				viewer.AliasIDs = append(viewer.AliasIDs, stableAPIID("external", account.Channel+"\x00"+account.ExternalID))
			}
		}
	}
	return viewer
}

func (a *API) handlePersonAccounts(w http.ResponseWriter, r *http.Request) {
	personID := strings.TrimSpace(r.PathValue("id"))
	if personID == "" {
		writeError(w, http.StatusBadRequest, "person id is required")
		return
	}
	accounts, err := a.runtime.Social.AccountsForPerson(r.Context(), "littly", personID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if accounts == nil {
		accounts = []social.ChannelAccount{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": accounts})
}

func (a *API) handleMemories(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 200 {
		limit = 200
	}
	viewer := a.ownerViewer(r, strings.TrimSpace(r.URL.Query().Get("conversation_id")))
	records, err := a.runtime.Projections.QueryMemories(r.Context(), memory.MemoryQuery{
		InstanceID: "littly",
		Viewer:     viewer,
		Text:       strings.TrimSpace(r.URL.Query().Get("q")),
		Limit:      limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]map[string]any, 0, len(records))
	for _, rec := range records {
		if !memory.AudienceVisible(store.SourceEvent{
			AudienceScope:     rec.AudienceScope,
			AudiencePeopleIDs: rec.AudiencePeopleIDs,
			ConversationID:    rec.AudienceConversationID,
		}, viewer) {
			continue
		}
		var occurredFrom, occurredTo time.Time
		for _, eventID := range rec.SourceEventIDs {
			ev, found, evErr := a.runtime.Events.CurrentEvent(r.Context(), eventID)
			if evErr != nil || !found || ev.OccurredAt.IsZero() {
				continue
			}
			if occurredFrom.IsZero() || ev.OccurredAt.Before(occurredFrom) {
				occurredFrom = ev.OccurredAt
			}
			if occurredTo.IsZero() || ev.OccurredAt.After(occurredTo) {
				occurredTo = ev.OccurredAt
			}
		}
		item := map[string]any{
			"id":                       rec.ID,
			"text":                     rec.Text,
			"kind":                     rec.Kind,
			"audience_scope":           rec.AudienceScope,
			"audience_people_ids":      rec.AudiencePeopleIDs,
			"audience_conversation_id": rec.AudienceConversationID,
			"source_event_ids":         rec.SourceEventIDs,
			"confidence":               rec.Confidence,
			"uncertain":                rec.Uncertain,
			"lifecycle":                rec.Lifecycle,
			"pinned":                   rec.Pinned,
			"recall_count":             rec.RecallCount,
			"recall_score":             rec.RecallScore,
			"created_at":               rec.CreatedAt,
			"updated_at":               rec.UpdatedAt,
			"last_recalled_at":         rec.LastRecalledAt,
		}
		if !occurredFrom.IsZero() {
			item["source_occurred_from"] = occurredFrom
			item["source_occurred_to"] = occurredTo
		}
		items = append(items, item)
		if len(items) >= limit {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"memories": items})
}

func (a *API) handleKnowledge(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	if limit > 200 {
		limit = 200
	}
	viewer := a.ownerViewer(r, strings.TrimSpace(r.URL.Query().Get("conversation_id")))
	records, err := a.runtime.Projections.QueryKnowledge(r.Context(), memory.KnowledgeQuery{
		InstanceID: "littly",
		Viewer:     viewer,
		Text:       strings.TrimSpace(r.URL.Query().Get("q")),
		Limit:      limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	items := make([]memory.KnowledgeRecord, 0, len(records))
	for _, rec := range records {
		if !memory.AudienceVisible(store.SourceEvent{
			AudienceScope:     rec.AudienceScope,
			AudiencePeopleIDs: rec.AudiencePeopleIDs,
		}, viewer) {
			continue
		}
		items = append(items, rec)
		if len(items) >= limit {
			break
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"knowledge": items})
}

func (a *API) handleEventByID(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "event id is required")
		return
	}
	event, found, err := a.runtime.Events.CurrentEvent(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "event not found")
		return
	}
	viewer := a.ownerViewer(r, event.ConversationID)
	if !memory.AudienceVisible(event, viewer) {
		writeError(w, http.StatusForbidden, "event is outside current audience scope")
		return
	}
	revisions, _ := a.runtime.Events.Revisions(r.Context(), id)
	if revisions == nil {
		revisions = []store.EventRevision{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"event": event, "revisions": revisions})
}

func (a *API) handleReasoningTraces(w http.ResponseWriter, r *http.Request) {
	if a.runtime.TraceStore == nil {
		writeError(w, http.StatusNotFound, "reasoning trace store unavailable")
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 {
			limit = parsed
		}
	}
	traces, err := a.runtime.TraceStore.RecentTraces(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"traces": traces})
}

func (a *API) handleReasoningTrace(w http.ResponseWriter, r *http.Request) {
	correlationID := strings.TrimSpace(r.URL.Query().Get("correlation_id"))
	if correlationID == "" {
		writeError(w, http.StatusBadRequest, "correlation_id is required")
		return
	}
	if a.runtime.TraceStore == nil {
		writeError(w, http.StatusNotFound, "reasoning trace store unavailable")
		return
	}
	replay, err := a.runtime.TraceStore.Trace(r.Context(), correlationID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, replay)
}

type deleteReasoningTraceRequest struct {
	CorrelationID string    `json:"correlation_id"`
	Before        time.Time `json:"before"`
}

func (a *API) handleReasoningTraceHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.runtime.TraceHealthSnapshot(r.Context()))
}

func (a *API) handleDeleteReasoningTrace(w http.ResponseWriter, r *http.Request) {
	if a.runtime.TraceStore == nil {
		writeError(w, http.StatusNotFound, "reasoning trace store unavailable")
		return
	}
	var input deleteReasoningTraceRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	var calls, executions int64
	var err error
	switch {
	case strings.TrimSpace(input.CorrelationID) != "":
		calls, executions, err = a.runtime.TraceStore.DeleteCorrelation(r.Context(), strings.TrimSpace(input.CorrelationID))
	case !input.Before.IsZero():
		calls, executions, err = a.runtime.TraceStore.DeleteBefore(r.Context(), input.Before)
	default:
		writeError(w, http.StatusBadRequest, "correlation_id or before is required")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"model_calls_deleted": calls, "tool_executions_deleted": executions})
}

func (a *API) handleHistory(w http.ResponseWriter, r *http.Request) {
	conversationID := strings.TrimSpace(r.URL.Query().Get("conversation_id"))
	if conversationID == "" {
		writeError(w, http.StatusBadRequest, "conversation_id is required")
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	if limit <= 0 || limit > 200 {
		limit = 200
	}
	events, err := a.runtime.Events.CurrentEvents(r.Context(), store.EventQuery{
		PersonID: "littly", ConversationID: conversationID, Kinds: []string{store.EventKindMessage}, Limit: limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	viewer := a.ownerViewer(r, conversationID)
	items := make([]map[string]any, 0, len(events))
	for i := len(events) - 1; i >= 0; i-- {
		event := events[i]
		if event.Role != "user" && event.Role != "assistant" {
			continue
		}
		if !memory.AudienceVisible(event, viewer) {
			continue
		}
		items = append(items, map[string]any{
			"id":             event.ID,
			"role":           event.Role,
			"content":        event.Content,
			"occurred_at":    event.OccurredAt,
			"recorded_at":    event.RecordedAt,
			"time_precision": event.TimePrecision,
			"correlation_id": event.CorrelationID,
			"actor_id":       event.ActorID,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": items})
}

func (a *API) handleChannelPoll(w http.ResponseWriter, r *http.Request) {
	var channel *LocalChannel
	if direct, ok := a.runtime.Channel.(*LocalChannel); ok {
		channel = direct
	} else if routed, ok := a.runtime.Channel.(RoutedChannel); ok {
		channel, _ = routed.Local.(*LocalChannel)
	} else if router := a.gatewayRouter(); router != nil {
		channel, _ = router.Local().(*LocalChannel)
	}
	if channel == nil {
		writeJSON(w, http.StatusOK, map[string]any{"messages": []brain.OutboundMessage{}, "next": 0})
		return
	}
	since := 0
	if raw := r.URL.Query().Get("since"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			since = parsed
		}
	}
	messages, next := channel.MessagesSince(since)
	channelFilter := strings.TrimSpace(r.URL.Query().Get("channel"))
	conversationFilter := strings.TrimSpace(r.URL.Query().Get("conversation_id"))
	if channelFilter != "" || conversationFilter != "" {
		filtered := make([]brain.OutboundMessage, 0, len(messages))
		for _, message := range messages {
			if channelFilter != "" && message.Channel != channelFilter {
				continue
			}
			if conversationFilter != "" && message.ConversationID != conversationFilter {
				continue
			}
			filtered = append(filtered, message)
		}
		messages = filtered
	}
	if messages == nil {
		messages = []brain.OutboundMessage{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"messages": messages, "next": next})
}

type workspaceAPIRequest struct {
	ID             string   `json:"id"`
	Kind           string   `json:"kind"`
	Title          string   `json:"title"`
	Body           string   `json:"body"`
	Content        string   `json:"content,omitempty"`
	SourceEventIDs []string `json:"source_event_ids"`
}

func (a *API) handlePutWorkspace(w http.ResponseWriter, r *http.Request) {
	var input workspaceAPIRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	if strings.TrimSpace(input.Body) == "" {
		input.Body = input.Content
	}
	now := a.runtime.Clock.Now()
	if input.ID == "" {
		input.ID = stableAPIID("workspace", input.Kind+"\x00"+input.Title+"\x00"+input.Body)
	}
	item := persona.WorkspaceItem{
		ID: input.ID, InstanceID: "littly", Kind: input.Kind, Title: input.Title, Body: input.Body,
		SourceEventIDs: input.SourceEventIDs, CreatedAt: now, UpdatedAt: now,
	}
	if err := a.runtime.Persona.PutWorkspaceItem(r.Context(), item); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, item)
}

type presenceAPIRequest struct {
	PersonID       string    `json:"person_id"`
	Channel        string    `json:"channel"`
	ConversationID string    `json:"conversation_id"`
	State          string    `json:"state"`
	LastActiveAt   time.Time `json:"last_active_at"`
}

func (a *API) handlePutPresence(w http.ResponseWriter, r *http.Request) {
	var input presenceAPIRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json")
		return
	}
	now := a.runtime.Clock.Now()
	observedAt := input.LastActiveAt
	if observedAt.IsZero() {
		observedAt = now
	}
	presence := social.Presence{
		InstanceID: "littly", PersonID: input.PersonID, Channel: input.Channel,
		ConversationID: input.ConversationID, State: input.State, LastActiveAt: observedAt, UpdatedAt: now,
	}
	if err := a.runtime.Social.PutPresence(r.Context(), presence); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, presence)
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
