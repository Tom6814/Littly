package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/store"
)

func TestSemanticMemoryUsesCachedVectorsWithoutColdWork(t *testing.T) {
	s := newTestService(t)
	memories := []store.Memory{{ID: "semantic", Title: "canine", Body: "a canine companion", Visibility: "relationship", VisibilityPeopleID: "alice", PeopleIDs: []string{"alice"}}, {ID: "lexical", Title: "dog", Body: "dog reference", Visibility: "public"}, {ID: "bob", Title: "BOB_SECRET", Body: "dog confidential", Visibility: "relationship", VisibilityPeopleID: "bob"}, {ID: "private", Title: "PRIVATE_SECRET", Body: "dog private", Visibility: "private"}}
	for _, m := range memories {
		if _, err := s.addMemory(m); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var inputs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/embeddings") {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer fixture-key" {
			t.Error("configured credential missing")
		}
		var request struct {
			Model string          `json:"model"`
			Input json.RawMessage `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		var text string
		if json.Unmarshal(request.Input, &text) != nil {
			var values []string
			_ = json.Unmarshal(request.Input, &values)
			text = strings.Join(values, "\n")
		}
		mu.Lock()
		inputs = append(inputs, text)
		mu.Unlock()
		vector := []float64{1, 0}
		if strings.Contains(text, "reference") {
			vector = []float64{0, 1}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []any{map[string]any{"object": "embedding", "index": 0, "embedding": vector}}, "model": request.Model, "usage": map[string]int{"prompt_tokens": 1, "total_tokens": 1}})
	}))
	defer server.Close()
	t.Setenv("LITTLY_EMBED_FIXTURE_KEY", "fixture-key")
	cfg := SemanticMemoryConfig{Provider: "openai-completions", BaseURL: server.URL + "/v1", Model: "fixture", APIKeyEnv: "LITTLY_EMBED_FIXTURE_KEY"}
	// Vectors are produced by the background worker, not by a chat turn.
	s.st.Mutate(func(st *store.State) error {
		for _, m := range memories {
			switch m.ID {
			case "semantic":
				st.Meta[semanticCacheKey(cfg, st.Memories[indexOfMemory(st.Memories, m.ID)])] = semanticVector{Values: []float64{1, 0}}
			case "lexical":
				st.Meta[semanticCacheKey(cfg, st.Memories[indexOfMemory(st.Memories, m.ID)])] = semanticVector{Values: []float64{0, 1}}
			}
		}
		return nil
	})
	result, err := s.retrieveMemoriesSemantic(context.Background(), "dog", "alice", 10, cfg)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, m := range result {
		if m.ID == "semantic" {
			found = true
		}
		if m.ID == "bob" || m.ID == "private" {
			t.Fatal("invisible result leaked")
		}
	}
	if !found {
		t.Fatalf("semantic synonym not retrieved: %+v", result)
	}
	mu.Lock()
	first := len(inputs)
	joined := strings.Join(inputs, "|")
	mu.Unlock()
	if first != 1 {
		t.Fatalf("chat turn must embed only the query, requests=%d inputs=%s", first, joined)
	}
	if strings.Contains(joined, "SECRET") || strings.Contains(joined, "canine") {
		t.Fatal("cold document text was embedded during a chat turn")
	}
	if _, err := s.retrieveMemoriesSemantic(context.Background(), "dog", "alice", 10, cfg); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	second := len(inputs)
	mu.Unlock()
	if second != first+1 {
		t.Fatalf("each retrieval should embed only its query: %d -> %d", first, second)
	}
}

func indexOfMemory(memories []store.Memory, id string) int {
	for i := range memories {
		if memories[i].ID == id {
			return i
		}
	}
	return 0
}

func TestEmbeddingBackgroundBatchesAndSkipsPrivate(t *testing.T) {
	s := newTestService(t)
	if err := s.UpdateConfig(func(c *config.Config) {
		c.Memory.EmbeddingModel = "fixture"
		c.Memory.EmbeddingProvider = "openai-completions"
		c.Memory.EmbeddingBaseURL = "http://fixture.invalid/v1"
		c.Memory.EmbeddingBatch = 2
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		vis := "public"
		if i == 3 {
			vis = "private"
		}
		if _, err := s.addMemory(store.Memory{Title: fmt.Sprintf("m%d", i), Body: "body", Visibility: vis, EventTime: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var seen []string
	s.embedText = func(_ context.Context, text string) ([]float64, error) {
		mu.Lock()
		seen = append(seen, text)
		mu.Unlock()
		return []float64{1, 0}, nil
	}
	n, err := s.embedPendingBatch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("first batch = %d, want 2", n)
	}
	n, err = s.embedPendingBatch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("second batch = %d, want 1", n)
	}
	mu.Lock()
	joined := strings.Join(seen, "|")
	mu.Unlock()
	if strings.Contains(joined, "m3") {
		t.Fatal("private memory sent to external embedding provider")
	}
	if n, _ := s.embedPendingBatch(context.Background()); n != 0 {
		t.Fatalf("checkpoint did not skip embedded rows: %d", n)
	}
}

func TestSemanticMemoryProviderFailureFallsBack(t *testing.T) {
	s := newTestService(t)
	if _, err := s.addMemory(store.Memory{Title: "dog", Body: "lexical result", Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "provider private diagnostic", http.StatusServiceUnavailable)
	}))
	defer server.Close()
	got, err := s.retrieveMemoriesSemantic(context.Background(), "dog", "alice", 5, SemanticMemoryConfig{BaseURL: server.URL, Model: "fixture"})
	if err != nil || len(got) != 1 {
		t.Fatalf("fallback failed %+v %v", got, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.retrieveMemoriesSemantic(ctx, "dog", "alice", 5, SemanticMemoryConfig{BaseURL: server.URL, Model: "fixture"}); err == nil {
		t.Fatal("cancellation swallowed")
	}
}

func TestSemanticVectorRejectsInvalidDimensions(t *testing.T) {
	for _, pair := range [][2][]float64{{nil, {1}}, {{1, 0}, {1}}, {{0, 0}, {1, 0}}} {
		if _, ok := cosineSimilarity(pair[0], pair[1]); ok {
			t.Fatal("invalid vector accepted")
		}
	}
}
