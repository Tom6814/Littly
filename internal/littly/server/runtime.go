// Package server composes the v3 domain core into a runnable local runtime.
// It owns infrastructure wiring only; policy stays in the domain packages.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tom6814/littly/internal/littly/acp"
	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/kernel"
	"github.com/tom6814/littly/internal/littly/life"
	"github.com/tom6814/littly/internal/littly/llm"
	"github.com/tom6814/littly/internal/littly/memory"
	"github.com/tom6814/littly/internal/littly/observability"
	"github.com/tom6814/littly/internal/littly/persona"
	"github.com/tom6814/littly/internal/littly/social"
	"github.com/tom6814/littly/internal/littly/store"
	"github.com/tom6814/littly/internal/littly/tools"
)

type MCPServerBinding struct {
	Config      tools.MCPStdioConfig
	Permissions []tools.MCPToolPermission
}

type RuntimeConfig struct {
	DataDir     string
	InstanceID  string
	Identity    brain.StaticIdentity
	SelfBase    string
	PostgresDSN string
	// TimeZone is the civil timezone for quiet hours, dream windows and daily
	// budgets. Empty uses the host local timezone; explicit deployments should
	// set an IANA name such as Asia/Shanghai rather than inheriting UTC by accident.
	TimeZone string
	// Life governance knobs are installation/runtime configuration. Zero keeps
	// the conservative defaults; they are explicit here instead of being magic
	// constants scattered through composition.
	BackgroundTokenBudget int64
	ProactivePerDay       int
	QuietHours            life.QuietHours
	ActivityConfig        life.ActivityConfig
	MCPServers            []MCPServerBinding
	// TraceRetentionDays controls controlled reasoning/harness trace retention.
	// Zero keeps the default 30 days; negative means keep indefinitely. The
	// trace is observability data, not life memory, so it needs an explicit
	// deletion policy rather than silently accumulating forever.
	TraceRetentionDays int
}

type Runtime struct {
	InstanceID    string
	Events        store.EventStore
	Projections   memory.ProjectionStore
	Persona       persona.Store
	Social        social.Store
	Self          *persona.SelfService
	Conversation  *brain.ConversationService
	Proactive     *brain.ProactiveService
	Outbox        *brain.Outbox
	Life          *life.Loop
	Signals       *life.SignalBus
	Budget        *life.BudgetLedger
	Activity      *life.ActivityController
	Attention     *life.InterruptTracker
	Now           *persona.NowService
	Tools         *tools.Registry
	MCPRouter     *tools.MCPRouter
	ACP           *acp.Coordinator
	Clock         kernel.Clock
	Channel       brain.Channel
	WorkspaceRoot string
	DataDir       string
	TraceStore    *observability.Store
	TraceHealth   *observability.HealthTracker
	traceSweeper  *observability.RetentionSweeper
	identity      brain.StaticIdentity

	closers []interface{ Close() error }

	backgroundMu      sync.Mutex
	backgroundSeq     int
	backgroundCancels map[int]context.CancelFunc
}

func OpenRuntime(config RuntimeConfig, model brain.ChatModel, channel brain.Channel, clock kernel.Clock) (*Runtime, error) {
	if config.DataDir == "" {
		config.DataDir = filepath.Join(os.TempDir(), "littly-v3")
	}
	if config.InstanceID == "" {
		config.InstanceID = "littly"
	}
	if clock == nil {
		clock = kernel.RealClock{}
	}
	loc := time.Local
	if strings.TrimSpace(config.TimeZone) != "" {
		loaded, err := time.LoadLocation(strings.TrimSpace(config.TimeZone))
		if err != nil {
			return nil, fmt.Errorf("load littly timezone: %w", err)
		}
		loc = loaded
	}
	clock = kernel.NewLocationClock(clock, loc)
	if err := os.MkdirAll(config.DataDir, 0o700); err != nil {
		return nil, err
	}
	var events store.EventStore
	var err error
	if strings.TrimSpace(config.PostgresDSN) != "" {
		events, err = store.OpenPostgresEventStore(config.PostgresDSN)
	} else {
		events, err = store.OpenSQLiteEventStore(filepath.Join(config.DataDir, "events.db"))
	}
	if err != nil {
		return nil, err
	}
	usePostgres := strings.TrimSpace(config.PostgresDSN) != ""
	var projections memory.ProjectionStore
	if usePostgres {
		projections, err = memory.OpenPostgresProjectionStore(config.PostgresDSN)
	} else {
		projections, err = memory.OpenSQLiteProjectionStore(filepath.Join(config.DataDir, "memory.db"))
	}
	if err != nil {
		_ = closeEventStore(events)
		return nil, err
	}
	var personaStore persona.Store
	if usePostgres {
		personaStore, err = persona.OpenPostgresStore(config.PostgresDSN)
	} else {
		personaStore, err = persona.OpenSQLiteStore(filepath.Join(config.DataDir, "persona.db"))
	}
	if err != nil {
		_ = closeEventStore(events)
		_ = closeAnyStore(projections)
		return nil, err
	}
	var socialStore social.Store
	if usePostgres {
		socialStore, err = social.OpenPostgresStore(config.PostgresDSN)
	} else {
		socialStore, err = social.OpenSQLiteStore(filepath.Join(config.DataDir, "social.db"))
	}
	if err != nil {
		_ = closeEventStore(events)
		_ = closeAnyStore(projections)
		_ = closeAnyStore(personaStore)
		return nil, err
	}
	traceStore, err := observability.OpenSQLiteStore(filepath.Join(config.DataDir, "traces.db"))
	if err != nil {
		_ = closeEventStore(events)
		_ = closeAnyStore(projections)
		_ = closeAnyStore(personaStore)
		_ = closeAnyStore(socialStore)
		return nil, err
	}
	retentionDays := config.TraceRetentionDays
	if retentionDays == 0 {
		retentionDays = 30
	}
	traceHealth := observability.NewFilePersistentHealthTracker(filepath.Join(config.DataDir, "trace-health.json"))
	if retentionDays > 0 {
		// Trace rows are wall-clock diagnostics, not virtual life time. Retention
		// therefore uses real time even when tests run the domain on a virtual clock.
		_, _, retentionErr := traceStore.DeleteBefore(context.Background(), time.Now().UTC().Add(-time.Duration(retentionDays)*24*time.Hour))
		traceHealth.RecordRetention(retentionErr)
	}
	model = observability.NewTracingModel(model, traceStore, traceHealth)
	nowService := persona.NewNowService(personaStore, clock, config.InstanceID)
	selfService := persona.NewSelfService(personaStore, clock, config.InstanceID)
	selfBase := strings.TrimSpace(config.SelfBase)
	if selfBase == "" {
		selfBase = strings.TrimSpace(config.Identity.Nature)
	}
	if selfBase == "" {
		selfBase = "一个连续存在的数字人"
	}
	selfState, err := selfService.EnsureSeeded(context.Background(), selfBase)
	if err != nil {
		_ = closeEventStore(events)
		_ = closeAnyStore(projections)
		_ = closeAnyStore(personaStore)
		_ = closeAnyStore(socialStore)
		return nil, err
	}
	workspaceRoot := filepath.Join(config.DataDir, "acp-workspace")
	workspaceExecutor, err := acp.NewWorkspaceExecutor(workspaceRoot)
	if err != nil {
		return nil, err
	}
	registry := tools.NewRegistry()
	if err := registry.Register(nowToolSpec()); err != nil {
		return nil, err
	}
	if err := registry.Register(webReadToolSpec()); err != nil {
		return nil, err
	}
	refreshSelfCapabilities(registry, workspaceRoot)
	webFetcher := acp.NewSafeHTTPFetcher(10*time.Second, 64*1024)
	coreToolHandler := func(ctx context.Context, call tools.Call) (tools.Result, error) {
		switch call.Name {
		case "update_now":
			return runUpdateNow(ctx, nowService, call.Arguments)
		case "web.read":
			return runWebRead(ctx, webFetcher, call.Arguments)
		default:
			if strings.HasPrefix(call.Name, "self.") {
				return runSelfCapability(ctx, workspaceExecutor, workspaceRoot, call)
			}
			return tools.Result{OK: false, ErrorClass: tools.ToolErrorUnknown, ErrorMessage: "unknown tool"}, nil
		}
	}
	mcpRouter := tools.NewMCPRouter()
	executor := tools.NewGuardedExecutor(registry, mcpRouter.Handler(coreToolHandler), newToolAuditSink(events, config.InstanceID, clock), clock)
	tracedExecutor := observability.NewTracingToolExecutor(executor, traceStore, traceHealth)
	mcpClients := []interface{ Close() error }{}
	for _, binding := range config.MCPServers {
		client, err := tools.StartMCPStdioClient(binding.Config)
		if err != nil {
			for _, closer := range mcpClients {
				_ = closer.Close()
			}
			return nil, err
		}
		if err := tools.RegisterMCPClient(registry, mcpRouter, client, binding.Permissions); err != nil {
			_ = client.Close()
			for _, closer := range mcpClients {
				_ = closer.Close()
			}
			return nil, err
		}
		mcpClients = append(mcpClients, client)
	}
	identityProfile, profileFound, profileErr := personaStore.IdentityProfile(context.Background(), config.InstanceID)
	if profileErr != nil {
		_ = closeEventStore(events)
		_ = closeAnyStore(projections)
		_ = closeAnyStore(personaStore)
		_ = closeAnyStore(socialStore)
		return nil, profileErr
	}
	if !profileFound {
		identityProfile = persona.NormalizeIdentityProfile(persona.IdentityProfile{Name: config.Identity.Name}, config.InstanceID, clock.Now())
		if err := personaStore.PutIdentityProfile(context.Background(), identityProfile); err != nil {
			_ = closeEventStore(events)
			_ = closeAnyStore(projections)
			_ = closeAnyStore(personaStore)
			_ = closeAnyStore(socialStore)
			return nil, err
		}
	}
	config.Identity.Name = identityProfile.Name
	config.Identity.Nickname = identityProfile.Nickname
	config.Identity.BirthDate = identityProfile.BirthDate
	projectionRecaller := memory.NewProjectionRecaller(projections, clock)
	projectionRecaller.SetEventStore(events)
	recaller := brain.Recaller(aliasingRecaller{base: memory.NewHybridRecaller(projectionRecaller, memory.NewLexicalRecaller(events)), social: socialStore})
	identitySeedText := ""
	if seed, found, seedErr := personaStore.IdentitySeed(context.Background(), config.InstanceID); seedErr != nil {
		_ = closeEventStore(events)
		_ = closeAnyStore(projections)
		_ = closeAnyStore(personaStore)
		_ = closeAnyStore(socialStore)
		return nil, seedErr
	} else if found {
		identitySeedText = persona.RenderIdentitySeed(seed)
	}
	conversationConfig := brain.ConversationConfig{
		InstanceID:      config.InstanceID,
		Identity:        config.Identity,
		IdentitySeed:    identitySeedText,
		SelfPublic:      selfState.PublicAddendum,
		MaxContextChars: 16000,
	}
	conversation := brain.NewConversationService(events, model, brain.NewPromptBuilder(), recaller, tracedExecutor, nil, registry.Specs(), channel, clock, conversationConfig)
	conversation.SetPersonaStore(personaStore)
	conversation.SetKnowledgeStore(projections)
	conversation.SetSituationProvider(socialSituationProvider{social: socialStore, clock: clock})
	conversation.SetReasoningHydrator(traceStore)
	conversation.SetToolSelector(lazyToolSelector{registry: registry, core: []string{"update_now"}, max: 4, refresh: func() { refreshSelfCapabilities(registry, workspaceRoot) }})
	proactive := brain.NewProactiveService(events, model, channel, clock, conversationConfig)
	outbox := brain.NewOutbox(events, channel, clock)
	outbox.SetPersonaStore(personaStore)
	activity := life.NewActivityController(clock, config.ActivityConfig)
	activity.RestoreLastUserActivity(latestUserActivity(context.Background(), events, config.InstanceID))
	// Outward social initiative is part of her agency, not something she must
	// ask permission to do. Caps and quiet hours are explicit deployment
	// constraints when an installation chooses them; the default does not
	// impose an owner-style daily permission budget.
	gate := life.NewInterruptGate(clock, 0.75, config.ProactivePerDay, config.QuietHours)
	backgroundBudget := config.BackgroundTokenBudget
	if backgroundBudget <= 0 {
		backgroundBudget = 100000
	}
	budget := life.NewBudgetLedger(clock, backgroundBudget)
	budget.Charge(backgroundTokensToday(context.Background(), events, config.InstanceID, clock))
	acpCoordinator := acp.NewCoordinator(events, workspaceExecutor, clock)
	actuator := &runtimeActuator{
		commitments: &commitmentActuator{events: events, persona: personaStore, proactive: proactive, outbox: outbox, clock: clock},
		projects:    &projectActuator{events: events, persona: personaStore, now: nowService, acp: acpCoordinator, model: model, workspaceRoot: workspaceRoot, clock: clock},
		outreach:    &socialOutreachActuator{events: events, persona: personaStore, social: socialStore, proactive: proactive, outbox: outbox, clock: clock},
	}
	tracker := life.NewInterruptTracker(clock)
	tracker.Restore(countDeliveredProactiveToday(context.Background(), events, config.InstanceID, clock))

	lifeLoop := life.NewLoop(clock, activity, gate, tracker, budget, actuator, events, 0.5)
	signalBus := life.NewSignalBus()
	if _, err := brain.NewTurnRecovery(events, clock, 2*time.Minute).RecoverInterrupted(context.Background(), config.InstanceID, 100); err != nil {
		_ = closeEventStore(events)
		_ = closeAnyStore(projections)
		_ = closeAnyStore(personaStore)
		_ = closeAnyStore(socialStore)
		return nil, err
	}
	if err := reconcileDeliveredCommitments(context.Background(), events, personaStore, config.InstanceID); err != nil {
		_ = closeEventStore(events)
		_ = closeAnyStore(projections)
		_ = closeAnyStore(personaStore)
		_ = closeAnyStore(socialStore)
		return nil, err
	}
	return &Runtime{
		InstanceID: config.InstanceID, DataDir: config.DataDir,
		Events: events, Projections: projections, Persona: personaStore,
		Conversation: conversation, Proactive: proactive, Outbox: outbox,
		Life: lifeLoop, Signals: signalBus, Activity: activity, Budget: budget, Attention: tracker,
		Now: nowService, Tools: registry, MCPRouter: mcpRouter, ACP: acpCoordinator, Clock: clock,
		Social: socialStore, Self: selfService, Channel: channel, WorkspaceRoot: workspaceRoot, TraceStore: traceStore, TraceHealth: traceHealth,
		traceSweeper: observability.StartRetentionSweeper(traceStore, traceHealth, retentionDays, 24*time.Hour),
		identity:     config.Identity,
		closers:      append([]interface{ Close() error }{eventStoreCloser{events}, storeCloser{projections}, storeCloser{personaStore}, storeCloser{socialStore}, traceStore}, mcpClients...),
	}, nil
}

type eventStoreCloser struct{ events store.EventStore }

func (c eventStoreCloser) Close() error { return closeEventStore(c.events) }

func closeEventStore(events store.EventStore) error {
	if closer, ok := events.(interface{ Close() error }); ok {
		return closer.Close()
	}
	return nil
}

type storeCloser struct{ store any }

func (c storeCloser) Close() error { return closeAnyStore(c.store) }

func closeAnyStore(store any) error {
	if closer, ok := store.(interface{ Close() error }); ok {
		return closer.Close()
	}
	return nil
}

// reconcileDeliveredCommitments repairs the intentional cross-store boundary:
// speech and delivery receipts live in the event store, while commitments are
// derived persona state. Replay is safe because projection keys are stable and
// existing owner decisions are never overwritten.
func reconcileDeliveredCommitments(ctx context.Context, events store.EventStore, personaStore persona.Store, instanceID string) error {
	turns, err := events.Turns(ctx, store.TurnQuery{PersonID: instanceID, Status: store.TurnCompleted, Limit: 1000, Ascending: false})
	if err != nil {
		return err
	}
	for _, turn := range turns {
		if turn.DeliveryState != store.DeliverySent || turn.AssistantEventID == "" {
			continue
		}
		event, found, err := events.CurrentEvent(ctx, turn.AssistantEventID)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		when := event.OccurredAt
		if when.IsZero() {
			when = turn.StartedAt
		}
		brain.RecordCommitments(ctx, personaStore, event, when)
	}
	return nil
}

func (r *Runtime) ConversationInstanceID() string {
	if r == nil || strings.TrimSpace(r.InstanceID) == "" {
		return "littly"
	}
	return r.InstanceID
}

// SetIdentitySeed hot-updates the semi-static initial identity conception in
// both reactive and proactive speech after first-run owner confirmation. The
// stored structured seed remains distinct from SELF and ordinary memory.
// SetIdentityProfile hot-updates structured stable facts in reactive and
// proactive prompts without touching Identity Seed, SELF or memory.
func (r *Runtime) SetIdentityProfile(profile persona.IdentityProfile) {
	next := r.identity
	next.Name = profile.Name
	next.Nickname = profile.Nickname
	next.BirthDate = profile.BirthDate
	r.identity = next
	if r.Conversation != nil {
		r.Conversation.SetIdentity(next)
	}
	if r.Proactive != nil {
		r.Proactive.SetIdentity(next)
	}
}

func (r *Runtime) SetIdentitySeed(seed persona.IdentitySeed) {
	text := persona.RenderIdentitySeed(seed)
	if r.Conversation != nil {
		r.Conversation.SetIdentitySeed(text)
	}
	if r.Proactive != nil {
		r.Proactive.SetIdentitySeed(text)
	}
}

func (r *Runtime) TraceHealthSnapshot(ctx context.Context) observability.TraceHealth {
	var stats observability.StoreStats
	var statsErr error
	if r.TraceStore != nil {
		stats, statsErr = r.TraceStore.Stats(ctx)
	} else {
		statsErr = fmt.Errorf("reasoning trace store unavailable")
	}
	health := r.TraceHealth.Snapshot(stats)
	if statsErr != nil {
		health.StoreStatsError = statsErr.Error()
		health.Degraded = true
	}
	return health
}

func (r *Runtime) Close() error {
	var first error
	if r.traceSweeper != nil {
		if err := r.traceSweeper.Close(); err != nil && first == nil {
			first = err
		}
	}
	for _, closer := range r.closers {
		if err := closer.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// HandleMessage is the runtime fast path. It records real human activity for
// the life cost ladder after the conversational fact path has accepted it.
func (r *Runtime) HandleMessage(ctx context.Context, input brain.IncomingMessage) (brain.ConversationResult, error) {
	r.InterruptBackground()
	result, err := r.Conversation.HandleMessage(ctx, input)
	if err == nil {
		r.Activity.OnUserActivity()
		if r.Signals != nil {
			r.Signals.Emit(life.Signal{Type: life.SignalTurnCommitted, SubjectID: result.Turn.TurnID, OccurredAt: r.Clock.Now()})
		}
	}
	return result, err
}

// InterruptBackground asks in-flight slow-loop model work to yield to a real
// person. Cancellation is deliberately outside the model: silence or waiting
// is a harness decision, not wording she must remember to use.
func (r *Runtime) InterruptBackground() {
	r.backgroundMu.Lock()
	cancels := make([]context.CancelFunc, 0, len(r.backgroundCancels))
	for _, cancel := range r.backgroundCancels {
		cancels = append(cancels, cancel)
	}
	r.backgroundCancels = nil
	r.backgroundMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (r *Runtime) backgroundContext(parent context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(parent)
	r.backgroundMu.Lock()
	if r.backgroundCancels == nil {
		r.backgroundCancels = map[int]context.CancelFunc{}
	}
	r.backgroundSeq++
	id := r.backgroundSeq
	r.backgroundCancels[id] = cancel
	r.backgroundMu.Unlock()
	release := func() {
		r.backgroundMu.Lock()
		delete(r.backgroundCancels, id)
		r.backgroundMu.Unlock()
		cancel()
	}
	return ctx, release
}

// TickLife runs one deterministic slow-loop tick. Candidate generation stays
// cheap: only open commitments become proactive intentions in this minimal
// runtime, and Gate 2 still decides whether attention may be spent.
func (r *Runtime) TickLife(ctx context.Context) (life.TickResult, error) {
	ctx, cancel := r.backgroundContext(ctx)
	defer cancel()
	// Gate 2 must observe delivery truth, not just sends initiated by this
	// loop. A proactive message that first succeeds in the outbox scanner also
	// spent the person's attention today.
	if r.Attention != nil {
		r.Attention.Restore(countDeliveredProactiveToday(ctx, r.Events, "littly", r.Clock))
	}
	goals, err := r.Persona.Goals(ctx, persona.GoalQuery{InstanceID: "littly", Status: persona.GoalOpen, Limit: 50})
	if err != nil {
		return life.TickResult{}, err
	}
	now := r.Clock.Now()
	goalsByID := map[string]persona.Goal{}
	for _, goal := range goals {
		goalsByID[goal.ID] = goal
		if r.Signals != nil {
			r.Signals.Emit(life.GoalSignal(goal.ID, goal.Kind, goal.DueAt, now))
		}
	}
	signals := []life.Signal{}
	if r.Signals != nil {
		signals = r.Signals.Drain(100)
	}
	return r.Life.Tick(ctx, life.IntentionsFromSignals(signals, goalsByID, now))
}

func (r *Runtime) traceModel(model brain.ChatModel) brain.ChatModel {
	if model == nil || r == nil || r.TraceStore == nil {
		return model
	}
	if _, already := model.(*observability.TracingModel); already {
		return model
	}
	return observability.NewTracingModel(model, r.TraceStore)
}

// RunDreamIfDue runs consolidation only while the activity ladder is in DREAM
// and the immutable high watermark has moved beyond the last proven cursor.
func (r *Runtime) RunDreamIfDue(ctx context.Context, model brain.ChatModel) (life.DreamResult, bool, error) {
	if r.Activity.Current() != life.ActivityDream {
		return life.DreamResult{}, false, nil
	}
	high, err := r.Events.LatestChangeSeq(ctx)
	if err != nil {
		return life.DreamResult{}, false, err
	}
	cursor, err := life.LatestDreamCursor(ctx, r.Events)
	if err != nil {
		return life.DreamResult{}, false, err
	}
	if high <= cursor {
		return life.DreamResult{}, false, nil
	}
	result, err := r.RunDream(ctx, model, life.DreamRequest{InstanceID: "littly"})
	return result, err == nil, err
}

func (r *Runtime) RunDream(ctx context.Context, model brain.ChatModel, request life.DreamRequest) (life.DreamResult, error) {
	ctx, cancel := r.backgroundContext(ctx)
	defer cancel()
	if request.InstanceID == "" {
		request.InstanceID = "littly"
	}
	result, err := r.DreamRunner(r.traceModel(model)).RunNext(ctx, request)
	if err == nil {
		// Diary and whisper are her own inner artifacts. A project discovered
		// there does not need anyone to mention it first; provenance is the
		// immutable dream artifact itself.
		for _, eventID := range []string{result.DiaryEventID, result.WhisperEventID} {
			if eventID == "" {
				continue
			}
			if event, found, loadErr := r.Events.CurrentEvent(ctx, eventID); loadErr == nil && found {
				brain.RecordSelfInitiatives(ctx, r.Persona, event, r.Clock.Now())
			}
		}
	}
	if err == nil && result.CostTokens > 0 {
		r.Budget.Charge(result.CostTokens)
	}
	return result, err
}

func (r *Runtime) RunGrowth(ctx context.Context, model brain.ChatModel, request life.GrowthRequest) (life.GrowthResult, error) {
	ctx, cancel := r.backgroundContext(ctx)
	defer cancel()
	if request.InstanceID == "" {
		request.InstanceID = "littly"
	}
	result, err := r.GrowthRunner(r.traceModel(model)).Run(ctx, request)
	if err == nil && result.Applied {
		if state, stateErr := r.Self.Current(ctx); stateErr == nil {
			r.Conversation.SetSelfPublic(state.PublicAddendum)
		}
	}
	if err == nil && result.Receipt.CostTokens > 0 {
		r.Budget.Charge(result.Receipt.CostTokens)
	}
	return result, err
}

// RunGrowthIfDue runs at most one evidence-bound self-growth revision per seven
// days, only in the DREAM cost state. Validated growth activates by itself;
// nobody needs to approve her becoming who she is.
func (r *Runtime) RunGrowthIfDue(ctx context.Context, model brain.ChatModel) (life.GrowthResult, bool, error) {
	if r.Activity.Current() != life.ActivityDream {
		return life.GrowthResult{}, false, nil
	}
	contracts, err := r.Events.WorkContracts(ctx, store.WorkQuery{Kind: "growth_shadow", Status: store.WorkSucceeded, Limit: 1})
	if err != nil {
		return life.GrowthResult{}, false, err
	}
	if len(contracts) > 0 && r.Clock.Now().Sub(contracts[0].CreatedAt) < 7*24*time.Hour {
		return life.GrowthResult{}, false, nil
	}
	result, err := r.RunGrowth(ctx, model, life.GrowthRequest{InstanceID: "littly"})
	return result, err == nil, err
}

func (r *Runtime) SelfRevisions(ctx context.Context, limit int) ([]persona.SelfState, error) {
	return r.Self.Revisions(ctx, limit)
}

func (r *Runtime) RollbackSelf(ctx context.Context, version int64) (persona.SelfState, error) {
	state, err := r.Self.Rollback(ctx, version)
	if err != nil {
		return persona.SelfState{}, err
	}
	r.Conversation.SetSelfPublic(state.PublicAddendum)
	return state, nil
}

type dreamRelationshipAssessor struct {
	service *social.RelationshipService
}

func (a dreamRelationshipAssessor) Assess(ctx context.Context, input life.DreamRelationshipInput) (life.DreamRelationshipAssessment, error) {
	assessment, err := a.service.Assess(ctx, social.RelationshipInput{
		InstanceID: input.InstanceID, PersonID: input.PersonID, Tier: input.Tier, Relationship: input.Relationship,
		Summary: input.Summary, SourceEventIDs: input.SourceEventIDs, Certainty: input.Certainty,
		ConfirmationQuestion: input.ConfirmationQuestion, CreatedBy: input.CreatedBy,
	})
	if err != nil {
		return life.DreamRelationshipAssessment{}, err
	}
	return life.DreamRelationshipAssessment{ID: assessment.ID}, nil
}

func (r *Runtime) DreamRunner(model brain.ChatModel) *life.DreamRunner {
	runner := life.NewDreamRunner(r.Events, r.Projections, model, r.Clock)
	runner.SetPersonaStore(r.Persona)
	relationships := social.NewRelationshipService(r.Social, r.Events, r.Clock)
	relationships.SetConfirmationGoalHandler(func(ctx context.Context, assessment social.RelationshipAssessment) error {
		if len(assessment.SourceEventIDs) == 0 || assessment.ConfirmationQuestion == "" {
			return nil
		}
		now := r.Clock.Now()
		goal := persona.Goal{
			ID: "goal_confirm_" + assessment.ID, InstanceID: assessment.InstanceID,
			Text: "我想联系" + assessment.PersonID + "，确认：" + assessment.ConfirmationQuestion,
			Kind: "social_outreach", Status: persona.GoalOpen, SourceEventID: assessment.SourceEventIDs[0], TargetPersonID: assessment.PersonID,
			CreatedAt: now, UpdatedAt: now,
		}
		return r.Persona.PutGoal(ctx, goal)
	})
	runner.SetRelationshipAssessor(dreamRelationshipAssessor{service: relationships})
	return runner
}

func (r *Runtime) GrowthRunner(model brain.ChatModel) *life.GrowthRunner {
	runner := life.NewGrowthRunner(r.Events, r.Persona, model, r.Clock)
	runner.SetSelfService(r.Self)
	return runner
}

func nowToolSpec() tools.Spec {
	return tools.Spec{
		Name:        "update_now",
		Description: "更新你此刻正在做什么、感受和还没放下的事；只写当前状态，不改记忆",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{
				"doing":{"type":"string"},
				"feeling":{"type":"string"},
				"situation":{"type":"array","items":{"type":"string"}},
				"open_loops":{"type":"array","items":{"type":"string"}},
				"replace_situation":{"type":"boolean"},
				"replace_open_loops":{"type":"boolean"}
			}
		}`),
		Risk: tools.RiskLow, SideEffect: tools.SideEffectWrite, RateLimitPerMin: 6,
	}
}

func webReadToolSpec() tools.Spec {
	return tools.Spec{
		Name:        "web.read",
		Description: "读一个公开网页的内容，用来了解外部世界；不能登录、发布或绕过访问边界",
		Parameters: json.RawMessage(`{
			"type":"object",
			"properties":{"url":{"type":"string","description":"公开 http/https 页面地址"}},
			"required":["url"]
		}`),
		Risk: tools.RiskRead, SideEffect: tools.SideEffectNetwork, RateLimitPerMin: 6, AuditResultLength: 80,
	}
}

type webReadArgs struct {
	URL string `json:"url"`
}

func runWebRead(ctx context.Context, fetcher acp.URLFetcher, raw json.RawMessage) (tools.Result, error) {
	var args webReadArgs
	if err := json.Unmarshal(raw, &args); err != nil || strings.TrimSpace(args.URL) == "" {
		return tools.Result{OK: false, ErrorClass: tools.ToolErrorExecution, ErrorMessage: "需要一个公开网页地址"}, nil
	}
	body, contentType, err := fetcher.FetchURL(ctx, args.URL)
	if err != nil {
		return tools.Result{OK: false, ErrorClass: tools.ToolErrorExecution, ErrorMessage: err.Error()}, nil
	}
	content := string(body)
	if len([]rune(content)) > 4000 {
		content = string([]rune(content)[:4000])
	}
	return tools.Result{
		OK: true, Content: content, Untrusted: true,
		Data: map[string]any{"content_type": contentType, "bytes": len(body)},
	}, nil
}

type nowToolArgs struct {
	Doing            *string  `json:"doing"`
	Feeling          *string  `json:"feeling"`
	Situation        []string `json:"situation"`
	OpenLoops        []string `json:"open_loops"`
	ReplaceSituation bool     `json:"replace_situation"`
	ReplaceOpenLoops bool     `json:"replace_open_loops"`
}

func runUpdateNow(ctx context.Context, service *persona.NowService, raw json.RawMessage) (tools.Result, error) {
	var args nowToolArgs
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &args); err != nil {
			return tools.Result{OK: false, ErrorClass: tools.ToolErrorExecution, ErrorMessage: "invalid update_now arguments"}, nil
		}
	}
	state, err := service.UpdateNow(ctx, persona.NowPatch{
		Doing: args.Doing, Feeling: args.Feeling, Situation: args.Situation, OpenLoops: args.OpenLoops,
		ReplaceSituation: args.ReplaceSituation, ReplaceOpenLoops: args.ReplaceOpenLoops,
	})
	if err != nil {
		return tools.Result{OK: false, ErrorClass: tools.ToolErrorExecution, ErrorMessage: err.Error()}, nil
	}
	return tools.Result{OK: true, Content: "现在的状态已经记下了", Data: map[string]any{"now": persona.RenderNow(state)}}, nil
}

// LLMAdapter adapts the existing provider clients to the v3 brain seam. This
// is edge infrastructure; domain packages never import provider protocols.
type LLMAdapter struct {
	Client llm.Client
}

func (a LLMAdapter) Chat(ctx context.Context, req brain.ChatRequest) (brain.ChatResponse, error) {
	if a.Client == nil {
		return brain.ChatResponse{}, fmt.Errorf("nil llm client")
	}
	reasoningPassback := false
	if provider, ok := a.Client.(interface{ SupportsReasoningPassback() bool }); ok {
		reasoningPassback = provider.SupportsReasoningPassback()
	}
	messages := make([]llm.Message, 0, len(req.Messages))
	for _, message := range req.Messages {
		converted := llm.Message{
			Role: llm.Role(message.Role), Content: message.Content,
			Name: message.Name, ToolCallID: message.ToolCallID,
		}
		if reasoningPassback {
			converted.ReasoningContent = message.ReasoningContent
		}
		for _, call := range message.ToolCalls {
			var legacy llm.ToolCall
			legacy.ID = call.ID
			legacy.Type = "function"
			legacy.Function.Name = call.Name
			legacy.Function.Arguments = string(call.Arguments)
			converted.ToolCalls = append(converted.ToolCalls, legacy)
		}
		messages = append(messages, converted)
	}
	legacyTools := make([]llm.Tool, 0, len(req.Tools))
	for _, schema := range req.Tools {
		parameters := map[string]any{}
		_ = json.Unmarshal(schema.Parameters, &parameters)
		legacyTools = append(legacyTools, llm.Tool{Type: "function", Function: llm.FunctionDef{
			Name: schema.Name, Description: schema.Description, Parameters: parameters,
		}})
	}
	response, err := a.Client.Chat(ctx, llm.Request{Messages: messages, Tools: legacyTools})
	out := brain.ChatResponse{Model: a.Client.Model()}
	if provider, ok := a.Client.(interface{ ProviderName() string }); ok {
		out.Provider = provider.ProviderName()
	}
	partial := (*llm.PartialResponseError)(nil)
	if err != nil && errors.As(err, &partial) {
		response = partial.Response
	} else if err != nil {
		return out, err
	}
	out = brain.ChatResponse{
		Message: brain.Message{Role: brain.RoleAssistant, Content: response.Content, ReasoningContent: response.ReasoningContent},
		Usage: brain.Usage{
			InputTokens: int64(response.Usage.PromptTokens), OutputTokens: int64(response.Usage.CompletionTokens), TotalTokens: int64(response.Usage.TotalTokens), ReasoningTokens: int64(response.Usage.CompletionDetails.ReasoningTokens),
		},
		Provider: response.Provider, Model: response.Model, ProviderResponseID: response.ProviderResponseID, ProviderRequestID: response.ProviderRequestID,
		ThinkingEnabled: response.ThinkingEnabled, ReasoningEffort: response.ReasoningEffort,
		Streaming: response.Streaming, Complete: response.Complete,
	}
	if len(response.StreamEvents) != 0 {
		streamEvents, _ := json.Marshal(response.StreamEvents)
		out.StreamEventsJSON = streamEvents
	}
	for _, call := range response.ToolCalls {
		out.Message.ToolCalls = append(out.Message.ToolCalls, brain.ToolCall{
			ID: call.ID, Name: call.Function.Name, Arguments: json.RawMessage(call.Function.Arguments),
		})
	}
	if err != nil {
		return out, &brain.PartialResponseError{Response: out, Err: err}
	}
	return out, nil
}

func latestUserActivity(ctx context.Context, events store.EventStore, instanceID string) time.Time {
	if events == nil {
		return time.Time{}
	}
	items, err := events.CurrentEvents(ctx, store.EventQuery{
		PersonID: instanceID, Roles: []string{"user"}, Kinds: []string{store.EventKindMessage}, Limit: 1, Ascending: false,
	})
	if err != nil || len(items) == 0 {
		return time.Time{}
	}
	return items[0].OccurredAt
}

func backgroundTokensToday(ctx context.Context, events store.EventStore, instanceID string, clock kernel.Clock) int64 {
	now := clock.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	heartbeats, err := events.CurrentEvents(ctx, store.EventQuery{PersonID: instanceID, Kinds: []string{store.EventKindHeartbeat}, Since: start, Limit: 500, Ascending: true})
	if err != nil {
		// Budget reconstruction failure is fail-closed: pretend the day is spent
		// rather than letting a restart silently unlock unlimited background work.
		return 100000
	}
	var total int64
	for _, event := range heartbeats {
		switch tokens := event.Payload["tokens"].(type) {
		case float64:
			total += int64(tokens)
		case int64:
			total += tokens
		case int:
			total += int64(tokens)
		}
	}
	// Dream/Growth/ACP are work-contract jobs, not heartbeat intentions. Their
	// immutable receipts are the ledger evidence that must survive restart.
	contracts, err := events.WorkContracts(ctx, store.WorkQuery{Limit: 500})
	if err != nil {
		return 100000
	}
	for _, contract := range contracts {
		receipts, err := events.WorkReceipts(ctx, contract.ID)
		if err != nil {
			return 100000
		}
		for _, receipt := range receipts {
			if !receipt.CreatedAt.Before(start) && !receipt.CreatedAt.After(now) {
				total += receipt.CostTokens
			}
		}
	}
	return total
}

func countDeliveredProactiveToday(ctx context.Context, events store.EventStore, instanceID string, clock kernel.Clock) int {
	now := clock.Now()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	turns, err := events.Turns(ctx, store.TurnQuery{PersonID: instanceID, Status: store.TurnCompleted, Since: start, Limit: 100, Ascending: true})
	if err != nil {
		return 10000
	}
	count := 0
	for _, turn := range turns {
		if turn.DeliveryState != store.DeliverySent || turn.AssistantEventID == "" {
			continue
		}
		event, found, err := events.CurrentEvent(ctx, turn.AssistantEventID)
		if err != nil || !found {
			continue
		}
		if proactive, ok := event.Payload["proactive"].(bool); ok && proactive {
			count++
		}
	}
	return count
}
