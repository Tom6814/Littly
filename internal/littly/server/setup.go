package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/tom6814/littly/internal/littly/brain"
	"github.com/tom6814/littly/internal/littly/config"
	"github.com/tom6814/littly/internal/littly/llm"
	"github.com/tom6814/littly/internal/littly/persona"
	"github.com/tom6814/littly/internal/littly/social"
	"github.com/tom6814/littly/internal/littly/store"
)

// SwappableModel wraps a brain.ChatModel so First-Run Onboarding and Settings
// can hot-reload the active model connection without restarting the process.
type SwappableModel struct {
	mu    sync.RWMutex
	inner brain.ChatModel
}

func NewSwappableModel(initial brain.ChatModel) *SwappableModel {
	return &SwappableModel{inner: initial}
}

func (m *SwappableModel) Swap(next brain.ChatModel) {
	m.mu.Lock()
	m.inner = next
	m.mu.Unlock()
}

func (m *SwappableModel) Current() brain.ChatModel {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.inner
}

func (m *SwappableModel) Chat(ctx context.Context, req brain.ChatRequest) (brain.ChatResponse, error) {
	cur := m.Current()
	if cur == nil {
		return brain.ChatResponse{}, errors.New("模型尚未配置，请先完成首次初始化向导")
	}
	return cur.Chat(ctx, req)
}

// ProviderDescriptor is derived directly from internal/littly/llm so the UI
// never hardcodes a provider matrix that drifts from backend adapters.
type ProviderDescriptor struct {
	Format         string `json:"format"`
	Label          string `json:"label"`
	Description    string `json:"description"`
	DefaultBaseURL string `json:"default_base_url"`
	RequiresAPIKey bool   `json:"requires_api_key"`
	SupportsImages bool   `json:"supports_images"`
	SupportsTools  bool   `json:"supports_tools"`
	SupportsThink  bool   `json:"supports_thinking"`
	DefaultModel   string `json:"default_model"`
	IsDevOffline   bool   `json:"is_dev_offline"`
}

func SupportedProviderDescriptors() []ProviderDescriptor {
	formats := llm.SupportedFormats()
	out := make([]ProviderDescriptor, 0, len(formats))
	for _, f := range formats {
		d := ProviderDescriptor{
			Format:         f,
			DefaultBaseURL: llm.DefaultBaseURL(f),
			RequiresAPIKey: f != llm.FormatLocal,
			SupportsImages: llm.CarriesImages(f),
			SupportsTools:  true,
			SupportsThink:  f == llm.FormatOpenAI || f == llm.FormatResponses || f == llm.FormatAnthropic || f == llm.FormatGoogle,
			IsDevOffline:   f == llm.FormatLocal,
		}
		switch f {
		case llm.FormatOpenAI:
			d.Label = "OpenAI 兼容 / DeepSeek"
			d.Description = "适合 DeepSeek 和 OpenAI 兼容服务"
			d.DefaultModel = "deepseek-flash"
		case llm.FormatResponses:
			d.Label = "OpenAI Responses API"
			d.Description = "适合 OpenAI Responses 模型"
			d.DefaultBaseURL = "https://api.openai.com/v1"
			d.DefaultModel = "gpt-4.1-mini"
		case llm.FormatAnthropic:
			d.Label = "Anthropic Messages API"
			d.Description = "适合 Claude 模型"
			d.DefaultModel = "claude-sonnet-4-20250514"
		case llm.FormatGoogle:
			d.Label = "Google Gemini API"
			d.Description = "适合 Gemini 模型"
			d.DefaultModel = "gemini-2.5-flash"
		case llm.FormatLocal:
			d.Label = "离线测试模型"
			d.Description = "只用于本地界面测试，不需要密钥"
			d.DefaultBaseURL = ""
			d.DefaultModel = "local-dev"
		}
		out = append(out, d)
	}
	return out
}

type StoredModelConfig struct {
	Format          string `json:"format"`
	BaseURL         string `json:"base_url,omitempty"`
	Model           string `json:"model"`
	APIKey          string `json:"api_key,omitempty"`
	Thinking        string `json:"thinking,omitempty"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	Stream          string `json:"stream,omitempty"`
	TimeoutSeconds  int    `json:"timeout_seconds,omitempty"`
}

// PublicModelConfig is safe to return to the frontend: plaintext APIKey is never exposed.
type PublicModelConfig struct {
	Format          string `json:"format"`
	BaseURL         string `json:"base_url"`
	Model           string `json:"model"`
	HasAPIKey       bool   `json:"has_api_key"`
	APIKeySource    string `json:"api_key_source"` // "saved" | "env" | "none"
	APIKeyMasked    string `json:"api_key_masked,omitempty"`
	Thinking        string `json:"thinking"`
	ReasoningEffort string `json:"reasoning_effort"`
	Stream          string `json:"stream"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
}

type SetupCheckItem struct {
	ID       string `json:"id"`
	Label    string `json:"label"`
	Status   string `json:"status"` // "passed" | "failed" | "pending" | "skipped"
	Detail   string `json:"detail"`
	Duration int64  `json:"duration_ms,omitempty"`
}

type SetupTestReport struct {
	OK                 bool             `json:"ok"`
	TestedAt           time.Time        `json:"tested_at"`
	Summary            string           `json:"summary"`
	ErrorCode          string           `json:"error_code,omitempty"`
	Checks             []SetupCheckItem `json:"checks"`
	ModelConfigVersion int              `json:"model_config_version,omitempty"`
}

type SetupChecklistItem struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Level  string `json:"level"`  // "required" | "recommended" | "optional"
	Status string `json:"status"` // "done" | "pending" | "failed"
	Detail string `json:"detail"`
}

type StoredSetup struct {
	Initialized       bool               `json:"initialized"`
	MainModel         StoredModelConfig  `json:"main_model"`
	GrowthModel       *StoredModelConfig `json:"growth_model,omitempty"`
	LastTest          *SetupTestReport   `json:"last_test,omitempty"`
	ConfigVersion     int                `json:"config_version,omitempty"`
	VerificationStale bool               `json:"verification_stale,omitempty"`
	UpdatedAt         time.Time          `json:"updated_at"`
}

type SetupStatusResponse struct {
	State             string               `json:"state"` // "uninitialized" | "in_progress" | "ready" | "degraded"
	Initialized       bool                 `json:"initialized"`
	CanComplete       bool                 `json:"can_complete"`
	VerificationStale bool                 `json:"verification_stale"`
	MainModel         PublicModelConfig    `json:"main_model"`
	GrowthModel       *PublicModelConfig   `json:"growth_model,omitempty"`
	Providers         []ProviderDescriptor `json:"providers"`
	RuntimeChecks     []SetupCheckItem     `json:"runtime_checks"`
	Checklist         []SetupChecklistItem `json:"checklist"`
	LastTest          *SetupTestReport     `json:"last_test,omitempty"`
}

type SetupManager struct {
	mu          sync.Mutex
	path        string
	dataDir     string
	mainSwap    *SwappableModel
	growthSwap  *SwappableModel
	runtime     *Runtime
	envFallback StoredModelConfig
	stored      StoredSetup
}

func NewSetupManager(dataDir string, rt *Runtime, mainSwap, growthSwap *SwappableModel, envFallback StoredModelConfig) *SetupManager {
	m := &SetupManager{
		path:        filepath.Join(dataDir, "setup.json"),
		dataDir:     dataDir,
		mainSwap:    mainSwap,
		growthSwap:  growthSwap,
		runtime:     rt,
		envFallback: envFallback,
	}
	_ = m.load()
	// Restore the saved live model after process restart. Setup is durable
	// configuration, not a browser-session-only hot swap; failure must not
	// prevent the runtime from opening in degraded/onboarding mode.
	if strings.TrimSpace(m.stored.MainModel.Model) != "" {
		_ = m.applyModelsLocked()
	}
	// Legacy CLI/env installations that already accumulated life evidence are
	// treated as initialized so they are not blocked by a setup wizard they never
	// had. A fresh env-configured installation is still a first run: it may use
	// the env model as a convenient default, but it must pass through completion
	// so first-run identity seed semantics remain honest.
	hasLifeEvidence := false
	if rt != nil && rt.Events != nil {
		instanceID := rt.ConversationInstanceID()
		if events, err := rt.Events.CurrentEvents(context.Background(), store.EventQuery{PersonID: instanceID, Limit: 1}); err == nil && len(events) > 0 {
			hasLifeEvidence = true
		}
	}
	if !m.stored.Initialized && m.stored.MainModel.Model == "" && envFallback.Model != "" && hasLifeEvidence {
		if envHasAnyKey(envFallback) || envFallback.Format == llm.FormatLocal {
			m.stored.Initialized = true
		}
	}
	return m
}

func (m *SetupManager) load() error {
	raw, err := os.ReadFile(m.path)
	if err != nil {
		return err
	}
	var s StoredSetup
	if err := json.Unmarshal(raw, &s); err != nil {
		return err
	}
	m.stored = s
	return nil
}

func (m *SetupManager) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(m.path), 0o700); err != nil {
		return err
	}
	m.stored.UpdatedAt = time.Now().UTC()
	data, err := json.MarshalIndent(m.stored, "", "  ")
	if err != nil {
		return err
	}
	tmp := m.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path)
}

func maskKey(key string) string {
	k := strings.TrimSpace(key)
	if k == "" {
		return ""
	}
	if len(k) <= 8 {
		return "••••"
	}
	return k[:4] + "••••" + k[len(k)-4:]
}

func envHasAnyKey(cfg StoredModelConfig) bool {
	if strings.TrimSpace(cfg.APIKey) != "" {
		return true
	}
	for _, name := range []string{"LITTLY_API_KEY", "DEEPSEEK_API_KEY", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY"} {
		if strings.TrimSpace(os.Getenv(name)) != "" {
			return true
		}
	}
	return false
}

func effectiveModelConfig(fallback, stored StoredModelConfig) StoredModelConfig {
	out := fallback
	if out.Format == "" {
		out.Format = llm.FormatOpenAI
	}
	if out.Model == "" {
		out.Model = "deepseek-flash"
	}
	if out.Thinking == "" {
		out.Thinking = "enabled"
	}
	if out.ReasoningEffort == "" {
		out.ReasoningEffort = "high"
	}
	if out.Stream == "" {
		out.Stream = "auto"
	}
	if out.TimeoutSeconds <= 0 {
		out.TimeoutSeconds = 90
	}
	if stored.Format != "" {
		out.Format = stored.Format
	}
	if stored.BaseURL != "" {
		out.BaseURL = stored.BaseURL
	}
	if stored.Model != "" {
		out.Model = stored.Model
	}
	if stored.APIKey != "" {
		out.APIKey = stored.APIKey
	}
	if stored.Thinking != "" {
		out.Thinking = stored.Thinking
	}
	if stored.ReasoningEffort != "" {
		out.ReasoningEffort = stored.ReasoningEffort
	}
	if stored.Stream != "" {
		out.Stream = stored.Stream
	}
	if stored.TimeoutSeconds > 0 {
		out.TimeoutSeconds = stored.TimeoutSeconds
	}
	return out
}

func canonicalRuntimeModel(cfg StoredModelConfig) StoredModelConfig {
	if strings.TrimSpace(cfg.BaseURL) == "" {
		cfg.BaseURL = llm.DefaultBaseURL(cfg.Format)
	}
	return cfg
}

func (m *SetupManager) effectiveMainLocked() StoredModelConfig {
	return effectiveModelConfig(m.envFallback, m.stored.MainModel)
}

func toPublicModel(stored StoredModelConfig, effective StoredModelConfig) PublicModelConfig {
	source := "none"
	masked := ""
	hasKey := false
	if strings.TrimSpace(stored.APIKey) != "" {
		source = "saved"
		masked = maskKey(stored.APIKey)
		hasKey = true
	} else if envHasAnyKey(effective) {
		source = "env"
		masked = "环境变量已配置"
		hasKey = true
	}
	base := strings.TrimSpace(effective.BaseURL)
	if base == "" {
		base = llm.DefaultBaseURL(effective.Format)
	}
	return PublicModelConfig{
		Format:          effective.Format,
		BaseURL:         base,
		Model:           effective.Model,
		HasAPIKey:       hasKey,
		APIKeySource:    source,
		APIKeyMasked:    masked,
		Thinking:        effective.Thinking,
		ReasoningEffort: effective.ReasoningEffort,
		Stream:          effective.Stream,
		TimeoutSeconds:  effective.TimeoutSeconds,
	}
}

func (m *SetupManager) Status() SetupStatusResponse {
	m.mu.Lock()
	defer m.mu.Unlock()

	eff := m.effectiveMainLocked()
	pubMain := toPublicModel(m.stored.MainModel, eff)
	var pubGrowth *PublicModelConfig
	if m.stored.GrowthModel != nil && strings.TrimSpace(m.stored.GrowthModel.Model) != "" {
		g := *m.stored.GrowthModel
		if g.Format == "" {
			g.Format = eff.Format
		}
		pg := toPublicModel(g, g)
		pubGrowth = &pg
	}

	rtChecks := m.runtimeChecksLocked()
	rtHealthy := true
	for _, c := range rtChecks {
		if c.Status == "failed" {
			rtHealthy = false
		}
	}

	modelConfigured := pubMain.Model != "" && (pubMain.HasAPIKey || pubMain.Format == llm.FormatLocal)
	verificationStale := m.stored.VerificationStale
	testMatchesCurrentConfig := m.stored.LastTest != nil && m.stored.LastTest.OK && m.stored.LastTest.ModelConfigVersion == m.stored.ConfigVersion
	legacyVerifiedInitializedInstall := m.stored.Initialized && modelConfigured && m.stored.LastTest == nil && !verificationStale
	modelVerified := !verificationStale && (testMatchesCurrentConfig || legacyVerifiedInitializedInstall)
	canComplete := rtHealthy && modelConfigured && modelVerified

	state := "uninitialized"
	if m.stored.Initialized {
		if rtHealthy && modelConfigured {
			state = "ready"
		} else {
			state = "degraded"
		}
	} else if modelConfigured || m.stored.LastTest != nil {
		state = "in_progress"
	}

	checklist := []SetupChecklistItem{
		{
			ID:     "runtime",
			Title:  "本地数据",
			Level:  "required",
			Status: boolStatus(rtHealthy, "done", "failed"),
			Detail: "本地数据已准备好",
		},
		{
			ID:     "main_model",
			Title:  "主语言模型配置",
			Level:  "required",
			Status: boolStatus(modelConfigured, "done", "pending"),
			Detail: fmt.Sprintf("当前模型：%s", pubMain.Model),
		},
		{
			ID:     "connection_test",
			Title:  "模型连接与响应验证",
			Level:  "required",
			Status: testChecklistStatus(m.stored.LastTest, modelVerified, verificationStale),
			Detail: testChecklistDetail(m.stored.LastTest, modelVerified, verificationStale),
		},
		{
			ID:     "growth_model",
			Title:  "后台成长模型（可选）",
			Level:  "optional",
			Status: boolStatus(pubGrowth != nil, "done", "pending"),
			Detail: "未单独配置时使用主模型",
		},
	}

	return SetupStatusResponse{
		State:             state,
		Initialized:       m.stored.Initialized,
		CanComplete:       canComplete,
		VerificationStale: verificationStale,
		MainModel:         pubMain,
		GrowthModel:       pubGrowth,
		Providers:         SupportedProviderDescriptors(),
		RuntimeChecks:     rtChecks,
		Checklist:         checklist,
		LastTest:          m.stored.LastTest,
	}
}

func boolStatus(ok bool, yes, no string) string {
	if ok {
		return yes
	}
	return no
}

func testChecklistStatus(rep *SetupTestReport, verified bool, stale bool) string {
	if stale {
		return "pending"
	}
	if rep != nil {
		if rep.OK {
			return "done"
		}
		return "failed"
	}
	if verified {
		return "done"
	}
	return "pending"
}

func testChecklistDetail(rep *SetupTestReport, verified bool, stale bool) string {
	if stale {
		return "模型配置已修改，需要重新验证"
	}
	if rep != nil {
		return rep.Summary
	}
	if verified {
		return "连接可用"
	}
	return "保存后测试连接"
}

func (m *SetupManager) runtimeChecksLocked() []SetupCheckItem {
	rt := m.runtime
	checks := []SetupCheckItem{
		{
			ID:     "event_store",
			Label:  "本地记忆",
			Status: boolStatus(rt != nil && rt.Events != nil, "passed", "failed"),
			Detail: "已连接",
		},
		{
			ID:     "projections",
			Label:  "记忆与目标",
			Status: boolStatus(rt != nil && rt.Projections != nil, "passed", "failed"),
			Detail: "已准备好",
		},
		{
			ID:     "persona_social",
			Label:  "自我与关系",
			Status: boolStatus(rt != nil && rt.Persona != nil && rt.Social != nil, "passed", "failed"),
			Detail: "已准备好",
		},
		{
			ID:     "trace_store",
			Label:  "诊断记录",
			Status: boolStatus(rt != nil && rt.TraceStore != nil, "passed", "failed"),
			Detail: "已准备好",
		},
	}
	return checks
}

type setupConfigRequest struct {
	MainModel struct {
		Format          string `json:"format"`
		BaseURL         string `json:"base_url"`
		Model           string `json:"model"`
		APIKey          string `json:"api_key"`
		ClearAPIKey     bool   `json:"clear_api_key"`
		Thinking        string `json:"thinking"`
		ReasoningEffort string `json:"reasoning_effort"`
		Stream          string `json:"stream"`
		TimeoutSeconds  int    `json:"timeout_seconds"`
	} `json:"main_model"`
	GrowthModel *struct {
		Enabled     bool   `json:"enabled"`
		Format      string `json:"format"`
		BaseURL     string `json:"base_url"`
		Model       string `json:"model"`
		APIKey      string `json:"api_key"`
		ClearAPIKey bool   `json:"clear_api_key"`
	} `json:"growth_model,omitempty"`
}

func (m *SetupManager) SaveConfig(req setupConfigRequest) (SetupStatusResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	normFmt, err := llm.NormalizeFormat(req.MainModel.Format)
	if err != nil {
		return SetupStatusResponse{}, err
	}
	modelName := strings.TrimSpace(req.MainModel.Model)
	if modelName == "" {
		return SetupStatusResponse{}, errors.New("请填写 Model ID")
	}

	next := m.stored.MainModel
	next.Format = normFmt
	next.BaseURL = strings.TrimSpace(req.MainModel.BaseURL)
	next.Model = modelName
	if req.MainModel.ClearAPIKey {
		next.APIKey = ""
	} else if strings.TrimSpace(req.MainModel.APIKey) != "" {
		next.APIKey = strings.TrimSpace(req.MainModel.APIKey)
	}
	if strings.TrimSpace(req.MainModel.Thinking) != "" {
		next.Thinking = strings.TrimSpace(req.MainModel.Thinking)
	}
	if strings.TrimSpace(req.MainModel.ReasoningEffort) != "" {
		next.ReasoningEffort = strings.TrimSpace(req.MainModel.ReasoningEffort)
	}
	if strings.TrimSpace(req.MainModel.Stream) != "" {
		next.Stream = strings.TrimSpace(req.MainModel.Stream)
	}
	if req.MainModel.TimeoutSeconds > 0 {
		next.TimeoutSeconds = req.MainModel.TimeoutSeconds
	}
	// Validate and stage the whole config before mutating the live manager.
	// A bad growth-model field or a filesystem failure must not leave a half-save
	// visible in memory while the durable setup.json still contains the old one.
	staged := m.stored
	staged.MainModel = next

	if req.GrowthModel != nil {
		if !req.GrowthModel.Enabled || strings.TrimSpace(req.GrowthModel.Model) == "" {
			staged.GrowthModel = nil
		} else {
			gf, err := llm.NormalizeFormat(req.GrowthModel.Format)
			if err != nil {
				return SetupStatusResponse{}, err
			}
			var existing StoredModelConfig
			if m.stored.GrowthModel != nil {
				existing = *m.stored.GrowthModel
			}
			existing.Format = gf
			existing.BaseURL = strings.TrimSpace(req.GrowthModel.BaseURL)
			existing.Model = strings.TrimSpace(req.GrowthModel.Model)
			if req.GrowthModel.ClearAPIKey {
				existing.APIKey = ""
			} else if strings.TrimSpace(req.GrowthModel.APIKey) != "" {
				existing.APIKey = strings.TrimSpace(req.GrowthModel.APIKey)
			}
			staged.GrowthModel = &existing
		}
	}

	currentMain := canonicalRuntimeModel(effectiveModelConfig(m.envFallback, m.stored.MainModel))
	stagedMain := canonicalRuntimeModel(effectiveModelConfig(m.envFallback, staged.MainModel))
	currentGrowth := runtimeGrowthConfig(currentMain, m.stored.GrowthModel)
	stagedGrowth := runtimeGrowthConfig(stagedMain, staged.GrowthModel)
	if stagedMain != currentMain || !sameGrowthConfig(stagedGrowth, currentGrowth) {
		// Only a material edit invalidates the old proof. Re-saving identical
		// values must not erase a successful verification report.
		staged.ConfigVersion++
		staged.VerificationStale = true
		staged.LastTest = nil
	}
	previous := m.stored
	m.stored = staged
	if err := m.saveLocked(); err != nil {
		m.stored = previous
		return SetupStatusResponse{}, err
	}

	// Hot-swap runtime models if buildable
	_ = m.applyModelsLocked()
	return m.statusUnlocked(), nil
}

func (m *SetupManager) statusUnlocked() SetupStatusResponse {
	m.mu.Unlock()
	defer m.mu.Lock()
	return m.Status()
}

func (m *SetupManager) buildBrainConfig(cfg StoredModelConfig) config.Brain {
	timeout := cfg.TimeoutSeconds
	if timeout <= 0 {
		timeout = 90
	}
	return config.Brain{
		Format:          cfg.Format,
		BaseURL:         cfg.BaseURL,
		Model:           cfg.Model,
		APIKey:          cfg.APIKey,
		TimeoutSeconds:  timeout,
		Thinking:        cfg.Thinking,
		ReasoningEffort: cfg.ReasoningEffort,
		Stream:          cfg.Stream,
	}
}

func runtimeGrowthConfig(main StoredModelConfig, growth *StoredModelConfig) *StoredModelConfig {
	if growth == nil || strings.TrimSpace(growth.Model) == "" {
		return nil
	}
	out := effectiveGrowthConfig(main, *growth)
	out = canonicalRuntimeModel(out)
	return &out
}

func sameGrowthConfig(a, b *StoredModelConfig) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func normalizedEndpoint(cfg StoredModelConfig) string {
	cfg = canonicalRuntimeModel(cfg)
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(cfg.BaseURL)), "/")
}

func sameModelEndpoint(a, b StoredModelConfig) bool {
	return a.Format == b.Format && normalizedEndpoint(a) == normalizedEndpoint(b)
}

// effectiveGrowthConfig keeps the optional Growth role simple without letting
// credentials wander across providers: blank connection fields may inherit the
// main connection only when the effective endpoint is the same. A Growth model
// pointing at another provider must use its own explicitly saved key.
func effectiveGrowthConfig(main StoredModelConfig, growth StoredModelConfig) StoredModelConfig {
	out := growth
	if strings.TrimSpace(out.Format) == "" {
		out.Format = main.Format
	}
	if strings.TrimSpace(out.BaseURL) == "" && out.Format == main.Format {
		out.BaseURL = main.BaseURL
	}
	if strings.TrimSpace(out.APIKey) == "" && sameModelEndpoint(main, out) {
		out.APIKey = main.APIKey
	}
	return out
}

func (m *SetupManager) buildGrowthBrainConfig(main StoredModelConfig, growth StoredModelConfig) config.Brain {
	out := m.buildBrainConfig(growth)
	if strings.TrimSpace(out.APIKey) == "" && !sameModelEndpoint(main, growth) {
		// A generic process key belongs to the main endpoint unless the operator
		// explicitly scoped it to Growth. Never let it leak to another provider.
		out.APIKey = strings.TrimSpace(os.Getenv("LITTLY_GROWTH_API_KEY"))
		out.DisableEnvAPIKeyFallback = true
	}
	return out
}

func (m *SetupManager) applyGrowthLocked(eff StoredModelConfig, fallback brain.ChatModel) {
	if m.growthSwap == nil {
		return
	}
	if m.stored.GrowthModel != nil && strings.TrimSpace(m.stored.GrowthModel.Model) != "" {
		gc, err := llm.New(m.buildGrowthBrainConfig(eff, effectiveGrowthConfig(eff, *m.stored.GrowthModel)))
		if err == nil {
			m.growthSwap.Swap(LLMAdapter{Client: gc})
		} else {
			m.growthSwap.Swap(nil)
		}
		return
	}
	m.growthSwap.Swap(fallback)
}

func (m *SetupManager) applyModelsLocked() error {
	eff := m.effectiveMainLocked()
	client, err := llm.New(m.buildBrainConfig(eff))
	if err != nil {
		// Never leave a previous main client alive with a key the owner just
		// deleted or an endpoint that no longer matches durable configuration.
		// Independent Growth credentials are still evaluated on their own.
		if m.mainSwap != nil {
			m.mainSwap.Swap(nil)
		}
		m.applyGrowthLocked(eff, nil)
		return err
	}
	// Keep the swappable seam untraced. Runtime calls already pass through the
	// outer tracing wrapper, and setup-time identity compilation deliberately
	// must not persist raw first-run identity text in reasoning traces.
	var adapter brain.ChatModel = LLMAdapter{Client: client}
	if m.mainSwap != nil {
		m.mainSwap.Swap(adapter)
	}
	m.applyGrowthLocked(eff, adapter)
	return nil
}

func sanitizeError(err error, secret string) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if s := strings.TrimSpace(secret); s != "" && len(s) >= 6 {
		msg = strings.ReplaceAll(msg, s, "[REDACTED]")
	}
	return msg
}

func classifyTestError(err error, secret string) (code string, friendly string) {
	raw := sanitizeError(err, secret)
	low := strings.ToLower(raw)
	switch {
	case errors.Is(err, llm.ErrMissingKey) || strings.Contains(low, "missing") && strings.Contains(low, "key"):
		return "missing_api_key", "缺少 API Key，请填写有效的密钥后再测试。"
	case strings.Contains(low, "401") || strings.Contains(low, "403") || strings.Contains(low, "unauthorized") || strings.Contains(low, "invalid_api_key") || strings.Contains(low, "authentication"):
		return "invalid_api_key", "API Key 无效或没有访问权限（401/403），请检查密钥是否正确。"
	case strings.Contains(low, "404") || strings.Contains(low, "model_not_found") || strings.Contains(low, "does not exist"):
		return "model_not_found", "指定的 Model ID 不存在或当前账号无权调用（404）。"
	case strings.Contains(low, "deadline exceeded") || strings.Contains(low, "timeout"):
		return "timeout", "连接或模型响应超时，请检查网络或 Endpoint 是否可达。"
	case strings.Contains(low, "no such host") || strings.Contains(low, "connection refused") || strings.Contains(low, "dial tcp"):
		return "endpoint_unreachable", "无法连接到指定的 API Endpoint，请核对 Base URL 与网络环境。"
	default:
		return "provider_error", fmt.Sprintf("模型调用失败：%s", raw)
	}
}

func (m *SetupManager) TestConnection(ctx context.Context, verifyTools bool) SetupTestReport {
	m.mu.Lock()
	eff := m.effectiveMainLocked()
	configVersion := m.stored.ConfigVersion
	var growthCfg *StoredModelConfig
	if m.stored.GrowthModel != nil && strings.TrimSpace(m.stored.GrowthModel.Model) != "" {
		growth := effectiveGrowthConfig(eff, *m.stored.GrowthModel)
		growthCfg = &growth
	}
	m.mu.Unlock()

	checks := make([]SetupCheckItem, 0, 4)
	finishTest := func(rep SetupTestReport) SetupTestReport {
		rep.ModelConfigVersion = configVersion
		return m.recordTest(rep)
	}

	// Step 1: Validate fields
	normFmt, err := llm.NormalizeFormat(eff.Format)
	if err != nil || strings.TrimSpace(eff.Model) == "" {
		checks = append(checks, SetupCheckItem{
			ID: "fields", Label: "配置检查", Status: "failed",
			Detail: "请填写模型名称",
		})
		return finishTest(SetupTestReport{
			OK: false, TestedAt: time.Now().UTC(), ErrorCode: "invalid_fields",
			Summary: "配置字段不完整", Checks: checks,
		})
	}
	checks = append(checks, SetupCheckItem{
		ID: "fields", Label: "配置检查", Status: "passed",
		Detail: fmt.Sprintf("模型：%s", eff.Model),
	})

	// Step 2: Client initialization & API key presence
	bcfg := m.buildBrainConfig(eff)
	bcfg.TimeoutSeconds = 25
	client, err := llm.New(bcfg)
	if err != nil {
		code, friendly := classifyTestError(err, eff.APIKey)
		checks = append(checks, SetupCheckItem{
			ID: "client", Label: "连接准备", Status: "failed", Detail: friendly,
		})
		return finishTest(SetupTestReport{
			OK: false, TestedAt: time.Now().UTC(), ErrorCode: code,
			Summary: friendly, Checks: checks,
		})
	}
	checks = append(checks, SetupCheckItem{
		ID: "client", Label: "连接准备", Status: "passed",
		Detail: "连接配置有效",
	})

	// Step 3: Real minimal text generation ping
	testCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	start := time.Now()
	resp, err := client.Chat(testCtx, llm.Request{
		Messages: []llm.Message{
			{Role: llm.RoleSystem, Content: "Reply with OK only."},
			{Role: llm.RoleUser, Content: "ping"},
		},
		MaxTokens: 24,
	})
	dur := time.Since(start).Milliseconds()
	if err != nil {
		code, friendly := classifyTestError(err, eff.APIKey)
		checks = append(checks, SetupCheckItem{
			ID: "text_generation", Label: "对话响应", Status: "failed",
			Detail: friendly, Duration: dur,
		})
		return finishTest(SetupTestReport{
			OK: false, TestedAt: time.Now().UTC(), ErrorCode: code,
			Summary: friendly, Checks: checks,
		})
	}
	if strings.TrimSpace(resp.Content) == "" && strings.TrimSpace(resp.ReasoningContent) == "" {
		checks = append(checks, SetupCheckItem{
			ID: "text_generation", Label: "对话响应", Status: "failed",
			Detail: "模型没有返回内容", Duration: dur,
		})
		return finishTest(SetupTestReport{
			OK: false, TestedAt: time.Now().UTC(), ErrorCode: "empty_response",
			Summary: "模型返回了空内容", Checks: checks,
		})
	}
	checks = append(checks, SetupCheckItem{
		ID: "text_generation", Label: "对话响应", Status: "passed",
		Detail: fmt.Sprintf("正常回应（%dms）", dur), Duration: dur,
	})

	if growthCfg != nil {
		gStart := time.Now()
		gbcfg := m.buildGrowthBrainConfig(eff, *growthCfg)
		gbcfg.TimeoutSeconds = 25
		growthClient, growthErr := llm.New(gbcfg)
		if growthErr == nil {
			growthCtx, growthCancel := context.WithTimeout(ctx, 25*time.Second)
			defer growthCancel()
			var growthResp llm.Response
			growthResp, growthErr = growthClient.Chat(growthCtx, llm.Request{
				Messages:  []llm.Message{{Role: llm.RoleUser, Content: "ping"}},
				MaxTokens: 24,
			})
			if growthErr == nil && strings.TrimSpace(growthResp.Content) == "" && strings.TrimSpace(growthResp.ReasoningContent) == "" {
				growthErr = errors.New("growth model returned empty response")
			}
		}
		gDur := time.Since(gStart).Milliseconds()
		if growthErr != nil {
			code, friendly := classifyTestError(growthErr, growthCfg.APIKey)
			checks = append(checks, SetupCheckItem{
				ID: "growth_generation", Label: "后台成长模型", Status: "failed",
				Detail: friendly, Duration: gDur,
			})
			return finishTest(SetupTestReport{
				OK: false, TestedAt: time.Now().UTC(), ErrorCode: code,
				Summary: "主模型可用，但 Growth 模型检查失败：" + friendly,
				Checks:  checks, ModelConfigVersion: configVersion,
			})
		}
		checks = append(checks, SetupCheckItem{
			ID: "growth_generation", Label: "后台成长模型", Status: "passed",
			Detail: fmt.Sprintf("正常回应（%dms）", gDur), Duration: gDur,
		})
	}

	// Step 4: Optional separate Tool Calling check (never conflated with text generation)
	if verifyTools && normFmt != llm.FormatLocal {
		tStart := time.Now()
		_, tErr := client.Chat(testCtx, llm.Request{
			Messages: []llm.Message{
				{Role: llm.RoleSystem, Content: "You may reply directly with OK."},
				{Role: llm.RoleUser, Content: "hello"},
			},
			Tools: []llm.Tool{{
				Type: "function",
				Function: llm.FunctionDef{
					Name:        "ping_tool",
					Description: "Connectivity check tool",
					Parameters:  map[string]any{"type": "object", "properties": map[string]any{}},
				},
			}},
			MaxTokens: 24,
		})
		tDur := time.Since(tStart).Milliseconds()
		if tErr != nil {
			_, friendly := classifyTestError(tErr, eff.APIKey)
			checks = append(checks, SetupCheckItem{
				ID: "tool_calling", Label: "工具使用", Status: "failed",
				Detail: "工具使用检查失败：" + friendly, Duration: tDur,
			})
		} else {
			checks = append(checks, SetupCheckItem{
				ID: "tool_calling", Label: "工具使用", Status: "passed",
				Detail: fmt.Sprintf("工具使用正常（%dms）", tDur), Duration: tDur,
			})
		}
	} else {
		checks = append(checks, SetupCheckItem{
			ID: "tool_calling", Label: "工具使用", Status: "skipped",
			Detail: "未检查",
		})
	}

	// Apply live model after successful verification
	m.mu.Lock()
	_ = m.applyModelsLocked()
	m.mu.Unlock()

	return finishTest(SetupTestReport{
		OK: true, TestedAt: time.Now().UTC(),
		Summary: "这条连接是通的。",
		Checks:  checks, ModelConfigVersion: configVersion,
	})
}

func (m *SetupManager) recordTest(rep SetupTestReport) SetupTestReport {
	m.mu.Lock()
	if rep.ModelConfigVersion < m.stored.ConfigVersion {
		// A slow test belonging to an older configuration must not overwrite the
		// proof or failure recorded for the current one.
		m.mu.Unlock()
		return rep
	}
	previous := m.stored
	m.stored.LastTest = &rep
	if rep.OK && rep.ModelConfigVersion == m.stored.ConfigVersion {
		m.stored.VerificationStale = false
	}
	if err := m.saveLocked(); err != nil {
		m.stored = previous
	}
	m.mu.Unlock()
	return rep
}

// ensureConsoleOwnerBinding records the explicit first-run setup completer as
// the verified owner of the local web console. This is console initialization
// evidence, not a relationship judgment formed by Littly; it lets the first
// party UI use a stable external console identity without silently treating
// every caller who types "owner" as the owner.
func (m *SetupManager) ensureConsoleOwnerBinding(ctx context.Context) error {
	if m == nil || m.runtime == nil || m.runtime.Social == nil {
		return nil
	}
	instanceID := m.runtime.ConversationInstanceID()
	now := m.runtime.Clock.Now()
	if _, found, err := m.runtime.Social.Person(ctx, instanceID, "owner"); err != nil {
		return err
	} else if !found {
		if err := m.runtime.Social.PutPerson(ctx, social.Person{
			ID: "owner", InstanceID: instanceID, DisplayName: "Owner", Tier: social.TierAcquaintance,
			Relationship: "owner", CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			return err
		}
	}
	externalID := "local-console-owner"
	if existing, found, err := m.runtime.Social.AccountByExternal(ctx, instanceID, "web", externalID); err != nil {
		return err
	} else if found && existing.PersonID != "owner" {
		return fmt.Errorf("local console owner identity is already bound to another person")
	}
	return m.runtime.Social.BindAccount(ctx, social.ChannelAccount{
		ID: stableAPIID("account", "web\x00"+externalID), InstanceID: instanceID, PersonID: "owner",
		Channel: "web", ExternalID: externalID, ConversationID: "local", Verified: true,
		CreatedAt: now, UpdatedAt: now,
	})
}

func (m *SetupManager) ensureDefaultIdentityProfile(ctx context.Context) error {
	if m == nil || m.runtime == nil || m.runtime.Persona == nil {
		return nil
	}
	instanceID := m.runtime.ConversationInstanceID()
	if _, found, err := m.runtime.Persona.IdentityProfile(ctx, instanceID); err != nil {
		return err
	} else if found {
		return nil
	}
	return m.runtime.Persona.PutIdentityProfile(ctx, persona.DefaultIdentityProfile(instanceID, m.runtime.Clock.Now()))
}

func (m *SetupManager) Complete(ctx context.Context) (SetupStatusResponse, error) {
	status := m.Status()
	if !status.CanComplete {
		return status, errors.New("尚有必需项未完成验证，请先配置模型并通过连接测试")
	}
	m.mu.Lock()
	firstRun := !m.stored.Initialized
	if firstRun {
		if err := m.ensureDefaultIdentityProfile(ctx); err != nil {
			m.mu.Unlock()
			return status, err
		}
		if err := m.ensureDefaultIdentitySeed(ctx); err != nil {
			m.mu.Unlock()
			return status, err
		}
		if err := m.ensureConsoleOwnerBinding(ctx); err != nil {
			m.mu.Unlock()
			return status, err
		}
	}
	if err := m.applyModelsLocked(); err != nil {
		m.mu.Unlock()
		return status, err
	}
	previous := m.stored
	m.stored.Initialized = true
	if err := m.saveLocked(); err != nil {
		m.stored = previous
		m.mu.Unlock()
		return status, err
	}
	m.mu.Unlock()
	return m.Status(), nil
}

// HTTP handlers wired into API

func (a *API) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	if a.setup == nil {
		writeJSON(w, http.StatusOK, SetupStatusResponse{
			State:       "ready",
			Initialized: true,
			CanComplete: true,
			Providers:   SupportedProviderDescriptors(),
		})
		return
	}
	writeJSON(w, http.StatusOK, a.setup.Status())
}

func (a *API) handleSetupConfig(w http.ResponseWriter, r *http.Request) {
	if a.setup == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "setup manager not configured"})
		return
	}
	var req setupConfigRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
		return
	}
	status, err := a.setup.SaveConfig(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, status)
}

func (a *API) handleSetupTest(w http.ResponseWriter, r *http.Request) {
	if a.setup == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "setup manager not configured"})
		return
	}
	var req struct {
		VerifyTools bool `json:"verify_tools"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	rep := a.setup.TestConnection(r.Context(), req.VerifyTools)
	writeJSON(w, http.StatusOK, rep)
}

type setupCompleteResponse struct {
	SetupStatusResponse
	OwnerToken string `json:"owner_token,omitempty"`
}

func (a *API) handleSetupComplete(w http.ResponseWriter, r *http.Request) {
	if a.setup == nil {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": "setup manager not configured"})
		return
	}
	bootstrapToken := ""
	if a.ownerTokenValue() == "" && a.ownerTokenStore != nil {
		token, err := a.ownerTokenStore.Ensure()
		if err != nil {
			writeError(w, http.StatusInternalServerError, "owner token bootstrap failed")
			return
		}
		bootstrapToken = token
	}
	status, err := a.setup.Complete(r.Context())
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if bootstrapToken != "" {
		a.setOwnerToken(bootstrapToken)
		writeJSON(w, http.StatusOK, setupCompleteResponse{SetupStatusResponse: status, OwnerToken: bootstrapToken})
		return
	}
	writeJSON(w, http.StatusOK, status)
}
