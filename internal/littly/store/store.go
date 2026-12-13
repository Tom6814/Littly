// Package store owns durable state for a single Littly instance.
package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type Store struct {
	mu     sync.Mutex
	dir    string
	path   string
	data   State
	loadPG func() ([]byte, error)
	savePG func([]byte) error
	// archive holds the source events and the turn lifecycle. It is written
	// incrementally and never rewritten as a whole, so the cost of one more
	// message does not grow with the length of the conversation.
	archive Archive
}

// Open uses the local JSON file only (tests, no-DB dev).
func Open(dir string) (*Store, error) { return OpenWithHooks(dir, nil, nil) }

// OpenWithHooks prefers a provided loader (e.g. Postgres JSONB) and mirrors
// every write to a provided persister. The local file remains a fallback and a
// human-inspectable mirror.
func OpenWithHooks(dir string, load func() ([]byte, error), save func([]byte) error) (*Store, error) {
	return openWithArchive(dir, load, save, nil)
}

// OpenWithArchive rebuilds a store on top of an existing archive. The state
// blob and the source archive are separate authorities, and a caller that
// replaces one without the other would lose the conversation history.
func OpenWithArchive(dir string, load func() ([]byte, error), save func([]byte) error, archive Archive) (*Store, error) {
	return openWithArchive(dir, load, save, archive)
}

// openWithArchive builds a store whose source events and turns live in the
// given archive. A nil archive means the local append-only file archive.
func openWithArchive(dir string, load func() ([]byte, error), save func([]byte) error, archive Archive) (*Store, error) {
	if dir == "" {
		return nil, fmt.Errorf("data dir is required")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, path: filepath.Join(dir, "state.json"), loadPG: load, savePG: save}
	if archive == nil {
		local, err := NewFileArchive(filepath.Join(dir, "archive"))
		if err != nil {
			return nil, err
		}
		archive = local
	}
	s.archive = archive
	var raw []byte
	if load != nil {
		b, err := load()
		if err != nil {
			return nil, fmt.Errorf("load postgres state: %w", err)
		}
		raw = b
	}
	if len(raw) == 0 {
		if b, err := os.ReadFile(s.path); err == nil {
			raw = b
		} else if !os.IsNotExist(err) {
			return nil, fmt.Errorf("load local state: %w", err)
		}
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &s.data); err != nil {
			return nil, fmt.Errorf("load state: %w", err)
		}
	} else {
		s.data = State{Schema: SchemaVersion, Meta: map[string]any{}}
		s.data.Runtime = RuntimeState{Energy: 60, Mood: 60, SocialNeed: 40, Satiety: 60, LastTickAt: time.Now().UTC()}
	}
	if s.data.Schema == 0 {
		s.data.Schema = SchemaVersion
	}
	if err := s.importLegacyMessages(legacyMessages(raw)); err != nil {
		return nil, err
	}
	// Positions and profile items used to live in Meta as untyped maps. Read any
	// that are still there into their typed fields, so a state written by an
	// earlier build does not silently lose them. The key is removed only after a
	// successful decode.
	s.adoptLegacyMetaStructures()
	return s, nil
}

// adoptLegacyMetaStructures migrates the two structures that moved out of Meta.
//
// It is idempotent: a state that no longer carries the keys is left untouched,
// and a key that cannot be decoded stays in place rather than being discarded.
func (s *Store) adoptLegacyMetaStructures() {
	if raw, ok := s.data.Meta["relationship_focus"]; ok && len(s.data.RelationshipFocus) == 0 {
		var rows []RelationshipFocus
		if b, err := json.Marshal(raw); err == nil && json.Unmarshal(b, &rows) == nil {
			s.data.RelationshipFocus = rows
			delete(s.data.Meta, "relationship_focus")
		}
	}
	if raw, ok := s.data.Meta["profile_items"]; ok && len(s.data.ProfileItems) == 0 {
		var rows []ProfileItem
		if b, err := json.Marshal(raw); err == nil && json.Unmarshal(b, &rows) == nil {
			s.data.ProfileItems = rows
			delete(s.data.Meta, "profile_items")
		}
	}
}

// legacyMessages extracts the conversation history an older build kept inside
// the runtime blob. It is read from the raw bytes because the blob no longer
// has a place for it.
func legacyMessages(raw []byte) []Message {
	if len(raw) == 0 {
		return nil
	}
	var legacy struct {
		Messages []Message `json:"messages"`
	}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return nil
	}
	return legacy.Messages
}

// Archive returns the source event and turn lifecycle store.
func (s *Store) Archive() Archive { return s.archive }

// importLegacyMessages moves messages written by an older build into the
// source archive. The archive id is the message id, so re-running the import
// never duplicates an event.
func (s *Store) importLegacyMessages(legacy []Message) error {
	if len(legacy) == 0 {
		return nil
	}
	ctx := context.Background()
	missing := make([]Message, 0, len(legacy))
	for _, m := range legacy {
		if strings.TrimSpace(m.ID) == "" {
			continue
		}
		_, ok, err := s.archive.Event(ctx, m.ID)
		if err != nil {
			return fmt.Errorf("read source archive: %w", err)
		}
		if !ok {
			missing = append(missing, m)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	err := s.archive.WithTx(ctx, func(tx ArchiveTx) error {
		for _, m := range missing {
			if err := tx.AppendEvent(eventFromMessage(m)); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("import legacy messages: %w", err)
	}
	return nil
}

// SourceEventFromLegacyMessage projects one v2 message onto a v3 source event.
// It is exported only for the offline migration tool; runtime code must not use
// it as a compatibility path.
func SourceEventFromLegacyMessage(m Message) SourceEvent {
	event := eventFromMessage(m)
	if event.PersonID == "" {
		event.PersonID = "littly"
	}
	return event
}

// eventFromMessage projects a legacy message onto a source event.
//
// The fields are carried over verbatim, including the origin and the time
// precision. A default here would change the hash of an imported message and
// make a valid history summary look stale.
func eventFromMessage(m Message) SourceEvent {
	occurred := m.At
	if m.OccurredAt != nil && !m.OccurredAt.IsZero() {
		occurred = *m.OccurredAt
	}
	kind := EventKindMessage
	payload := map[string]any{
		"origin":          m.Origin,
		"origin_timezone": m.OriginTimezone,
		"time_precision":  m.TimePrecision,
		"direction":       m.Direction,
	}
	scope := AudienceUnknownScope
	var audience []string
	if m.PeopleID != "" {
		audience = []string{m.PeopleID}
		scope = AudienceScopeFor(m.ConversationType, audience)
	}
	return SourceEvent{
		ID:                m.ID,
		ConversationID:    m.ConversationID,
		ConversationType:  m.ConversationType,
		Channel:           m.Channel,
		ActorID:           m.PeopleID,
		PeerID:            m.PeopleID,
		ParticipantIDs:    audience,
		AudienceScope:     scope,
		AudiencePeopleIDs: audience,
		Role:              m.Role,
		Kind:              kind,
		Content:           m.Content,
		Payload:           payload,
		OccurredAt:        occurred,
		RecordedAt:        m.At,
		TimePrecision:     m.TimePrecision,
		SourceVersion:     MessageSourceVersion(m),
		LifecycleStatus:   EventActive,
		ReplyTo:           m.ReplyTo,
		ExternalID:        m.ExternalID,
	}
}

func (s *Store) Dir() string { return s.dir }

func (s *Store) View(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(s.data)
	if err != nil {
		return err
	}
	var snapshot State
	if err := json.Unmarshal(b, &snapshot); err != nil {
		return err
	}
	if snapshot.Meta == nil {
		snapshot.Meta = map[string]any{}
	}
	return fn(&snapshot)
}

func (s *Store) Mutate(fn func(*State) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := json.Marshal(s.data)
	if err != nil {
		return err
	}
	var next State
	if err := json.Unmarshal(b, &next); err != nil {
		return err
	}
	if next.Meta == nil {
		next.Meta = map[string]any{}
	}
	if err := fn(&next); err != nil {
		return err
	}
	b, err = json.MarshalIndent(next, "", "  ")
	if err != nil {
		return err
	}
	if s.savePG != nil {
		// PostgreSQL is authoritative. Its commit is the only success boundary;
		// a stale or unavailable local mirror must never override it on restart.
		if err := s.savePG(b); err != nil {
			return fmt.Errorf("persist postgres state: %w", err)
		}
		s.data = next
		_ = s.writeLocal(b)
		return nil
	}
	if err := s.writeLocal(b); err != nil {
		return err
	}
	s.data = next
	return nil
}

func (s *Store) writeLocal(b []byte) error {
	f, err := os.CreateTemp(s.dir, ".state-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// NewID returns a time-sortable id with a prefix.
func NewID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "_" + time.Now().UTC().Format("20060102150405") + "_" + hex.EncodeToString(b[:])
}

func (s *Store) Person() Person {
	var p Person
	_ = s.View(func(st *State) error {
		if st.Person != nil {
			p = *st.Person
		}
		return nil
	})
	return p
}

func (s *Store) EnsurePerson(id, name, nickname, tz string) (Person, error) {
	var out Person
	err := s.Mutate(func(st *State) error {
		if st.Person != nil {
			out = *st.Person
			return nil
		}
		now := time.Now().UTC()
		p := Person{
			ID: id, DisplayName: name, Nickname: nickname, Timezone: tz,
			Channel: "web", ExternalID: "owner", Tier: "intimate", Relationship: "owner",
			Closeness: 100, Important: true, Brief: "我自己", CardMode: "full",
			CreatedAt: now, UpdatedAt: now,
		}
		st.Person = &p
		st.People = append(st.People, p)
		out = p
		return nil
	})
	return out, err
}

func (s *Store) FindPersonByChannel(channel, externalID string) (Person, bool) {
	var out Person
	found := false
	_ = s.View(func(st *State) error {
		for _, p := range st.People {
			if p.Channel == channel && p.ExternalID == externalID {
				out, found = p, true
				return nil
			}
		}
		return nil
	})
	return out, found
}

func (s *Store) GetPerson(id string) (Person, bool) {
	var out Person
	found := false
	_ = s.View(func(st *State) error {
		for _, p := range st.People {
			if p.ID == id {
				out, found = p, true
				return nil
			}
		}
		return nil
	})
	return out, found
}

func (s *Store) UpdatePerson(id string, fn func(*Person)) error {
	return s.Mutate(func(st *State) error {
		for i := range st.People {
			if st.People[i].ID == id {
				fn(&st.People[i])
				st.People[i].UpdatedAt = time.Now().UTC()
				return nil
			}
		}
		return fmt.Errorf("person %s not found", id)
	})
}

func (s *Store) MessagesFor(peopleID string, limit int) []Message {
	out, err := s.Messages(context.Background(), ArchiveQuery{ActorID: peopleID, Limit: limit, Ascending: true})
	if err != nil {
		return nil
	}
	return out
}

// Messages returns the conversation history from the source archive. The
// archive is the authority; the runtime blob no longer carries a copy.
func (s *Store) Messages(ctx context.Context, q ArchiveQuery) ([]Message, error) {
	events, err := s.archive.Events(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]Message, 0, len(events))
	for _, ev := range events {
		out = append(out, ev.AsMessage())
	}
	return out, nil
}

// AppendMessage records one message as a source event without opening a turn.
// It is used by the paths that produce an answer outside a conversation turn:
// a scheduled message, a voice call answer, an outbox delivery.
//
// The message's own origin and time precision are stored verbatim. A default
// would change the message hash and make a valid history summary look stale.
func (s *Store) AppendMessage(ctx context.Context, m Message) (string, error) {
	occurred := m.At
	if m.OccurredAt != nil && !m.OccurredAt.IsZero() {
		occurred = *m.OccurredAt
	}
	audience := []string{}
	if m.PeopleID != "" {
		audience = []string{m.PeopleID}
	}
	id := m.ID
	if strings.TrimSpace(id) == "" {
		id = NewID("evt")
	}
	ev := SourceEvent{
		ID:                id,
		ConversationID:    m.ConversationID,
		ConversationType:  m.ConversationType,
		Channel:           m.Channel,
		ActorID:           m.PeopleID,
		PeerID:            m.PeopleID,
		ParticipantIDs:    audience,
		AudienceScope:     AudienceScopeFor(m.ConversationType, audience),
		AudiencePeopleIDs: audience,
		Role:              m.Role,
		Kind:              EventKindMessage,
		Content:           m.Content,
		Payload: map[string]any{
			"origin":          m.Origin,
			"origin_timezone": m.OriginTimezone,
			"time_precision":  m.TimePrecision,
			"direction":       m.Direction,
		},
		OccurredAt:      occurred,
		RecordedAt:      m.At,
		TimePrecision:   m.TimePrecision,
		LifecycleStatus: EventActive,
		ReplyTo:         m.ReplyTo,
		ExternalID:      m.ExternalID,
	}
	ev.SourceVersion = SourceVersion(ev)
	if err := s.archive.WithTx(ctx, func(tx ArchiveTx) error {
		return tx.AppendEvent(ev)
	}); err != nil {
		return "", err
	}
	return ev.ID, nil
}

func (s *Store) AppendEvent(st *State, kind, title, detail, peopleID, activityID string) {
	st.Events = append(st.Events, Event{
		ID: NewID("evt"), At: time.Now().UTC(), Kind: kind, Title: title,
		Detail: detail, PeopleID: peopleID, ActivityID: activityID,
	})
	if len(st.Events) > 2000 {
		st.Events = st.Events[len(st.Events)-2000:]
	}
}

func (s *Store) Snapshot() State {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Mutate replaces s.data wholesale with a private deep copy and never mutates
	// the previous value in place. Copy the outer slices so callers cannot write
	// back into the live elements; do not deep-copy via JSON here, because
	// embedded vectors make the full state large enough to cost seconds.
	out := s.data
	out.People = append([]Person(nil), s.data.People...)
	out.Memories = append([]Memory(nil), s.data.Memories...)
	out.Activities = append([]Activity(nil), s.data.Activities...)
	out.Artifacts = append([]Artifact(nil), s.data.Artifacts...)
	out.Heartbeats = append([]Heartbeat(nil), s.data.Heartbeats...)
	out.HeartbeatRuns = append([]HeartbeatRun(nil), s.data.HeartbeatRuns...)
	out.ReplyDecisions = append([]ReplyDecision(nil), s.data.ReplyDecisions...)
	out.Outbox = append([]Outbox(nil), s.data.Outbox...)
	out.Conversations = append([]Conversation(nil), s.data.Conversations...)
	out.Diaries = append([]Diary(nil), s.data.Diaries...)
	out.Approvals = append([]Approval(nil), s.data.Approvals...)
	out.Dreams = append([]Dream(nil), s.data.Dreams...)
	out.Interests = append([]Interest(nil), s.data.Interests...)
	out.Goals = append([]Goal(nil), s.data.Goals...)
	out.Threads = append([]Thread(nil), s.data.Threads...)
	out.Events = append([]Event(nil), s.data.Events...)
	if s.data.Meta != nil {
		out.Meta = make(map[string]any, len(s.data.Meta))
		for k, v := range s.data.Meta {
			out.Meta[k] = v
		}
	}
	if s.data.Person != nil {
		p := *s.data.Person
		out.Person = &p
	}
	return out
}

func SortedMemories(mem []Memory) []Memory {
	out := append([]Memory(nil), mem...)
	sort.Slice(out, func(i, j int) bool { return out[i].EventTime.After(out[j].EventTime) })
	return out
}

func (st *State) GetPerson(id string) (Person, bool) {
	if st == nil {
		return Person{}, false
	}
	for _, p := range st.People {
		if p.ID == id {
			return p, true
		}
	}
	return Person{}, false
}
