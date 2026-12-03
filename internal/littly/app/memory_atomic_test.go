package app

import (
	"context"
	"errors"
	"os"
	"sync"
	"testing"

	"github.com/felinics/memoh/internal/littly/store"
)

func atomicCommand(s *Service) MemoryCommand {
	return MemoryCommand{
		Intent: IntentObserve, Title: "一件事", Body: "她记下了这件事",
		Domain: "life", Assertion: "event", Visibility: "public",
		EventTime: s.Now(), EventTimeKnown: true, TimePrecision: store.PrecisionMinute,
		RequestKey: "tool:memory_submit:turn-atomic:call-1",
	}
}

// The memory and its idempotency entry are committed together. A crash or a
// concurrent retry therefore finds both or neither.
func TestMemoryReceiptIsCommittedWithTheMemory(t *testing.T) {
	s := newTestService(t)
	receipt := submit(t, s, atomicCommand(s))
	if receipt.ResultKind != MemoryCreated || receipt.MemoryID == "" {
		t.Fatalf("receipt=%+v", receipt)
	}
	log, _ := s.st.Snapshot().Meta["memory_requests"].(map[string]any)
	entry, ok := log[atomicCommand(s).RequestKey].(map[string]any)
	if !ok {
		t.Fatalf("request log missing the key: %#v", log)
	}
	if got, _ := entry["memory_id"].(string); got != receipt.MemoryID {
		t.Fatalf("logged memory_id=%q, want %q", got, receipt.MemoryID)
	}
	if n := len(activeMemories(s)); n != 1 {
		t.Fatalf("memories=%d, want 1", n)
	}
}

// Eight concurrent retries of the same request must produce one memory, not
// one per caller: the key check happens inside the same mutation as the write.
func TestConcurrentSameRequestCreatesOneMemory(t *testing.T) {
	s := newTestService(t)
	cmd := atomicCommand(s)
	const callers = 8
	receipts := make(chan MemoryReceipt, callers)
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			receipt, err := s.SubmitMemory(context.Background(), cmd)
			if err != nil {
				errs <- err
				return
			}
			receipts <- receipt
		}()
	}
	wg.Wait()
	close(receipts)
	close(errs)
	for err := range errs {
		t.Fatalf("submit error: %v", err)
	}
	created := 0
	duplicates := 0
	for r := range receipts {
		// A replay returns the original "created" receipt with a duplicate
		// reason, so only the reason distinguishes the winner.
		switch {
		case r.ResultKind == MemoryCreated && r.ReasonCode == ReasonOK:
			created++
		case r.ReasonCode == ReasonDuplicateRequest:
			duplicates++
		default:
			t.Fatalf("unexpected receipt: %+v", r)
		}
	}
	if created != 1 || duplicates != callers-1 {
		t.Fatalf("created=%d duplicates=%d", created, duplicates)
	}
	if n := len(activeMemories(s)); n != 1 {
		t.Fatalf("memories=%d, want 1", n)
	}
}

// A concurrent edit has one winner: the revision and its receipt are committed
// together, so other callers get the duplicate receipt instead of bumping the
// version again.
func TestConcurrentSameRevisionAppliesOnce(t *testing.T) {
	s := newTestService(t)
	created := submit(t, s, atomicCommand(s))
	edit := MemoryCommand{
		Intent: IntentCorrect, Title: "改过的一件事", Body: "她改写了这件事",
		Domain: "life", Assertion: "event", Visibility: "public",
		TargetMemoryID: created.MemoryID, ExpectedRevision: created.Revision,
		ReviseInPlace: true, RequestKey: "edit:turn-atomic:1",
		EventTime: s.Now(), EventTimeKnown: true, TimePrecision: store.PrecisionMinute,
	}
	const callers = 6
	receipts := make(chan MemoryReceipt, callers)
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := s.SubmitMemory(context.Background(), edit)
			if err != nil {
				errs <- err
				return
			}
			receipts <- r
		}()
	}
	wg.Wait()
	close(receipts)
	close(errs)
	for err := range errs {
		t.Fatalf("revise error: %v", err)
	}
	revised, duplicates, conflicts := 0, 0, 0
	for r := range receipts {
		switch {
		case r.ResultKind == MemoryRevised && r.ReasonCode == ReasonOK:
			revised++
		case r.ReasonCode == ReasonDuplicateRequest:
			duplicates++
		case r.ReasonCode == ReasonRevisionConflict:
			// A caller that read the old version before the winner committed
			// may be told its revision is stale; it must not write again.
			conflicts++
		default:
			t.Fatalf("unexpected receipt: %+v", r)
		}
	}
	if revised != 1 || revised+duplicates+conflicts != callers {
		t.Fatalf("revised=%d duplicates=%d conflicts=%d", revised, duplicates, conflicts)
	}
	snapshot := s.st.Snapshot()
	var version int
	for i := range snapshot.Memories {
		if snapshot.Memories[i].ID == created.MemoryID {
			version = snapshot.Memories[i].Version
		}
	}
	if version != created.Revision+1 {
		t.Fatalf("version=%d, want %d", version, created.Revision+1)
	}
}

// Replacing a version writes two files and then commits both state changes at
// once. Under a race exactly one replacement wins; losers leave no half pair.
func TestConcurrentVersionReplacementKeepsOnePair(t *testing.T) {
	s := newTestService(t)
	created := submit(t, s, atomicCommand(s))
	revise := MemoryCommand{
		Intent: IntentCorrect, Title: "第二版", Body: "她改成了第二版",
		Domain: "life", Assertion: "event", Visibility: "public",
		TargetMemoryID: created.MemoryID, RequestKey: "revise:version:1",
		EventTime: s.Now(), EventTimeKnown: true, TimePrecision: store.PrecisionMinute,
	}
	const callers = 5
	receipts := make(chan MemoryReceipt, callers)
	errs := make(chan error, callers)
	var wg sync.WaitGroup
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := s.SubmitMemory(context.Background(), revise)
			if err != nil {
				errs <- err
				return
			}
			receipts <- r
		}()
	}
	wg.Wait()
	close(receipts)
	close(errs)
	for err := range errs {
		t.Fatalf("revise error: %v", err)
	}
	revised, duplicates := 0, 0
	for r := range receipts {
		switch {
		case r.ResultKind == MemoryRevised && r.ReasonCode == ReasonOK:
			revised++
		case r.ReasonCode == ReasonDuplicateRequest:
			// A retry that started after the winner committed is a replay.
			duplicates++
		case r.ReasonCode == ReasonRevisionConflict:
			// A retry that read the old version first lost the race.
		default:
			t.Fatalf("unexpected receipt: %+v", r)
		}
	}
	if revised != 1 || revised+duplicates+1 < callers {
		t.Fatalf("revised=%d duplicates=%d", revised, duplicates)
	}
	superseded, active := 0, 0
	for _, m := range s.st.Snapshot().Memories {
		if m.Status == "superseded" {
			superseded++
			continue
		}
		if memoryActive(m) {
			active++
		}
	}
	if superseded != 1 || active != 1 {
		t.Fatalf("superseded=%d active=%d, want 1/1", superseded, active)
	}
}

// If the state commit fails, both files are restored: a correction must not
// survive on disk when its state change was rejected.
func TestVersionReplacementRollsBackBothFiles(t *testing.T) {
	s := newTestService(t)
	created := submit(t, s, atomicCommand(s))
	var old store.Memory
	for _, m := range s.st.Snapshot().Memories {
		if m.ID == created.MemoryID {
			old = m
		}
	}
	next := store.Memory{
		Title: "第二版", Body: "还没提交的版本", Domain: "life", Kind: "episodic",
		Assertion: "event", Visibility: "public", Importance: 3,
	}
	prepared, err := s.prepareMemory(next)
	if err != nil {
		t.Fatal(err)
	}
	superseded := old
	superseded.Status = "superseded"
	superseded.Version++
	superseded.SupersededBy = prepared.ID

	err = s.persistMemoryPair(prepared, superseded, func(*store.State) error {
		return errMemoryRevisionConflict
	})
	if !errors.Is(err, errMemoryRevisionConflict) {
		t.Fatalf("err=%v, want conflict", err)
	}
	path, err := s.vault.safePath(s.vault.MemoryPath(prepared))
	if err != nil {
		t.Fatal(err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("rejected revision left a file at %s", path)
	}
	for _, m := range s.st.Snapshot().Memories {
		if m.ID != created.MemoryID {
			continue
		}
		if !memoryActive(m) || m.Version != created.Revision {
			t.Fatalf("old record changed: status=%q version=%d want active/%d", m.Status, m.Version, created.Revision)
		}
	}
}
