package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/felinics/memoh/internal/models"
	sdk "github.com/felinics/twilight/sdk"
)

// SemanticMemoryConfig is deliberately independent of chat credentials and model.
// An empty Model disables external embedding requests.
type SemanticMemoryConfig struct {
	Provider  string
	BaseURL   string
	Model     string
	APIKeyEnv string
}
type semanticVector struct {
	Values []float64 `json:"values"`
}

func semanticCacheKey(cfg SemanticMemoryConfig, m store.Memory) string {
	raw, _ := json.Marshal([]string{cfg.Provider, cfg.BaseURL, cfg.Model, m.ID, m.Title, m.Body, m.Emotion})
	digest := sha256.Sum256(raw)
	return fmt.Sprintf("memory_vector:%x", digest)
}
func semanticValues(value any) []float64 {
	var out semanticVector
	raw, _ := json.Marshal(value)
	_ = json.Unmarshal(raw, &out)
	return out.Values
}
func cosineSimilarity(a, b []float64) (float64, bool) {
	if len(a) == 0 || len(a) != len(b) {
		return 0, false
	}
	var dot, aa, bb float64
	for i, x := range a {
		y := b[i]
		if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
			return 0, false
		}
		dot += x * y
		aa += x * x
		bb += y * y
	}
	if aa == 0 || bb == 0 {
		return 0, false
	}
	v := dot / math.Sqrt(aa*bb)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return math.Max(-1, math.Min(1, v)), true
}

func embedWithConfig(ctx context.Context, text string, cfg SemanticMemoryConfig) ([]float64, error) {
	if strings.TrimSpace(cfg.Model) == "" {
		return nil, fmt.Errorf("embedding disabled")
	}
	model := models.NewSDKEmbeddingModel(cfg.Provider, cfg.BaseURL, os.Getenv(cfg.APIKeyEnv), cfg.Model, 10*time.Second, nil)
	client := sdk.NewClient()
	return client.Embed(ctx, text, sdk.WithEmbeddingModel(model))
}

func (s *Service) embed(ctx context.Context, text string) ([]float64, error) {
	if s.embedText != nil {
		return s.embedText(ctx, text)
	}
	cfg := s.Config().Memory
	return embedWithConfig(ctx, text, SemanticMemoryConfig{Provider: cfg.EmbeddingProvider, BaseURL: cfg.EmbeddingBaseURL, Model: cfg.EmbeddingModel, APIKeyEnv: cfg.EmbeddingAPIKeyEnv})
}

// retrieveMemoriesSemantic unifies lexical, cached-vector and recency signals.
// It never embeds cold memories in a chat turn: background workers fill vectors.
func (s *Service) retrieveMemoriesSemantic(ctx context.Context, query, viewer string, limit int, cfg SemanticMemoryConfig) ([]store.Memory, error) {
	return s.retrieveMemoriesSemanticScoped(ctx, query, viewerFromString(viewer), limit, cfg)
}

func (s *Service) retrieveMemoriesSemanticScoped(ctx context.Context, query string, viewer Viewer, limit int, cfg SemanticMemoryConfig) ([]store.Memory, error) {
	if limit <= 0 {
		limit = s.Config().Memory.RetrievalTopK
	}
	if limit <= 0 {
		limit = 8
	}
	if limit > 200 {
		limit = 200
	}
	hits := s.collectMemoryCandidates(query, viewer, true)
	if strings.TrimSpace(cfg.Model) == "" || strings.TrimSpace(query) == "" || len(hits) == 0 {
		return finalizeMemoryHits(hits, limit, s.Config().Memory.RetrievalChars), nil
	}
	timeoutCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	queryVector, err := embedWithConfig(timeoutCtx, query, cfg)
	if err != nil {
		if ctx.Err() != nil {
			return finalizeMemoryHits(hits, limit, s.Config().Memory.RetrievalChars), ctx.Err()
		}
		return finalizeMemoryHits(hits, limit, s.Config().Memory.RetrievalChars), nil
	}
	if _, ok := cosineSimilarity(queryVector, queryVector); !ok {
		return finalizeMemoryHits(hits, limit, s.Config().Memory.RetrievalChars), nil
	}
	snapshot := s.st.Snapshot()
	vecRank := map[string]int{}
	type vecHit struct {
		id    string
		score float64
	}
	var vectors []vecHit
	for _, hit := range hits {
		vector := semanticValues(snapshot.Meta[semanticCacheKey(cfg, hit.Memory)])
		if len(vector) == 0 {
			continue
		}
		similarity, ok := cosineSimilarity(queryVector, vector)
		if !ok || similarity < 0.2 {
			continue
		}
		vectors = append(vectors, vecHit{hit.Memory.ID, similarity})
	}
	sort.SliceStable(vectors, func(i, j int) bool { return vectors[i].score > vectors[j].score })
	for i, v := range vectors {
		vecRank[v.id] = i + 1
	}
	// RRF over the lexical ranking (from collectMemoryHits) and semantic ranking.
	maxRRF := 0.0
	rrf := map[string]float64{}
	for i, hit := range hits {
		score := 1.0 / float64(60+i+1)
		if rank, ok := vecRank[hit.Memory.ID]; ok {
			score += 1.0 / float64(60+rank)
		}
		rrf[hit.Memory.ID] = score
		if score > maxRRF {
			maxRRF = score
		}
	}
	reranked := make([]memoryHit, 0, len(hits))
	for _, hit := range hits {
		_, semanticHit := vecRank[hit.Memory.ID]
		if hit.Rel == 0 && !semanticHit {
			continue
		}
		rel := 0.0
		if maxRRF > 0 {
			rel = rrf[hit.Memory.ID] / maxRRF
		}
		hit.Score = 0.55*rel + 0.25*hit.Imp + 0.20*hit.Rec
		reranked = append(reranked, hit)
	}
	sort.SliceStable(reranked, func(i, j int) bool {
		if reranked[i].Score == reranked[j].Score {
			return reranked[i].Memory.ID < reranked[j].Memory.ID
		}
		return reranked[i].Score > reranked[j].Score
	})
	// Recheck live visibility and content after the external request.
	live := s.st.Snapshot()
	allowed := map[string]store.Memory{}
	for _, m := range live.Memories {
		if viewer.Allows(m) {
			allowed[m.ID] = m
		}
	}
	stable := make([]memoryHit, 0, len(reranked))
	for _, hit := range reranked {
		if m, ok := allowed[hit.Memory.ID]; ok && semanticCacheKey(cfg, m) == semanticCacheKey(cfg, hit.Memory) {
			hit.Memory = m
			stable = append(stable, hit)
		}
	}
	return finalizeMemoryHits(stable, limit, s.Config().Memory.RetrievalChars), nil
}

// embedPendingBatch backfills cold vectors in bounded batches with a durable
// checkpoint. Chat never waits for this.
func (s *Service) embedPendingBatch(ctx context.Context) (int, error) {
	cfg := s.Config().Memory
	if strings.TrimSpace(cfg.EmbeddingModel) == "" {
		return 0, nil
	}
	semanticCfg := SemanticMemoryConfig{Provider: cfg.EmbeddingProvider, BaseURL: cfg.EmbeddingBaseURL, Model: cfg.EmbeddingModel, APIKeyEnv: cfg.EmbeddingAPIKeyEnv}
	snapshot := s.st.Snapshot()
	var pending []store.Memory
	for _, m := range snapshot.Memories {
		if !memoryActive(m) {
			continue
		}
		// Never send her private drawer or another contact's relationship
		// details to an external embedding provider. Those stay lexical.
		if m.Visibility == "private" || (m.Visibility == "relationship" && m.VisibilityPeopleID != OwnerID) {
			continue
		}
		if len(semanticValues(snapshot.Meta[semanticCacheKey(semanticCfg, m)])) > 0 {
			continue
		}
		pending = append(pending, m)
	}
	sort.Slice(pending, func(i, j int) bool { return pending[i].RecordTime.Before(pending[j].RecordTime) })
	limit := cfg.EmbeddingBatch
	if limit <= 0 {
		limit = 16
	}
	if len(pending) > limit {
		pending = pending[:limit]
	}
	vectors := map[string]semanticVector{}
	lastErr := ""
	for _, m := range pending {
		if err := ctx.Err(); err != nil {
			return len(vectors), err
		}
		text := m.Title + "\n" + m.Body + "\n" + m.Emotion
		if len([]rune(text)) > 16000 {
			continue
		}
		vector, err := s.embed(ctx, text)
		if err != nil {
			lastErr = err.Error()
			break
		}
		if _, ok := cosineSimilarity(vector, vector); !ok {
			lastErr = "invalid embedding"
			break
		}
		vectors[semanticCacheKey(semanticCfg, m)] = semanticVector{Values: vector}
	}
	if len(vectors) == 0 && lastErr == "" {
		return 0, nil
	}
	err := s.st.Mutate(func(st *store.State) error {
		valid := map[string]bool{}
		for _, m := range st.Memories {
			if memoryActive(m) {
				valid[semanticCacheKey(semanticCfg, m)] = true
			}
		}
		for key := range st.Meta {
			if strings.HasPrefix(key, "memory_vector:") && !valid[key] {
				delete(st.Meta, key)
			}
		}
		for key, vector := range vectors {
			if valid[key] {
				st.Meta[key] = vector
			}
		}
		if st.Meta == nil {
			st.Meta = map[string]any{}
		}
		st.Meta["embedding.last_attempt"] = nowUTC()
		st.Meta["embedding.last_error"] = lastErr
		st.Meta["embedding.pending_estimate"] = maxInt(0, len(pending)-len(vectors))
		return nil
	})
	return len(vectors), err
}

func (s *Service) maybeEmbedBackground() {
	cfg := s.Config().Memory
	if strings.TrimSpace(cfg.EmbeddingModel) == "" {
		return
	}
	s.mu.Lock()
	if s.embedRunning {
		s.mu.Unlock()
		return
	}
	interval := time.Duration(cfg.EmbeddingSeconds) * time.Second
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	if !s.lastEmbedAt.IsZero() && time.Since(s.lastEmbedAt) < interval {
		s.mu.Unlock()
		return
	}
	s.embedRunning = true
	s.lastEmbedAt = time.Now()
	s.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer func() {
			s.mu.Lock()
			s.embedRunning = false
			s.mu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		if _, err := s.embedPendingBatch(ctx); err != nil {
			s.log.Warn("littly: embedding backfill", "err", err)
		}
	}()
}
