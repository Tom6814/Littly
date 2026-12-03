package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"gopkg.in/yaml.v3"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/felinics/memoh/internal/littly/store"
)

// Vault is the Markdown source of truth for her memory. The JSON store keeps a
// searchable index; every write here is atomic and path-jailed.
type Vault struct {
	dir string
	mu  sync.Mutex
}

func NewVault(dir string) (*Vault, error) {
	if dir == "" {
		return nil, fmt.Errorf("vault dir required")
	}
	for _, sub := range []string{"", "people", "domains/life", "domains/feelings", "domains/thoughts", "domains/plans", "domains/knowledge", "domains/routines", "threads", "diary", "whispers", "_staging", "_history"} {
		if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
			return nil, err
		}
	}
	return &Vault{dir: dir}, nil
}

func (v *Vault) Dir() string { return v.dir }

func (v *Vault) safePath(rel string) (string, error) {
	if filepath.IsAbs(rel) {
		return "", fmt.Errorf("absolute vault path denied")
	}
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path denied")
	}
	root, err := filepath.Abs(v.dir)
	if err != nil {
		return "", err
	}
	p := filepath.Join(root, clean)
	// Reject symlinks at every existing component, including the final file.
	cur := root
	parts := strings.Split(clean, string(filepath.Separator))
	if info, err := os.Lstat(root); err != nil {
		return "", err
	} else if info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("vault symlink denied")
	}
	for _, part := range parts {
		cur = filepath.Join(cur, part)
		info, err := os.Lstat(cur)
		if err == nil && info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("vault symlink denied")
		}
		if err != nil && !os.IsNotExist(err) {
			return "", err
		}
	}
	return p, nil
}

func (v *Vault) write(rel, content string) (string, error) {
	p, err := v.safePath(rel)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".memory-*")
	if err != nil {
		return "", err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.WriteString(content); err != nil {
		f.Close()
		return "", err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, p); err != nil {
		return "", err
	}
	return p, nil
}

func (v *Vault) MemoryPath(m store.Memory) string {
	return filepath.Join("domains", m.Domain, m.ID+".md")
}

func (v *Vault) WriteMemory(m store.Memory) (string, error) {
	// JSON is valid YAML and preserves identifiers, newlines and provenance exactly.
	raw, err := json.Marshal(m)
	if err != nil {
		return "", err
	}
	return v.write(v.MemoryPath(m), "---\n"+string(raw)+"\n---\n\n"+m.Body+"\n")
}

func (v *Vault) WriteSelf(text string) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	_, err := v.write("SELF.md", text)
	return err
}

func (v *Vault) ReadSelf() (string, error) {
	p, err := v.safePath("SELF.md")
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(p)
	return string(b), err
}

func (v *Vault) EnsureSelf(text string) error {
	p, err := v.safePath("SELF.md")
	if err != nil {
		return err
	}
	if _, statErr := os.Stat(p); statErr == nil {
		return nil
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	_, err = v.write("SELF.md", "# SELF\n\n"+text+"\n")
	return err
}

func (v *Vault) WritePersonCard(p store.Person, notes []string) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "---\nid: %s\ndisplay_name: %s\nrelationship: %s\ntier: %s\ncloseness: %d\nimportant: %t\nupdated_at: %s\n---\n\n", p.ID, quoteYAML(p.DisplayName), p.Relationship, p.Tier, p.Closeness, p.Important, time.Now().UTC().Format(time.RFC3339))
	b.WriteString("## 她是谁\n\n")
	if p.Brief != "" {
		b.WriteString(p.Brief + "\n\n")
	} else {
		b.WriteString("（还不太了解）\n\n")
	}
	b.WriteString("## 我们的关系\n\n")
	fmt.Fprintf(&b, "- 关系：%s\n- 亲密度：%d\n- 重要：%t\n\n", p.Relationship, p.Closeness, p.Important)
	b.WriteString("## 边界与雷区\n\n")
	if p.Boundaries != "" {
		b.WriteString(p.Boundaries + "\n\n")
	} else {
		b.WriteString("（暂无）\n\n")
	}
	b.WriteString("## 最近变化\n\n")
	if len(notes) == 0 {
		b.WriteString("（暂无）\n")
	}
	for _, n := range notes {
		b.WriteString("- " + n + "\n")
	}
	return v.write(filepath.Join("people", p.ID+".md"), b.String())
}

// RebuildAcquaintances regenerates people/acquaintances.md from the index.
func (v *Vault) RebuildAcquaintances(people []store.Person) error {
	var rows []store.Person
	for _, p := range people {
		if p.Tier == "acquaintance" {
			rows = append(rows, p)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].DisplayName < rows[j].DisplayName })
	var b strings.Builder
	b.WriteString("# 泛泛之交\n\n> 一行一人，由 Dream 维护；90 天无互动会淡出。\n\n")
	for _, p := range rows {
		last := "—"
		if p.LastInteractionAt != nil {
			last = p.LastInteractionAt.Format("2006-01-02")
		}
		fmt.Fprintf(&b, "- %s（%s）· 最后 %s · %s\n", p.DisplayName, p.Channel, last, p.Brief)
	}
	_, err := v.write("people/acquaintances.md", b.String())
	return err
}

func quoteYAML(s string) string {
	if s == "" {
		return `""`
	}
	if strings.ContainsAny(s, ":#\n\"") {
		return fmt.Sprintf("%q", s)
	}
	return s
}

func nowUTC() time.Time { return time.Now().UTC() }

// tokenize is a deliberately small relevance tokenizer: CJK bigrams plus
// latin words. It is enough for a single-user vault.
func tokenize(s string) []string {
	s = strings.ToLower(s)
	var out []string
	var word []rune
	flush := func() {
		if len(word) > 0 {
			out = append(out, string(word))
			word = word[:0]
		}
	}
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if r > unicode.MaxASCII {
				flush()
				out = append(out, string(r))
			} else {
				word = append(word, r)
			}
		} else {
			flush()
		}
	}
	flush()
	// CJK bigrams over adjacent CJK runes.
	runes := []rune(s)
	for i := 0; i+1 < len(runes); i++ {
		if runes[i] > unicode.MaxASCII && runes[i+1] > unicode.MaxASCII {
			out = append(out, string(runes[i:i+2]))
		}
	}
	return out
}

// RebuildMemoryIndex restores searchable memories from Markdown and honors
// durable deletion markers even when state.json was lost.
func (s *Service) RebuildMemoryIndex() error {
	s.vault.mu.Lock()
	var recovered []store.Memory
	deleted := map[string]bool{}
	err := filepath.WalkDir(filepath.Join(s.vault.dir, "domains"), func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("vault symlink denied: %s", path)
		}
		if d.IsDir() {
			return nil
		}
		if strings.HasSuffix(path, ".md.deleted") {
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if id := strings.TrimSpace(string(raw)); id != "" {
				deleted[id] = true
			}
			return nil
		}
		if !strings.HasSuffix(path, ".md") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		parts := strings.SplitN(string(raw), "---\n", 3)
		if len(parts) != 3 || parts[0] != "" {
			return fmt.Errorf("invalid memory frontmatter: %s", path)
		}
		var m store.Memory
		// Current records use JSON; accept the original YAML representation as well.
		if err := json.Unmarshal([]byte(parts[1]), &m); err != nil {
			var old struct {
				ID                 string    `yaml:"id"`
				Domain             string    `yaml:"domain"`
				Kind               string    `yaml:"kind"`
				Title              string    `yaml:"title"`
				EventTime          time.Time `yaml:"event_time"`
				RecordTime         time.Time `yaml:"record_time"`
				Importance         int       `yaml:"importance"`
				Visibility         string    `yaml:"visibility"`
				VisibilityPeopleID string    `yaml:"visibility_people"`
				PeopleIDs          []string  `yaml:"people"`
				Emotion            string    `yaml:"emotion"`
				Source             string    `yaml:"source"`
			}
			if err := yaml.Unmarshal([]byte(parts[1]), &old); err != nil {
				return err
			}
			m = store.Memory{ID: old.ID, Domain: old.Domain, Kind: old.Kind, Title: old.Title, EventTime: old.EventTime, RecordTime: old.RecordTime, Importance: old.Importance, Visibility: old.Visibility, VisibilityPeopleID: old.VisibilityPeopleID, PeopleIDs: old.PeopleIDs, Emotion: old.Emotion, Source: old.Source}
		}
		if m.ID == "" || m.Domain == "" {
			return fmt.Errorf("invalid memory identity: %s", path)
		}
		expected, err := s.vault.safePath(s.vault.MemoryPath(m))
		if err != nil {
			return err
		}
		actual, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		if expected != actual {
			return fmt.Errorf("memory path mismatch: %s", path)
		}
		if _, err := os.Stat(path + ".deleted"); err == nil {
			deleted[m.ID] = true
			return nil
		} else if !os.IsNotExist(err) {
			return err
		}
		m.Body = strings.TrimSuffix(strings.TrimPrefix(parts[2], "\n"), "\n")
		m.VaultPath = actual
		if err := normalizeMemoryScope(&m); err != nil {
			return err
		}
		recovered = append(recovered, m)
		return nil
	})
	s.vault.mu.Unlock()
	if err != nil {
		return err
	}
	if err := s.st.Mutate(func(st *store.State) error {
		for i := range st.Dreams {
			if st.Dreams[i].Status == "running" {
				ended := nowUTC()
				st.Dreams[i].Status = "failed"
				st.Dreams[i].EndedAt = &ended
				st.Dreams[i].Summary = "interrupted before restart"
			}
		}
		byID := map[string]store.Memory{}
		for _, m := range st.Memories {
			if deleted[m.ID] {
				continue
			}
			// PostgreSQL is the runtime authority for memories; the Markdown
			// file is the autobiography view. A temporarily missing file must
			// not delete a database row on restart.
			byID[m.ID] = m
		}
		for _, m := range recovered {
			byID[m.ID] = m
		}
		st.Memories = nil
		for _, m := range byID {
			st.Memories = append(st.Memories, m)
		}
		sort.Slice(st.Memories, func(i, j int) bool { return st.Memories[i].ID < st.Memories[j].ID })
		return nil
	}); err != nil {
		return err
	}
	if err := s.scrubSelfDerivedTitles(); err != nil {
		return err
	}
	if stale, _ := s.st.Snapshot().Meta["derived.self_stale"].(bool); stale {
		return s.rebuildSelfRecent()
	}
	return nil
}

// scrubSelfDerivedTitles removes legacy relationship/private titles that older
// Dream runs appended to SELF.md. SELF is embedded in every prompt, including
// conversations with other people, so a stale title is a cross-person leak.
func (s *Service) scrubSelfDerivedTitles() error {
	self, err := s.vault.ReadSelf()
	if err != nil {
		return err
	}
	var forbidden []string
	for _, m := range s.st.Snapshot().Memories {
		if m.Visibility == "public" || strings.TrimSpace(m.Title) == "" {
			continue
		}
		forbidden = append(forbidden, m.Title)
	}
	if len(forbidden) == 0 {
		return nil
	}
	const heading = "## 最近的变化"
	idx := strings.Index(self, heading)
	if idx < 0 {
		return nil
	}
	prefix := self[:idx]
	lines := strings.Split(self[idx:], "\n")
	kept := make([]string, 0, len(lines))
	changed := false
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "- ") {
			leak := false
			for _, title := range forbidden {
				if strings.Contains(trimmed, title) {
					leak = true
					break
				}
			}
			if leak {
				changed = true
				continue
			}
		}
		kept = append(kept, line)
	}
	if !changed {
		return nil
	}
	next := strings.TrimRight(prefix, "\n") + "\n" + strings.Join(kept, "\n")
	if err := s.vault.archiveMemoryVersion("SELF", []byte(self)); err != nil {
		return err
	}
	return s.vault.WriteSelf(next)
}

func memoryVisible(m store.Memory, viewer string) bool {
	switch viewer {
	case AgentSelfID:
		return Viewer{Kind: "self", Internal: true}.Allows(m)
	case "":
		return Viewer{}.Allows(m)
	default:
		return Viewer{Kind: "person", PersonID: viewer}.Allows(m)
	}
}

func normalizeMemoryScope(m *store.Memory) error {
	if m.Visibility == "" {
		m.Visibility = "relationship"
		if len(m.PeopleIDs) == 0 {
			m.Visibility = "private"
		}
	}
	switch m.Visibility {
	case "public", "private":
	case "relationship":
		if m.VisibilityPeopleID == "" && len(m.PeopleIDs) == 1 {
			m.VisibilityPeopleID = m.PeopleIDs[0]
		}
		if m.VisibilityPeopleID == "" {
			return fmt.Errorf("relationship memory requires a viewer")
		}
	default:
		return fmt.Errorf("invalid memory visibility")
	}
	if m.Version <= 0 {
		m.Version = 1
	}
	if m.Status == "" {
		m.Status = "active"
	}
	switch m.Status {
	case "active", "superseded", "retracted", "invalidated", "expired":
	default:
		return fmt.Errorf("invalid memory status")
	}
	if m.Assertion == "" {
		m.Assertion = "event"
	}
	switch m.Assertion {
	case "event", "user_statement", "other_statement", "agent_feeling", "inference", "plan", "promise":
	default:
		return fmt.Errorf("invalid memory assertion")
	}
	if m.KnownTime.IsZero() {
		if !m.RecordTime.IsZero() {
			m.KnownTime = m.RecordTime
		} else {
			m.KnownTime = m.EventTime
		}
	}
	if m.Confidence == 0 {
		switch m.Assertion {
		case "inference", "agent_feeling":
			m.Confidence = 0.5
		default:
			m.Confidence = 0.8
		}
	}
	if m.Confidence < 0 {
		m.Confidence = 0
	}
	if m.Confidence > 1 {
		m.Confidence = 1
	}
	if m.UpdatedAt.IsZero() {
		m.UpdatedAt = nowUTC()
	}
	return nil
}

// persistMemory serializes the file and index update and compensates failed commits.
// A delete tombstone is written before the state commit. A restore removes the
// tombstone before the state commit: a crash can therefore resurrect a restored
// memory, but can never silently delete it again with a stale tombstone.
func (s *Service) persistMemory(m store.Memory, remove bool, mutate func(*store.State) error) error {
	s.vault.mu.Lock()
	defer s.vault.mu.Unlock()
	path, err := s.vault.safePath(s.vault.MemoryPath(m))
	if err != nil {
		return err
	}
	tombstone := path + ".deleted"
	old, readErr := os.ReadFile(path)
	if readErr != nil && !os.IsNotExist(readErr) {
		return readErr
	}
	if !remove && len(old) > 0 {
		if err := s.vault.archiveMemoryVersion(m.ID, old); err != nil {
			return err
		}
	}
	hadTombstone := false
	if _, statErr := os.Stat(tombstone); statErr == nil {
		hadTombstone = true
	}
	if remove {
		if _, err := s.vault.write(s.vault.MemoryPath(m)+".deleted", m.ID); err != nil {
			return err
		}
	} else {
		if _, err := s.vault.WriteMemory(m); err != nil {
			return err
		}
		// Restore is explicit: the tombstone must not outlive it. Removing it
		// before the state commit is the crash-safe order.
		if err := os.Remove(tombstone); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := s.st.Mutate(mutate); err != nil {
		var restore error
		if remove {
			restore = os.Remove(tombstone)
		} else {
			if os.IsNotExist(readErr) {
				restore = os.Remove(path)
			} else {
				_, restore = s.vault.write(s.vault.MemoryPath(m), string(old))
			}
			if hadTombstone {
				if _, tombErr := s.vault.write(s.vault.MemoryPath(m)+".deleted", m.ID); tombErr != nil {
					restore = errors.Join(restore, tombErr)
				}
			}
		}
		return errors.Join(err, restore)
	}
	if remove {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// persistMemoryPair writes the new revision and the superseded record, then
// commits both state changes at once. A failure restores both files, so the
// pair can never disagree with the state: no correction pointing at nothing and
// no superseded record without its replacement.
func (s *Service) persistMemoryPair(created, superseded store.Memory, mutate func(*store.State) error) error {
	s.vault.mu.Lock()
	defer s.vault.mu.Unlock()
	createdRel := s.vault.MemoryPath(created)
	oldRel := s.vault.MemoryPath(superseded)
	createdPath, err := s.vault.safePath(createdRel)
	if err != nil {
		return err
	}
	oldPath, err := s.vault.safePath(oldRel)
	if err != nil {
		return err
	}
	createdBefore, createdErr := os.ReadFile(createdPath)
	if createdErr != nil && !os.IsNotExist(createdErr) {
		return createdErr
	}
	oldBefore, oldErr := os.ReadFile(oldPath)
	if oldErr != nil && !os.IsNotExist(oldErr) {
		return oldErr
	}
	if len(oldBefore) > 0 {
		if err := s.vault.archiveMemoryVersion(superseded.ID, oldBefore); err != nil {
			return err
		}
	}
	restore := func() error {
		var out error
		if os.IsNotExist(createdErr) {
			if err := os.Remove(createdPath); err != nil && !os.IsNotExist(err) {
				out = errors.Join(out, err)
			}
		} else if _, err := s.vault.write(createdRel, string(createdBefore)); err != nil {
			out = errors.Join(out, err)
		}
		if os.IsNotExist(oldErr) {
			if err := os.Remove(oldPath); err != nil && !os.IsNotExist(err) {
				out = errors.Join(out, err)
			}
		} else if _, err := s.vault.write(oldRel, string(oldBefore)); err != nil {
			out = errors.Join(out, err)
		}
		return out
	}
	if _, err := s.vault.WriteMemory(created); err != nil {
		return err
	}
	if _, err := s.vault.WriteMemory(superseded); err != nil {
		return errors.Join(err, restore())
	}
	if err := s.st.Mutate(mutate); err != nil {
		return errors.Join(err, restore())
	}
	return nil
}

func (v *Vault) archiveMemoryVersion(id string, raw []byte) error {
	if id == "" || len(raw) == 0 {
		return nil
	}
	rel := filepath.Join("_history", "memories", id, nowUTC().Format("20060102T150405.000000000Z")+".md")
	_, err := v.write(rel, string(raw))
	return err
}
