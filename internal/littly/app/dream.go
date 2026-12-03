package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/llm"
	"github.com/felinics/memoh/internal/littly/store"
)

const dreamSystemPrompt = `你在整理她最近的经历。只输出 JSON，不要其他文字：
{"memories":[{"domain":"life|feelings|thoughts|plans|knowledge|routines","kind":"episodic|semantic|social|reflection","title":"标题","body":"1-3句","importance":1-5,"visibility":"private|relationship","assertion":"event|user_statement|other_statement|agent_feeling|inference|plan|promise","people_ids":["..."],"source_ids":["消息id"],"derived_from":["..."],"event_time":"YYYY-MM-DD 或 YYYY-MM-DDTHH:MM，可空","target_time":"YYYY-MM-DD，可空（计划/约定的目标时间）","time_precision":"exact|minute|hour|day|unknown","uncertainty":"可选"}],
 "threads":[{"title":"未完成的事","summary":"一句现状","next_step":"下一步","people_ids":["..."]}],
 "reflections":[{"title":"我最近好像…","body":"一句反思","importance":1-2}]}
规则：
- 只根据给出的记录；不要编造。模型推测要标 inference/agent_feeling，不能当事实。
- 用户说的话标 user_statement；别人的转述标 other_statement；真实发生的事才标 event。
- 每条记录都有自己的时间。同一段记录里的"昨天/明天/上周"按那一条记录自己的时间理解，不要套用同一批里别的时间，也不要套用你此刻的时间。
- event_time 只在记录里明确出现日期时才写；没有明确日期就留空，不要猜一个精确时刻。time_precision 写你能确认的精度：只说到天就写 day，说到分钟就写 minute。
- assertion 是 plan 或 promise 时，event_time 写这句话被说出的时间（用来源记录的时间），把约定的那个日期写进 target_time；target_time 是目标，不是已经发生的事。
- 过去的计划不等于已经执行。过期的计划照原样记，模型会自己标出它已过期。
- 你有一个私密碎念日志，但这里没有粘贴内容。只有当你判断与这段记录确实相关时，才调用 whisper_search 查询；不要为了填内容去翻。引用时把碎念 id 放进 derived_from。
- 仅凭碎念形成的长期记忆必须是 private、低重要度，并保留不确定性。
- 没有值得记的就返回空数组；不要为了产出而硬写。`

type dreamGroup struct {
	Key            string
	PeopleID       string
	Channel        string
	ConversationID string
	Messages       []store.Message
	NewestAt       time.Time
}

type dreamExtraction struct {
	Memories []struct {
		Domain      string   `json:"domain"`
		Kind        string   `json:"kind"`
		Title       string   `json:"title"`
		Body        string   `json:"body"`
		Importance  int      `json:"importance"`
		Visibility  string   `json:"visibility"`
		Assertion   string   `json:"assertion"`
		PeopleIDs   []string `json:"people_ids"`
		SourceIDs   []string `json:"source_ids"`
		DerivedFrom []string `json:"derived_from"`
		EventTime   string   `json:"event_time"`
		TargetTime  string   `json:"target_time"`
		Precision   string   `json:"time_precision"`
		Uncertainty string   `json:"uncertainty"`
	} `json:"memories"`
	Threads []struct {
		Title     string   `json:"title"`
		Summary   string   `json:"summary"`
		NextStep  string   `json:"next_step"`
		PeopleIDs []string `json:"people_ids"`
	} `json:"threads"`
	Reflections []struct {
		Title      string `json:"title"`
		Body       string `json:"body"`
		Importance int    `json:"importance"`
	} `json:"reflections"`
}

// dreamCommand turns a dream candidate into the same command shape every other
// writer uses. The intent is reflect: a dream is consolidation, not a human
// asking her to remember something.
func dreamCommand(mem store.Memory, requestKey string) MemoryCommand {
	return MemoryCommand{
		Intent:             IntentReflect,
		Title:              mem.Title,
		Body:               mem.Body,
		Domain:             mem.Domain,
		Kind:               mem.Kind,
		Assertion:          mem.Assertion,
		Confidence:         mem.Confidence,
		Importance:         mem.Importance,
		Visibility:         mem.Visibility,
		VisibilityPeopleID: mem.VisibilityPeopleID,
		PeopleIDs:          mem.PeopleIDs,
		SourceIDs:          mem.SourceIDs,
		DerivedFrom:        mem.DerivedFrom,
		EventTime:          mem.EventTime,
		EventTimeKnown:     mem.EventTimeKnown,
		TimePrecision:      mem.TimePrecision,
		KnownTime:          mem.KnownTime,
		TargetTime:         mem.TargetTime,
		ValidFrom:          mem.ValidFrom,
		ValidUntil:         mem.ValidUntil,
		RequestKey:         requestKey,
		Origin:             mem.Source,
	}
}

// dreamSourceHash is the hash a Dream group records for one source message.
//
// One function decides it, so the hash written into the checkpoint is the
// same hash read back on the next pass. A message that came from the archive
// carries its own source version; a synthesized one is hashed here.
func dreamSourceHash(m store.Message) string {
	if m.SourceVersion != "" {
		return m.SourceVersion
	}
	raw, _ := json.Marshal([]any{m.ID, m.PeopleID, m.Channel, m.ConversationID, m.Role, m.Content, m.At.UTC().Format(time.RFC3339Nano)})
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("%x", sum[:])
}

func dreamSourceMap(st *store.State) map[string]any {
	out, _ := st.Meta["dream_sources"].(map[string]any)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

const dreamScanPageSize = 2000

// dreamScanSeq reads the incremental scan cursor. Missing or malformed values
// mean "scan from the start", which is slower but never skips a source.
func dreamScanSeq(st *store.State) int64 {
	switch v := st.Meta["dream_scan_seq"].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	}
	return 0
}

func dreamProcessedSet(st *store.State) map[string]bool {
	out := map[string]bool{}
	if raw, ok := st.Meta["dream_processed"].([]any); ok {
		for _, v := range raw {
			if id, ok := v.(string); ok {
				out[id] = true
			}
		}
	}
	return out
}

// RunDream is a resumable, idempotent consolidation pass. It only advances the
// per-message source checkpoint after a group succeeds, so a provider failure or
// crash retries exactly the unfinished work.
func (s *Service) RunDream(ctx context.Context) (d store.Dream, runErr error) {
	d = store.Dream{ID: store.NewID("dream"), StartedAt: s.Now(), Status: "running", Stats: map[string]any{}}
	if err := s.st.Mutate(func(st *store.State) error {
		for _, old := range st.Dreams {
			if old.Status == "running" {
				return fmt.Errorf("dream already running")
			}
		}
		st.Dreams = append(st.Dreams, d)
		return nil
	}); err != nil {
		return d, err
	}
	defer func() {
		ended := s.Now()
		d.EndedAt = &ended
		d.Status = "ok"
		if runErr != nil {
			d.Status = "failed"
			d.Summary = runErr.Error()
		}
		if d.Stats == nil {
			d.Stats = map[string]any{}
		}
		if reportErr := s.writeDreamReport(d); reportErr != nil {
			d.Stats["report_error"] = reportErr.Error()
			if steps, ok := d.Stats["steps"].(map[string]any); ok {
				steps["report"] = "failed"
			}
			d.Summary = strings.TrimSpace(d.Summary + "（Dream 报告写入失败）")
		}
		err := s.st.Mutate(func(st *store.State) error {
			for i := range st.Dreams {
				if st.Dreams[i].ID == d.ID {
					st.Dreams[i] = d
				}
			}
			// A dream is background activity. It is tracked on its own clock
			// and never counts as human contact.
			ran := s.Now()
			st.Runtime.LastDreamAt = &ran
			st.Runtime.LastBackgroundActivityAt = &ran
			return nil
		})
		if err != nil {
			runErr = fmt.Errorf("finish dream: %w", err)
		}
	}()

	st := s.st.Snapshot()
	console, _ := readConsole(&st)
	sources := dreamSourceMap(&st)
	processed := dreamProcessedSet(&st)
	cfg := s.Config().Memory

	groups := map[string]*dreamGroup{}
	// The Dream pass reads the source archive in bounded pages, oldest first,
	// starting after the last consumed source. A lifetime of conversation can
	// no longer hide new messages behind an arbitrary row cap: the cursor
	// advances only past sources this pass actually consumed.
	scanFrom := dreamScanSeq(&st)
	pageSize := s.dreamPageSize
	if pageSize <= 0 {
		pageSize = dreamScanPageSize
	}
	const maxScanPerPass = 4000
	scanCursor := scanFrom
	lastScanned := scanFrom
	var deferredFrom int64
	considered := 0
scanLoop:
	for {
		page := s.archiveMessages(store.ArchiveQuery{
			Roles: []string{"user", "assistant"}, Ascending: true,
			AfterSeq: scanCursor, Limit: pageSize,
		})
		if len(page) == 0 {
			break
		}
		for _, m := range page {
			if m.Seq > scanCursor {
				scanCursor = m.Seq
			}
			lastScanned = scanCursor
			if considered >= maxScanPerPass {
				// Leave this source for the next pass; the cursor is pinned just
				// before it, so it cannot be skipped.
				deferredFrom = m.Seq
				break scanLoop
			}
			considered++
			if m.ID == "" || console.DeletedMessages[m.ID] || isScheduledControlText(m.Content) {
				continue
			}
			hash := dreamSourceHash(m)
			if prior, ok := sources[m.ID].(string); ok {
				if prior == hash {
					continue
				}
				// Changed source: derive-and-invalidate before re-extracting.
				if err := s.invalidateMessages([]string{m.ID}, "message_revised"); err != nil {
					return d, err
				}
			} else if processed[m.ID] {
				// Legacy checkpoint without a hash. Treat it as consumed but do
				// not pretend an edit can be detected; the next edit invalidates it.
				continue
			}
			key := m.PeopleID + "\x00" + m.Channel + "\x00" + m.ConversationID
			g := groups[key]
			if g == nil {
				g = &dreamGroup{Key: key, PeopleID: m.PeopleID, Channel: m.Channel, ConversationID: m.ConversationID}
				groups[key] = g
			}
			g.Messages = append(g.Messages, m)
			if m.At.After(g.NewestAt) {
				g.NewestAt = m.At
			}
		}
		if len(page) < pageSize {
			break
		}
	}
	keys := make([]string, 0, len(groups))
	for k := range groups {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return groups[keys[i]].Messages[0].At.Before(groups[keys[j]].Messages[0].At) })
	maxGroups := cfg.DreamMaxGroups
	if maxGroups <= 0 {
		maxGroups = 12
	}
	maxMessages := cfg.DreamMaxMessages
	if maxMessages <= 0 {
		maxMessages = 240
	}
	maxChars := cfg.DreamMaxChars
	if maxChars <= 0 {
		maxChars = 60000
	}
	selectedGroups := keys
	budgetExhausted := false
	if len(selectedGroups) > maxGroups {
		selectedGroups = selectedGroups[:maxGroups]
		budgetExhausted = true
	}
	stats := map[string]any{"groups_seen": len(keys), "budget_exhausted": budgetExhausted}
	extracted, duplicates, updatedPeople, threadUpdates, reflections, failedCandidates := 0, 0, 0, 0, 0, 0
	usedMessages, usedChars := 0, 0
	var whisperRefs []string
	addedIDs := []string{}
	dreamLoc := s.dreamLocation()

	for _, key := range selectedGroups {
		if err := ctx.Err(); err != nil {
			return d, err
		}
		group := groups[key]
		sort.SliceStable(group.Messages, func(i, j int) bool { return group.Messages[i].At.Before(group.Messages[j].At) })
		var msgs []store.Message
		var transcript strings.Builder
		ids := []string{}
		groupChars := 0
		for _, m := range group.Messages {
			size := len([]rune(m.Content))
			if usedMessages >= maxMessages || usedChars+size > maxChars {
				budgetExhausted = true
				break
			}
			msgs = append(msgs, m)
			ids = append(ids, m.ID)
			usedMessages++
			usedChars += size
			groupChars += size
			// Every record carries its own time and its own precision, so the
			// model can resolve a relative date inside that record against
			// that record's moment.
			fmt.Fprintf(&transcript, "id=%s person=%s channel=%s conversation=%s time=%s precision=%s role=%s: %s\n",
				m.ID, m.PeopleID, m.Channel, m.ConversationID,
				dreamTimeStamp(m, dreamLoc), messagePrecision(m), m.Role, truncate(m.Content, 1200))
		}
		if len(msgs) == 0 {
			continue
		}
		extraction, refs, err := s.dreamExtract(ctx, transcript.String(), group, ids)
		if err != nil {
			return d, fmt.Errorf("dream extract %s: %w", group.Key, err)
		}
		whisperRefs = append(whisperRefs, refs...)
		version := ""
		for _, m := range msgs {
			version += m.ID + ":" + dreamSourceHash(m) + ";"
		}
		for i, cand := range extraction.Memories {
			title := strings.TrimSpace(cand.Title)
			body := strings.TrimSpace(cand.Body)
			if title == "" || body == "" {
				continue
			}
			domain := strings.TrimSpace(cand.Domain)
			if domain == "" {
				domain = "life"
			}
			kind := strings.TrimSpace(cand.Kind)
			if kind == "" {
				kind = "episodic"
			}
			derived := cleanDerived(cand.DerivedFrom, refs)
			assertion := cand.Assertion
			if assertion == "" {
				assertion = "event"
			}
			visibility := "relationship"
			peopleIDs := append([]string(nil), cand.PeopleIDs...)
			switch cand.Visibility {
			case "private":
				visibility = "private"
			case "public":
				// Only impersonal knowledge/routine facts from the owner's own
				// conversation may become public. A "knowledge" fact learned in
				// Alice's or a group conversation is still Alice's/group context.
				if len(peopleIDs) == 0 && (cand.Domain == "knowledge" || cand.Domain == "routines") &&
					!dreamGroupIsGroup(group, msgs) && group.PeopleID == OwnerID {
					visibility = "public"
				}
			}
			visibilityPerson := group.PeopleID
			if dreamGroupIsGroup(group, msgs) {
				// Group conversation content never becomes a person's private
				// relationship memory. It stays her own private note unless the
				// model had an independent basis (still private here).
				visibility = "private"
				visibilityPerson = ""
			} else if visibility == "relationship" && visibilityPerson == "" {
				visibility = "private"
			}
			if visibility == "relationship" {
				peopleIDs = appendUnique(peopleIDs, group.PeopleID)
			}
			if len(derived) > 0 {
				visibility = "private"
				visibilityPerson = ""
				assertion = "agent_feeling"
				if cand.Importance > 2 {
					cand.Importance = 2
				}
				if cand.Uncertainty == "" {
					cand.Uncertainty = "基于私密碎念的推测，未必是事实"
				}
			}
			sourceIDs := []string{}
			for _, sid := range cand.SourceIDs {
				if contains(ids, sid) {
					sourceIDs = append(sourceIDs, sid)
				}
			}
			if len(sourceIDs) == 0 {
				sourceIDs = ids
			}
			importance := cand.Importance
			if importance < 1 || importance > 5 {
				importance = 3
			}
			digest := sha256.Sum256([]byte(group.Key + "\x00" + version + "\x00" + fmt.Sprint(i) + "\x00" + title + "\x00" + body + "\x00" + strings.Join(derived, ",")))
			// The event time is resolved per fact, against the record the fact
			// came from. The batch's newest timestamp is never stamped onto
			// every event in the batch.
			eventAt, precision, target, eventKnown := dreamEventTime(cand.EventTime, cand.TargetTime, cand.Precision, assertion, sourceIDs, msgs, dreamLoc)
			mem := store.Memory{
				ID: fmt.Sprintf("mem_dream_%x", digest[:16]), Domain: domain, Kind: kind,
				Title: title, Body: body, Importance: importance, Visibility: visibility,
				VisibilityPeopleID: visibilityPerson, PeopleIDs: peopleIDs,
				Source: "dream:" + strings.Join(sourceIDs, ","), SourceIDs: sourceIDs, SourceVersion: fmt.Sprintf("%x", sha256.Sum256([]byte(version))),
				Assertion: assertion, Confidence: 0.7, Uncertainty: cand.Uncertainty,
				DerivedFrom: derived, EventTime: eventAt, EventTimeKnown: eventKnown,
				TimePrecision: precision, TargetTime: target,
				KnownTime: s.Now(), RecordTime: s.Now(),
			}
			if len(derived) > 0 {
				mem.Confidence = 0.4
			}
			if err := validateDreamMemory(mem); err != nil {
				failedCandidates++
				continue
			}
			if candidateDuplicate(s.st.Snapshot().Memories, mem) {
				duplicates++
				continue
			}
			exists := false
			for _, prior := range s.st.Snapshot().Memories {
				if prior.ID == mem.ID {
					exists = true
					break
				}
			}
			if exists {
				continue
			}
			// Dream does not append to the memory slice itself. It submits the
			// same command shape every other writer uses, so a fact already
			// learned from one source gains evidence instead of becoming a
			// second record with a different id.
			// The request key is the input snapshot, not a per-run ordinal: a
			// retry of the same batch must not write twice, while a batch whose
			// source changed must not be mistaken for the earlier one.
			receipt, err := s.SubmitMemory(ctx, dreamCommand(mem, "dream:"+key+":"+mem.SourceVersion+":"+mem.ID))
			if err != nil {
				return d, err
			}
			if receipt.ResultKind == MemoryRejected {
				failedCandidates++
				continue
			}
			if receipt.MemoryID != "" && receipt.ResultKind == MemoryCreated {
				addedIDs = append(addedIDs, receipt.MemoryID)
			}
			extracted++
		}
		for _, th := range extraction.Threads {
			if strings.TrimSpace(th.Title) == "" {
				continue
			}
			if err := s.upsertDreamThread(th.Title, th.Summary, th.NextStep, th.PeopleIDs); err != nil {
				return d, err
			}
			threadUpdates++
		}
		for _, ref := range extraction.Reflections {
			if strings.TrimSpace(ref.Title) == "" || strings.TrimSpace(ref.Body) == "" {
				continue
			}
			importance := ref.Importance
			if importance < 1 || importance > 2 {
				importance = 2
			}
			mem := store.Memory{Domain: "thoughts", Kind: "reflection", Title: strings.TrimSpace(ref.Title), Body: strings.TrimSpace(ref.Body), Importance: importance, Visibility: "private", Source: "dream_reflection", SourceIDs: ids, DerivedFrom: ids, Assertion: "agent_feeling", Confidence: 0.5, EventTime: s.Now(), KnownTime: s.Now(), RecordTime: s.Now()}
			if err := validateDreamMemory(mem); err != nil {
				failedCandidates++
				continue
			}
			if candidateDuplicate(s.st.Snapshot().Memories, mem) {
				duplicates++
				continue
			}
			receipt, err := s.SubmitMemory(ctx, dreamCommand(mem, "dream-reflection:"+key+":"+mem.SourceVersion+":"+mem.ID))
			if err != nil {
				return d, err
			}
			if receipt.ResultKind == MemoryRejected {
				failedCandidates++
				continue
			}
			if receipt.MemoryID != "" && receipt.ResultKind == MemoryCreated {
				addedIDs = append(addedIDs, receipt.MemoryID)
			}
			reflections++
			_ = groupChars
		}
		// Only now is this group durable. A crash before this mutate retries it.
		if err := s.st.Mutate(func(current *store.State) error {
			sourcesNow := dreamSourceMap(current)
			for _, m := range msgs {
				sourcesNow[m.ID] = dreamSourceHash(m)
			}
			current.Meta["dream_sources"] = sourcesNow
			done, _ := current.Meta["dream_processed"].([]any)
			existing := map[string]bool{}
			for _, v := range done {
				if id, ok := v.(string); ok {
					existing[id] = true
				}
			}
			for _, id := range ids {
				if !existing[id] {
					done = append(done, id)
				}
			}
			current.Meta["dream_processed"] = done
			return nil
		}); err != nil {
			return d, err
		}
		for _, pid := range groupPeople(msgs) {
			if err := s.refreshPersonNotes(pid); err != nil {
				return d, err
			}
			updatedPeople++
		}
	}
	selfOK := false
	selfErr := ""
	if len(addedIDs) > 0 {
		if err := s.appendDreamSelfNote(addedIDs); err != nil {
			selfErr = err.Error()
		} else {
			selfOK = true
		}
	}
	if len(keys) > 0 {
		diarySummary := fmt.Sprintf("整理了 %d 组，记住 %d 条", len(selectedGroups), extracted)
		if _, err := s.addDiary("今天整理了一遍最近的经历，把该记住的收好。", "平静", diarySummary); err != nil {
			return d, err
		}
	}
	if budgetExhausted {
		stats["budget_exhausted"] = true
	}
	stats["extracted"] = extracted
	stats["duplicates"] = duplicates
	stats["reflections"] = reflections
	stats["failed_candidates"] = failedCandidates
	stats["people_updated"] = updatedPeople
	stats["threads_updated"] = threadUpdates
	stats["messages_used"] = usedMessages
	stats["whisper_refs"] = uniqueStrings(whisperRefs)
	selfStep := "skipped"
	if len(addedIDs) > 0 {
		if selfOK {
			selfStep = "ok"
		} else {
			selfStep = "failed"
			stats["self_error"] = selfErr
		}
	}
	stats["steps"] = map[string]any{"collect": "ok", "extract": "ok", "reflect": map[bool]string{true: "ok", false: "skipped"}[reflections > 0], "people": "ok", "self": selfStep, "report": "ok"}
	// Advance the scan cursor only up to the first source this pass left
	// unprocessed. A deferred group, a rejected batch or a failed group keeps
	// its sources visible to the next run instead of being skipped forever.
	if err := s.st.Mutate(func(current *store.State) error {
		if current.Meta == nil {
			current.Meta = map[string]any{}
		}
		done := dreamProcessedSet(current)
		watermark := lastScanned
		if deferredFrom > 0 {
			watermark = deferredFrom - 1
		}
		for _, g := range groups {
			for _, m := range g.Messages {
				if done[m.ID] {
					continue
				}
				if m.Seq-1 < watermark {
					watermark = m.Seq - 1
				}
			}
		}
		if watermark < scanFrom {
			watermark = scanFrom
		}
		current.Meta["dream_scan_seq"] = watermark
		return nil
	}); err != nil {
		return d, err
	}
	d.Stats = stats
	d.Summary = fmt.Sprintf("整理了 %d 组，记住 %d 条，反思 %d 条", len(selectedGroups), extracted, reflections)
	return d, nil
}

func dreamGroupIsGroup(group *dreamGroup, msgs []store.Message) bool {
	for _, m := range msgs {
		if strings.EqualFold(m.ConversationType, "group") || strings.EqualFold(m.ConversationType, "thread") {
			return true
		}
		if strings.HasPrefix(m.PeopleID, "group:") || strings.Contains(strings.ToLower(m.ConversationID), "group") {
			return true
		}
	}
	return strings.HasPrefix(group.PeopleID, "group:")
}

func validateDreamMemory(mem store.Memory) error {
	switch mem.Domain {
	case "life", "feelings", "thoughts", "plans", "knowledge", "routines":
	default:
		return fmt.Errorf("invalid dream memory domain")
	}
	switch mem.Kind {
	case "", "episodic", "semantic", "social", "reflection":
	default:
		return fmt.Errorf("invalid dream memory kind")
	}
	if strings.TrimSpace(mem.Title) == "" || strings.TrimSpace(mem.Body) == "" {
		return fmt.Errorf("empty dream memory")
	}
	probe := mem
	if err := normalizeMemoryScope(&probe); err != nil {
		return err
	}
	return nil
}

func groupPeople(msgs []store.Message) []string {
	var out []string
	for _, m := range msgs {
		if m.PeopleID != "" {
			out = appendUnique(out, m.PeopleID)
		}
	}
	return out
}

func appendUnique(list []string, value string) []string {
	for _, v := range list {
		if v == value {
			return list
		}
	}
	if strings.TrimSpace(value) == "" {
		return list
	}
	return append(list, value)
}

func uniqueStrings(list []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, v := range list {
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	sort.Strings(out)
	return out
}

func cleanDerived(derived, allowed []string) []string {
	allowedSet := map[string]bool{}
	for _, id := range allowed {
		allowedSet[id] = true
	}
	var out []string
	for _, id := range derived {
		id = strings.TrimSpace(id)
		if id != "" && allowedSet[id] {
			out = appendUnique(out, id)
		}
	}
	return out
}

func candidateDuplicate(existing []store.Memory, cand store.Memory) bool {
	for _, m := range existing {
		if !memoryActive(m) {
			continue
		}
		if m.SourceVersion != "" && m.SourceVersion == cand.SourceVersion && m.Title == cand.Title {
			return true
		}
		if nearDuplicateMemory(m, cand) {
			return true
		}
	}
	return false
}

func (s *Service) dreamExtract(ctx context.Context, transcript string, group *dreamGroup, ids []string) (dreamExtraction, []string, error) {
	client := s.LLM()
	if client == nil {
		return dreamExtraction{}, nil, fmt.Errorf("model not configured")
	}
	whisperTool := llm.Tool{Type: "function", Function: llm.FunctionDef{
		Name:        "whisper_search",
		Description: "按关键词/时间查自己的私密碎念；只在确实相关时查",
		Parameters:  schema(map[string]any{"query": pString("关键词，可空"), "since": pString("RFC3339 起始"), "until": pString("RFC3339 结束"), "limit": pInt("1-20")}),
	}}
	messages := []llm.Message{
		{Role: llm.RoleSystem, Content: dreamSystemPrompt},
		{Role: llm.RoleUser, Content: s.dreamTranscriptHeader(group) + transcript},
	}
	scope := TurnScope{ActorID: AgentSelfID, AudienceID: OwnerID, Channel: "internal", ConversationID: "dream", ConversationType: "internal", Internal: true}
	var refs []string
	for round := 0; round < 4; round++ {
		resp, err := client.Chat(ctx, llm.Request{Messages: messages, Tools: []llm.Tool{whisperTool}, Temperature: 0.3, MaxTokens: 1600})
		if err != nil {
			return dreamExtraction{}, nil, err
		}
		if len(resp.ToolCalls) == 0 {
			var out dreamExtraction
			if err := llm.ParseJSONInto(resp.Content, &out); err != nil {
				return dreamExtraction{}, nil, err
			}
			return out, refs, nil
		}
		messages = append(messages, llm.Message{Role: llm.RoleAssistant, Content: resp.Content, ToolCalls: resp.ToolCalls})
		for _, call := range resp.ToolCalls {
			if call.Function.Name != "whisper_search" {
				messages = append(messages, llm.Message{Role: llm.RoleTool, ToolCallID: call.ID, Content: "error: 只允许 whisper_search"})
				continue
			}
			result, err := s.execToolScope(ctx, "whisper_search", call.Function.Arguments, &scope)
			if err != nil {
				result = "error: " + err.Error()
			} else {
				var parsed struct {
					Entries []struct {
						ID string `json:"id"`
					} `json:"entries"`
				}
				if json.Unmarshal([]byte(result), &parsed) == nil {
					for _, e := range parsed.Entries {
						refs = appendUnique(refs, e.ID)
					}
				}
			}
			messages = append(messages, llm.Message{Role: llm.RoleTool, ToolCallID: call.ID, Content: result})
		}
	}
	return dreamExtraction{}, refs, fmt.Errorf("dream tool loop did not finish")
}

func (s *Service) upsertDreamThread(title, summary, nextStep string, people []string) error {
	now := nowUTC()
	title = strings.TrimSpace(title)
	return s.st.Mutate(func(st *store.State) error {
		for i := range st.Threads {
			if st.Threads[i].Title == title && st.Threads[i].Status != "done" {
				st.Threads[i].Summary = truncate(summary, 400)
				if strings.TrimSpace(nextStep) != "" {
					st.Threads[i].NextStep = truncate(nextStep, 200)
				}
				for _, p := range people {
					st.Threads[i].PeopleIDs = appendUnique(st.Threads[i].PeopleIDs, p)
				}
				st.Threads[i].UpdatedAt = now
				return nil
			}
		}
		st.Threads = append(st.Threads, store.Thread{ID: store.NewID("thread"), Title: title, Kind: "dream", Status: "open", Summary: truncate(summary, 400), NextStep: truncate(nextStep, 200), PeopleIDs: people, CreatedAt: now, UpdatedAt: now})
		return nil
	})
}

func (s *Service) refreshPersonNotes(peopleID string) error {
	if peopleID == "" || strings.HasPrefix(peopleID, "group:") {
		return nil
	}
	st := s.st.Snapshot()
	var notes []string
	for i := len(st.Memories) - 1; i >= 0 && len(notes) < 3; i-- {
		m := st.Memories[i]
		if !memoryActive(m) || m.Visibility == "private" || !contains(m.PeopleIDs, peopleID) {
			continue
		}
		notes = append(notes, m.Title)
	}
	note := ""
	if len(notes) > 0 {
		note = truncate(strings.Join(notes, "；"), 400)
	}
	return s.st.Mutate(func(current *store.State) error {
		for i := range current.People {
			if current.People[i].ID != peopleID {
				continue
			}
			current.People[i].Notes = note
			current.People[i].UpdatedAt = nowUTC()
			if current.People[i].CardMode == "full" {
				_, _ = s.vault.WritePersonCard(current.People[i], notes)
			}
			if current.Meta == nil {
				current.Meta = map[string]any{}
			}
			if stale, ok := current.Meta["derived.stale.people"].(map[string]any); ok {
				delete(stale, peopleID)
				current.Meta["derived.stale.people"] = stale
			}
			return nil
		}
		if current.Meta != nil {
			if stale, ok := current.Meta["derived.stale.people"].(map[string]any); ok {
				delete(stale, peopleID)
				current.Meta["derived.stale.people"] = stale
			}
		}
		return nil
	})
}

func (s *Service) appendDreamSelfNote(addedIDs []string) error {
	if len(addedIDs) == 0 {
		return nil
	}
	st := s.st.Snapshot()
	// SELF.md is embedded in every prompt, including conversations with other
	// people. Only public memory titles may enter it; relationship/private
	// material must stay out.
	var titles []string
	for _, id := range addedIDs {
		for _, m := range st.Memories {
			if m.ID == id && m.Visibility == "public" {
				titles = append(titles, m.Title)
			}
		}
	}
	if len(titles) == 0 {
		titles = []string{"最近有些只给自己的念头，没有要写进公开自述的新事"}
	}
	self, err := s.vault.ReadSelf()
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	day := s.LocalNow().Format("2006-01-02")
	line := "- " + day + " " + truncate(strings.Join(titles, "；"), 220) + "\n"
	const heading = "## 最近的变化"
	if strings.Contains(self, heading) {
		parts := strings.SplitN(self, heading, 2)
		body := parts[1]
		lines := strings.Split(strings.TrimSpace(body), "\n")
		kept := []string{}
		for _, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), "- ") && !strings.Contains(l, day) {
				kept = append(kept, l)
			}
		}
		if len(kept) > 10 {
			kept = kept[len(kept)-10:]
		}
		self = strings.TrimRight(parts[0], "\n") + "\n\n" + heading + "\n\n" + strings.Join(kept, "\n") + "\n" + line
	} else {
		self = strings.TrimRight(self, "\n") + "\n\n" + heading + "\n\n" + line
	}
	if err := s.vault.archiveMemoryVersion("SELF", []byte(self)); err != nil {
		return err
	}
	if err := s.vault.WriteSelf(self); err != nil {
		return err
	}
	return s.st.Mutate(func(st *store.State) error {
		if st.Meta == nil {
			st.Meta = map[string]any{}
		}
		st.Meta["derived.self_stale"] = false
		return nil
	})
}

func (s *Service) writeDreamReport(d store.Dream) error {
	st := s.st.Snapshot()
	_ = st
	day := s.LocalNow().Format("2006-01-02")
	var b strings.Builder
	fmt.Fprintf(&b, "# Dream %s\n\n", day)
	fmt.Fprintf(&b, "- 状态：%s\n- 摘要：%s\n- 开始：%s\n", d.Status, d.Summary, d.StartedAt.Format(time.RFC3339))
	if d.EndedAt != nil {
		fmt.Fprintf(&b, "- 结束：%s\n", d.EndedAt.Format(time.RFC3339))
	}
	for _, key := range []string{"groups_seen", "messages_used", "extracted", "duplicates", "failed_candidates", "reflections", "people_updated", "threads_updated", "budget_exhausted"} {
		if v, ok := d.Stats[key]; ok {
			fmt.Fprintf(&b, "- %s：%v\n", key, v)
		}
	}
	if refs, ok := d.Stats["whisper_refs"].([]string); ok && len(refs) > 0 {
		fmt.Fprintf(&b, "- 引用碎念：%s\n", strings.Join(refs, ", "))
	}
	_, err := s.vault.write(filepath.Join("_history", "dream", day+"-"+d.ID+".md"), b.String())
	return err
}
