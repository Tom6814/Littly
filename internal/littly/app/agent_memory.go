package app

import (
	"context"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/memoryapi"
	"github.com/felinics/memoh/internal/littly/store"
)

// Memory* methods implement memoryapi.Backend so Memoh's default memory
// provider can read/write the same memories the UI and her chat use.
func (s *Service) MemorySearch(ctx context.Context, query string, limit int) ([]memoryapi.Hit, error) {
	if limit <= 0 || limit > 20 {
		limit = 8
	}
	mems, err := s.memoriesForTurn(ctx, query, memoryViewer(ctx), limit)
	if err != nil {
		return nil, err
	}
	return toHits(mems), nil
}

func (s *Service) MemoryAdd(ctx context.Context, title, body string) (memoryapi.Hit, error) {
	if memoryViewer(ctx) == "" {
		return memoryapi.Hit{}, fmt.Errorf("memory viewer required")
	}
	title = strings.TrimSpace(title)
	body = strings.TrimSpace(body)
	if title == "" {
		title = truncate(body, 30)
	}
	if body == "" {
		return memoryapi.Hit{}, fmt.Errorf("empty memory")
	}
	// The Memoh memory provider is one more writer, not a second memory
	// system. It submits through the same command service, so an adapter write
	// and a tool write of the same fact end up as one cognition.
	receipt, err := s.SubmitMemory(ctx, MemoryCommand{
		Intent: IntentImport, Title: title, Body: body,
		Domain: "knowledge", Kind: "episodic", Assertion: "user_statement",
		Importance: 3, Visibility: "relationship", VisibilityPeopleID: memoryViewer(ctx),
		PeopleIDs: []string{memoryViewer(ctx)},
		EventTime: nowUTC(), EventTimeKnown: true, TimePrecision: store.PrecisionMinute,
		RequestKey: "memoh:add:" + memoryViewer(ctx) + ":" + body,
		Origin: "memoh_agent",
	})
	if err != nil {
		return memoryapi.Hit{}, err
	}
	if receipt.MemoryID == "" {
		return memoryapi.Hit{}, fmt.Errorf("memory not stored: %s", receipt.ReasonCode)
	}
	for _, m := range s.st.Snapshot().Memories {
		if m.ID == receipt.MemoryID {
			return toHit(m), nil
		}
	}
	return memoryapi.Hit{}, fmt.Errorf("memory not found after submit")
}

func (s *Service) MemoryUpdate(ctx context.Context, id, title, body string) (memoryapi.Hit, error) {
	id = strings.TrimPrefix(id, "littly:")
	var out store.Memory
	for _, m := range s.st.Snapshot().Memories {
		if m.ID == id && memoryVisible(m, memoryViewer(ctx)) && memoryViewer(ctx) != "" {
			out = m
			break
		}
	}
	if out.ID == "" {
		return memoryapi.Hit{}, fmt.Errorf("memory not found")
	}
	original := out
	if strings.TrimSpace(title) != "" {
		out.Title = title
	}
	if strings.TrimSpace(body) != "" {
		out.Body = body
	}
	// An update is a revision, not an in-place overwrite: the previous
	// understanding stays readable and the correction carries the version it
	// was based on, so a stale adapter write loses instead of overwriting a
	// newer correction.
	receipt, err := s.SubmitMemory(ctx, MemoryCommand{
		Intent: IntentCorrect, Title: title, Body: body,
		TargetMemoryID: id, ExpectedRevision: original.Version, ReviseInPlace: true,
		RequestKey: "memoh:update:" + memoryViewer(ctx) + ":" + id + ":" + body,
		Origin:     "memoh_agent",
	})
	if err != nil {
		return memoryapi.Hit{}, err
	}
	if receipt.ResultKind == MemorySkipped || receipt.ResultKind == MemoryRejected {
		return memoryapi.Hit{}, fmt.Errorf("%s", receipt.ReasonCode)
	}
	for _, m := range s.st.Snapshot().Memories {
		if m.ID == receipt.MemoryID {
			return toHit(m), nil
		}
	}
	return memoryapi.Hit{}, fmt.Errorf("memory not found after submit")
}

func (s *Service) MemoryDelete(ctx context.Context, id string) error {
	id = strings.TrimPrefix(id, "littly:")
	var found store.Memory
	for _, m := range s.st.Snapshot().Memories {
		if m.ID == id && memoryVisible(m, memoryViewer(ctx)) && memoryViewer(ctx) != "" {
			found = m
			break
		}
	}
	if found.ID == "" {
		return fmt.Errorf("memory not found")
	}
	// An explicit erasure removes the record and its Markdown projection. This
	// is the admin path only: the model has no delete tool, it can only retire,
	// which stops recall but keeps the evidence and the history.
	if err := s.st.Mutate(func(st *store.State) error {
		s.st.AppendEvent(st, "memory_erased", "彻底删除了一条记忆", truncate(found.Title, 60), found.VisibilityPeopleID, "")
		return nil
	}); err != nil {
		return err
	}
	return s.persistMemory(found, true, func(st *store.State) error {
		for i, m := range st.Memories {
			if m.ID == id {
				if !reflect.DeepEqual(m, found) {
					return fmt.Errorf("memory changed; retry required")
				}
				st.Memories = append(st.Memories[:i], st.Memories[i+1:]...)
				return nil
			}
		}
		return fmt.Errorf("memory not found")
	})
}

func (s *Service) MemoryList(ctx context.Context, limit int) ([]memoryapi.Hit, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	st := s.st.Snapshot()
	out := make([]store.Memory, 0, len(st.Memories))
	for _, m := range st.Memories {
		if !memoryVisible(m, memoryViewer(ctx)) {
			continue
		}
		out = append(out, m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].EventTime.After(out[j].EventTime) })
	if len(out) > limit {
		out = out[:limit]
	}
	return toHits(out), nil
}

func toHits(ms []store.Memory) []memoryapi.Hit {
	out := make([]memoryapi.Hit, 0, len(ms))
	for _, m := range ms {
		out = append(out, toHit(m))
	}
	return out
}

func toHit(m store.Memory) memoryapi.Hit {
	return memoryapi.Hit{ID: "littly:" + m.ID, Title: m.Title, Body: m.Body, Domain: m.Domain, Visibility: m.Visibility, Importance: m.Importance, EventTime: m.EventTime}
}

// TouchMemoryTime keeps the import used when builds trim methods.
var _ = time.Now

type memoryBackend struct{ s *Service }

func (b memoryBackend) Search(ctx context.Context, query string, limit int) ([]memoryapi.Hit, error) {
	return b.s.MemorySearch(ctx, query, limit)
}
func (b memoryBackend) Add(ctx context.Context, title, body string) (memoryapi.Hit, error) {
	return b.s.MemoryAdd(ctx, title, body)
}
func (b memoryBackend) Update(ctx context.Context, id, title, body string) (memoryapi.Hit, error) {
	return b.s.MemoryUpdate(ctx, id, title, body)
}
func (b memoryBackend) Delete(ctx context.Context, id string) error {
	return b.s.MemoryDelete(ctx, id)
}
func (b memoryBackend) List(ctx context.Context, limit int) ([]memoryapi.Hit, error) {
	return b.s.MemoryList(ctx, limit)
}

type memoryViewerKey struct{}

// WithMemoryViewer binds the authenticated conversation participant to bridge operations.
func WithMemoryViewer(ctx context.Context, peopleID string) context.Context {
	return context.WithValue(ctx, memoryViewerKey{}, peopleID)
}
func memoryViewer(ctx context.Context) string {
	v, _ := ctx.Value(memoryViewerKey{}).(string)
	return v
}
