package app

// whisperPage is the single pagination/serialization of the private whisper log.
// The console compatibility contract and the native page both read it, so the
// two cannot disagree about hasMore, nextBefore or warnings.
func (s *Service) whisperPage(limit, before int, query string) (map[string]any, error) {
	entries, more, err := s.ListWhispers(limit, before, query)
	if err != nil {
		return nil, err
	}
	idx, _ := s.whisperIndex()
	warnings := []string{}
	if idx.CorruptTail {
		warnings = append(warnings, "日志尾部有一条未写完的记录，已忽略")
	}
	if len(idx.DuplicateIDs) > 0 {
		warnings = append(warnings, "日志里有重复 id，已保留第一条")
	}
	nextBefore := 0
	if len(entries) > 0 {
		nextBefore = entries[len(entries)-1].Seq
	}
	return map[string]any{
		"entries": entries, "hasMore": more, "nextBefore": nextBefore,
		"warnings": warnings, "path": s.vault.WhisperPath(),
	}, nil
}
