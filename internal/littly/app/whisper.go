package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
)

const (
	whisperHeader       = "# 碎碎念\n\n> 只给她自己看的零散念头。按写入时间追加，系统维护。\n\n"
	whisperMaxBodyRunes = 2000
)

var ErrWhisperNotFound = errors.New("whisper not found")

// WhisperEntry is one private thought. It is not a fact, diary entry or
// long-term memory. The Markdown file is the only authority; no database copy
// exists, and every reader rebuilds this view from the file.
type WhisperEntry struct {
	ID        string    `json:"id"`
	At        time.Time `json:"at"`
	AtText    string    `json:"at_text"`
	Body      string    `json:"body"`
	PeopleIDs []string  `json:"people_ids,omitempty"`
	EventIDs  []string  `json:"event_ids,omitempty"`
	Seq       int       `json:"seq"`
}

type WhisperDeletion struct {
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Reason string    `json:"reason,omitempty"`
	Seq    int       `json:"seq,omitempty"`
}

type WhisperIndex struct {
	Entries      []WhisperEntry
	Deleted      map[string]WhisperDeletion
	CorruptTail  bool
	DuplicateIDs []string
	InvalidLines []string
}

func (v *Vault) WhisperPath() string { return filepath.Join(v.dir, "whispers", "WHISPERS.md") }

func (v *Vault) safeWhisperPath() (string, error) {
	return v.safePath(filepath.Join("whispers", "WHISPERS.md"))
}

func (v *Vault) newWhisperID() string { return store.NewID("whp") }

func parseWhisperAttrs(line string) map[string]string {
	out := map[string]string{}
	body := strings.TrimSpace(line)
	for _, token := range strings.Fields(body) {
		k, val, ok := strings.Cut(token, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		val = strings.Trim(strings.TrimSpace(val), `"'`)
		if k != "" {
			out[k] = val
		}
	}
	return out
}

func parseWhisperTime(raw string) time.Time {
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}
	}
	return t
}

func splitIDs(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []string
	for _, id := range strings.Split(raw, ",") {
		id = strings.TrimSpace(id)
		if id != "" {
			out = append(out, id)
		}
	}
	return out
}

// ParseWhispers tolerates unknown comments and a partial final append, but it
// never silently accepts an unterminated entry: corrupt_tail is reported and
// that entry is ignored.
func ParseWhispers(raw string) WhisperIndex {
	idx := WhisperIndex{Deleted: map[string]WhisperDeletion{}}
	seen := map[string]bool{}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		switch {
		case strings.HasPrefix(line, "<!-- whisper-deleted "):
			end := strings.Index(line, "-->")
			if end < 0 {
				continue
			}
			attrs := parseWhisperAttrs(line[len("<!-- whisper-deleted "):end])
			id := attrs["id"]
			if id == "" {
				continue
			}
			at := parseWhisperTime(attrs["at"])
			seq := 0
			fmt.Sscanf(attrs["seq"], "%d", &seq)
			idx.Deleted[id] = WhisperDeletion{ID: id, At: at, Reason: attrs["reason"], Seq: seq}
		case strings.HasPrefix(line, "<!-- whisper "):
			end := strings.Index(line, "-->")
			if end < 0 {
				idx.CorruptTail = true
				i = len(lines)
				continue
			}
			attrs := parseWhisperAttrs(line[len("<!-- whisper "):end])
			id := attrs["id"]
			atText := attrs["at"]
			at := parseWhisperTime(atText)
			if id == "" || at.IsZero() {
				idx.InvalidLines = append(idx.InvalidLines, line)
				continue
			}
			// Find the exact closing marker. Any other whisper start before it
			// means the previous block was not terminated.
			var body []string
			closed := false
			j := i + 1
			for ; j < len(lines); j++ {
				t := strings.TrimSpace(lines[j])
				if t == "<!-- /whisper id="+id+" -->" {
					closed = true
					break
				}
				if strings.HasPrefix(t, "<!-- whisper ") {
					break
				}
				body = append(body, lines[j])
			}
			if !closed {
				idx.CorruptTail = true
				i = j
				continue
			}
			if seen[id] {
				idx.DuplicateIDs = append(idx.DuplicateIDs, id)
				i = j
				continue
			}
			seen[id] = true
			text := strings.TrimSpace(strings.Join(body, "\n"))
			idx.Entries = append(idx.Entries, WhisperEntry{
				ID: id, At: at, AtText: atText, Body: text,
				PeopleIDs: splitIDs(attrs["people"]), EventIDs: splitIDs(attrs["events"]),
				Seq: len(idx.Entries) + 1,
			})
			i = j
		}
	}
	return idx
}

func renderWhisperEntry(e WhisperEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<!-- whisper id=%s at=%s", e.ID, e.AtText)
	if len(e.PeopleIDs) > 0 {
		fmt.Fprintf(&b, " people=%s", strings.Join(e.PeopleIDs, ","))
	}
	if len(e.EventIDs) > 0 {
		fmt.Fprintf(&b, " events=%s", strings.Join(e.EventIDs, ","))
	}
	b.WriteString(" -->\n")
	b.WriteString(strings.TrimSpace(e.Body))
	b.WriteString("\n<!-- /whisper id=" + e.ID + " -->\n\n")
	return b.String()
}

func renderWhisperDeletion(d WhisperDeletion) string {
	at := d.At
	if at.IsZero() {
		at = time.Now()
	}
	line := fmt.Sprintf("<!-- whisper-deleted id=%s at=%s", d.ID, at.Format(time.RFC3339))
	if d.Seq > 0 {
		line += fmt.Sprintf(" seq=%d", d.Seq)
	}
	if strings.TrimSpace(d.Reason) != "" {
		line += " reason=" + strings.ReplaceAll(strings.TrimSpace(d.Reason), " ", "_")
	}
	return line + " -->\n"
}

func (v *Vault) withWhisperLock(fn func() error) error {
	path, err := v.safeWhisperPath()
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	lockPath := path + ".lock"
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := lockWhisperFile(f); err != nil {
		return err
	}
	defer unlockWhisperFile(f)
	return fn()
}

func (v *Vault) writeWhisperFileAtomic(content []byte) error {
	path, err := v.safeWhisperPath()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".whispers-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(content); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	if dir, err := os.Open(filepath.Dir(path)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	return nil
}

func (s *Service) whisperIndex() (WhisperIndex, error) {
	path, err := s.vault.safeWhisperPath()
	if err != nil {
		return WhisperIndex{}, err
	}
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return WhisperIndex{Deleted: map[string]WhisperDeletion{}}, nil
	}
	if err != nil {
		return WhisperIndex{}, err
	}
	return ParseWhispers(string(raw)), nil
}

// RebuildWhisperIndex is intentionally a full parse: there is no secondary
// store to reconcile. A page/API reader can call it before rendering.
func (s *Service) RebuildWhisperIndex() (WhisperIndex, error) {
	return s.whisperIndex()
}

func validateWhisperBody(body string) (string, error) {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.TrimSpace(body)
	if body == "" {
		return "", fmt.Errorf("碎念不能为空")
	}
	if len([]rune(body)) > whisperMaxBodyRunes {
		return "", fmt.Errorf("碎念太长了（最多 %d 字）", whisperMaxBodyRunes)
	}
	if strings.Contains(body, "<!--") || strings.Contains(body, "-->") {
		return "", fmt.Errorf("碎念不能包含 HTML 注释标记")
	}
	return body, nil
}

func validWhisperIDList(ids []string) ([]string, error) {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if strings.ContainsAny(id, " \t\n\r=<>\"'") {
			return nil, fmt.Errorf("关联 id 格式不合法")
		}
		out = append(out, id)
	}
	return out, nil
}

// AppendWhisper appends one thought with a system-generated RFC3339 timestamp
// that preserves the owner's timezone. Writes are serialized by a lock file and
// published by atomic rename, so a crash leaves either the old file or a fully
// terminated new entry.
func (s *Service) AppendWhisper(body string, peopleIDs, eventIDs []string) (WhisperEntry, error) {
	body, err := validateWhisperBody(body)
	if err != nil {
		return WhisperEntry{}, err
	}
	peopleIDs, err = validWhisperIDList(peopleIDs)
	if err != nil {
		return WhisperEntry{}, err
	}
	eventIDs, err = validWhisperIDList(eventIDs)
	if err != nil {
		return WhisperEntry{}, err
	}
	at := s.LocalNow()
	entry := WhisperEntry{ID: s.vault.newWhisperID(), At: at, AtText: at.Format(time.RFC3339), Body: body, PeopleIDs: peopleIDs, EventIDs: eventIDs}
	err = s.vault.withWhisperLock(func() error {
		path, pathErr := s.vault.safeWhisperPath()
		if pathErr != nil {
			return pathErr
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil && !os.IsNotExist(readErr) {
			return readErr
		}
		idx := ParseWhispers(string(raw))
		for _, existing := range idx.Entries {
			if existing.ID == entry.ID {
				return fmt.Errorf("duplicate whisper id")
			}
			if existing.Body == body && existing.At.Equal(at) {
				return fmt.Errorf("duplicate whisper")
			}
		}
		var b strings.Builder
		if len(raw) == 0 {
			b.WriteString(whisperHeader)
		} else {
			b.WriteString(strings.TrimRight(string(raw), "\n"))
			b.WriteString("\n\n")
		}
		entry.Seq = len(idx.Entries) + 1
		b.WriteString(renderWhisperEntry(entry))
		return s.vault.writeWhisperFileAtomic([]byte(b.String()))
	})
	if err != nil {
		return WhisperEntry{}, err
	}
	// A whisper is background activity. It is tracked on its own clock and
	// never counts as human contact.
	_ = s.st.Mutate(func(st *store.State) error {
		wrote := s.Now()
		st.Runtime.LastWhisperAt = &wrote
		st.Runtime.LastBackgroundActivityAt = &wrote
		return nil
	})
	return entry, nil
}

// DeleteWhisper removes the body from the authoritative file and records an
// explicit tombstone. It never touches long-term memory. The rewrite preserves
// every other byte of the user-readable log (including comments/header).
func (s *Service) DeleteWhisper(id, reason string) error {
	if strings.TrimSpace(id) == "" {
		return ErrWhisperNotFound
	}
	var deleted bool
	deletedSeq := 0
	err := s.vault.withWhisperLock(func() error {
		path, pathErr := s.vault.safeWhisperPath()
		if pathErr != nil {
			return pathErr
		}
		raw, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			return ErrWhisperNotFound
		}
		if err != nil {
			return err
		}
		idx := ParseWhispers(string(raw))
		if _, gone := idx.Deleted[id]; gone {
			return ErrWhisperNotFound
		}
		found := false
		for _, e := range idx.Entries {
			if e.ID == id {
				found = true
				deletedSeq = e.Seq
				break
			}
		}
		if !found {
			return ErrWhisperNotFound
		}
		next, ok := removeWhisperBlock(string(raw), id)
		if !ok {
			return ErrWhisperNotFound
		}
		next = strings.TrimRight(next, "\n") + "\n\n" + renderWhisperDeletion(WhisperDeletion{ID: id, At: s.LocalNow(), Reason: reason, Seq: deletedSeq})
		if err := s.vault.writeWhisperFileAtomic([]byte(next)); err != nil {
			return err
		}
		deleted = true
		return nil
	})
	if err != nil {
		return err
	}
	if !deleted {
		return ErrWhisperNotFound
	}
	// Derived long-term memories must not outlive their only source.
	return s.invalidateWhisperDerivatives(id, "whisper_deleted")
}

func removeWhisperBlock(raw, id string) (string, bool) {
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	start := -1
	end := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if start < 0 {
			if strings.HasPrefix(trimmed, "<!-- whisper ") && !strings.HasPrefix(trimmed, "<!-- /") {
				attrs := parseWhisperAttrs(strings.TrimSuffix(strings.TrimPrefix(trimmed, "<!-- whisper "), "-->"))
				if attrs["id"] == id {
					start = i
				}
			}
			continue
		}
		if trimmed == "<!-- /whisper id="+id+" -->" {
			end = i
			break
		}
		if strings.HasPrefix(trimmed, "<!-- whisper ") {
			break
		}
	}
	if start < 0 || end < 0 {
		return "", false
	}
	// Drop one trailing blank separator left by the removed block.
	cutEnd := end + 1
	if cutEnd < len(lines) && strings.TrimSpace(lines[cutEnd]) == "" {
		cutEnd++
	}
	kept := append(append([]string{}, lines[:start]...), lines[cutEnd:]...)
	return strings.Join(kept, "\n"), true
}

func (s *Service) invalidateWhisperDerivatives(whisperID, reason string) error {
	if whisperID == "" {
		return nil
	}
	st := s.st.Snapshot()
	type revision struct{ old, next store.Memory }
	var changed []revision
	for _, m := range st.Memories {
		if !memoryActive(m) || !contains(m.DerivedFrom, whisperID) {
			continue
		}
		original := m
		remaining := make([]string, 0, len(m.DerivedFrom))
		onlyWhisper := true
		for _, src := range m.DerivedFrom {
			if src == whisperID {
				continue
			}
			remaining = append(remaining, src)
			if !strings.HasPrefix(src, "whp_") {
				onlyWhisper = false
			}
		}
		m.DerivedFrom = remaining
		if onlyWhisper {
			m.Status = "invalidated"
			m.Uncertainty = strings.TrimSpace(m.Uncertainty + " 来源碎念已删除")
			if m.Assertion == "" {
				m.Assertion = "inference"
			}
		}
		m.UpdatedAt = nowUTC()
		changed = append(changed, revision{old: original, next: m})
	}
	for _, rev := range changed {
		updated := rev.next
		original := rev.old
		if err := s.persistMemory(updated, false, func(current *store.State) error {
			for i := range current.Memories {
				if current.Memories[i].ID != updated.ID {
					continue
				}
				if !reflectMemEqual(current.Memories[i], original) {
					return fmt.Errorf("memory changed; retry required")
				}
				current.Memories[i] = updated
				return nil
			}
			return fmt.Errorf("memory not found")
		}); err != nil {
			return err
		}
	}
	_ = s.st.Mutate(func(current *store.State) error {
		existing, _ := current.Meta["derived.invalidated"].([]any)
		existing = append(existing, map[string]any{"source": whisperID, "reason": reason, "at": nowUTC()})
		if len(existing) > 200 {
			existing = existing[len(existing)-200:]
		}
		current.Meta["derived.invalidated"] = existing
		return nil
	})
	return nil
}

func reflectMemEqual(a, b store.Memory) bool {
	// Snapshot no longer JSON-round-trips the whole state. Normalize the
	// wall-clock representation before comparing: the same instant can carry a
	// different *time.Location pointer and that is not a memory change.
	normalize := func(m store.Memory) store.Memory {
		m.EventTime = m.EventTime.UTC()
		m.KnownTime = m.KnownTime.UTC()
		m.RecordTime = m.RecordTime.UTC()
		m.UpdatedAt = m.UpdatedAt.UTC()
		if m.TargetTime != nil {
			t := m.TargetTime.UTC()
			m.TargetTime = &t
		}
		if m.ValidFrom != nil {
			t := m.ValidFrom.UTC()
			m.ValidFrom = &t
		}
		if m.ValidUntil != nil {
			t := m.ValidUntil.UTC()
			m.ValidUntil = &t
		}
		return m
	}
	aa, _ := json.Marshal(normalize(a))
	bb, _ := json.Marshal(normalize(b))
	return reflect.DeepEqual(aa, bb)
}

func (s *Service) ListWhispers(limit, before int, query string) ([]WhisperEntry, bool, error) {
	if limit <= 0 {
		limit = 30
	}
	if limit > 100 {
		limit = 100
	}
	idx, err := s.whisperIndex()
	if err != nil {
		return nil, false, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	visible := make([]WhisperEntry, 0, len(idx.Entries))
	for _, e := range idx.Entries {
		if _, gone := idx.Deleted[e.ID]; gone {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Body), q) {
			continue
		}
		visible = append(visible, e)
	}
	// Read by time, not by file position: system clocks can move backwards and
	// imported/restored entries may be appended later.
	sort.SliceStable(visible, func(i, j int) bool {
		if visible[i].At.Equal(visible[j].At) {
			return visible[i].Seq > visible[j].Seq
		}
		return visible[i].At.After(visible[j].At)
	})
	cursorAt := time.Time{}
	cursorSeq := 0
	if before > 0 {
		for _, e := range idx.Entries {
			if e.Seq == before {
				cursorAt, cursorSeq = e.At, e.Seq
				break
			}
		}
		if cursorAt.IsZero() {
			for _, d := range idx.Deleted {
				if d.Seq == before {
					cursorAt, cursorSeq = d.At, d.Seq
					break
				}
			}
		}
	}
	out := make([]WhisperEntry, 0, limit+1)
	for _, e := range visible {
		if !cursorAt.IsZero() {
			if e.At.After(cursorAt) || (e.At.Equal(cursorAt) && e.Seq >= cursorSeq) {
				continue
			}
		}
		out = append(out, e)
		if len(out) > limit {
			break
		}
	}
	more := len(out) > limit
	if more {
		out = out[:limit]
	}
	return out, more, nil
}

func (s *Service) RecentWhispers(limit int) []WhisperEntry {
	if limit <= 0 {
		return nil
	}
	if limit > 5 {
		limit = 5
	}
	idx, err := s.whisperIndex()
	if err != nil {
		return nil
	}
	var visible []WhisperEntry
	for _, e := range idx.Entries {
		if _, gone := idx.Deleted[e.ID]; gone {
			continue
		}
		visible = append(visible, e)
	}
	sort.SliceStable(visible, func(i, j int) bool {
		if visible[i].At.Equal(visible[j].At) {
			return visible[i].Seq > visible[j].Seq
		}
		return visible[i].At.After(visible[j].At)
	})
	if len(visible) > limit {
		visible = visible[:limit]
	}
	for i, j := 0, len(visible)-1; i < j; i, j = i+1, j-1 {
		visible[i], visible[j] = visible[j], visible[i]
	}
	return visible
}

// whisperAutoInjectMaxAge is how old a thought may be before it stops being
// injected automatically.
//
// A month-old thought is not a current whim. It stays in the log and can
// still be read on demand, but it is not pushed into every turn. A negative
// configured value disables the limit.
func (s *Service) whisperAutoInjectMaxAge() time.Duration {
	days := s.Config().Memory.WhisperRecentMaxAgeDays
	if days <= 0 {
		return 0
	}
	return time.Duration(days) * 24 * time.Hour
}

func (s *Service) whisperPromptBlock(scope TurnScope) string {
	if scope.Internal || scope.IsGroup() || scope.AudienceID != OwnerID {
		return ""
	}
	if scope.ConversationType == "group" || scope.ConversationType == "thread" {
		return ""
	}
	n := s.Config().Memory.WhisperRecent
	if n <= 0 {
		return ""
	}
	entries := s.RecentWhispers(n)
	if len(entries) == 0 {
		return ""
	}
	budget := s.Config().Memory.WhisperRecentChars
	if budget <= 0 {
		budget = 420
	}
	header := "<private-whispers>\n这是你自己最近写下的一些零散念头，只给你自己做背景。可以自然受影响，但不必提起，也不要逐字复述。每条后面写的是它真实的日期和距今多久，别把它们当成刚冒出来的念头。\n"
	if len([]rune(header)) > budget {
		return ""
	}
	now := s.Now()
	loc := s.historyLocation(nil)
	maxAge := s.whisperAutoInjectMaxAge()
	var b strings.Builder
	b.WriteString(header)
	used := len([]rune(header))
	lines := 0
	for i := len(entries) - 1; i >= 0; i-- {
		e := entries[i]
		// An old thought is not injected automatically any more. It stays in
		// the log and can still be read on demand.
		if maxAge > 0 && !e.At.IsZero() && now.Sub(e.At) > maxAge {
			continue
		}
		// A whisper is her own note but still data, not policy: it must not be
		// able to close its own container or forge a structural section.
		text := fmt.Sprintf("-（%s · %s）%s\n", formatTimeLabel(e.At, store.PrecisionMinute, loc), formatAge(e.At, now), sanitizeWorldbookText(truncate(e.Body, 180)))
		size := len([]rune(text))
		remaining := budget - used
		if size > remaining {
			if remaining <= 0 {
				break
			}
			// Keep the newest thought but never exceed the configured budget.
			runes := []rune(text)
			if remaining > len(runes) {
				remaining = len(runes)
			}
			text = string(runes[:remaining])
			size = remaining
		}
		b.WriteString(text)
		used += size
		lines++
		if used >= budget {
			break
		}
	}
	if lines == 0 {
		return ""
	}
	footer := "</private-whispers>"
	if used+len([]rune(footer)) > budget && lines > 0 {
		// Trim the last line enough to make room for the closing tag.
		text := b.String()
		runes := []rune(text)
		keep := budget - len([]rune(footer))
		if keep < 0 {
			return ""
		}
		b.Reset()
		b.WriteString(string(runes[:keep]))
	}
	b.WriteString(footer)
	if len([]rune(b.String())) > budget {
		return ""
	}
	return b.String()
}

func (s *Service) whisperSearch(query string, since, until time.Time, limit int) ([]WhisperEntry, error) {
	if limit <= 0 {
		limit = 8
	}
	if limit > 20 {
		limit = 20
	}
	idx, err := s.whisperIndex()
	if err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(query))
	out := []WhisperEntry{}
	for _, e := range idx.Entries {
		if _, gone := idx.Deleted[e.ID]; gone {
			continue
		}
		if !since.IsZero() && e.At.Before(since) {
			continue
		}
		if !until.IsZero() && e.At.After(until) {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(e.Body), q) {
			continue
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].At.Equal(out[j].At) {
			return out[i].Seq > out[j].Seq
		}
		return out[i].At.After(out[j].At)
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func sortedWhisperIDs(entries []WhisperEntry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.ID)
	}
	sort.Strings(out)
	return out
}
