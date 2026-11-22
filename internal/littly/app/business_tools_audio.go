package app

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/apperror"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func (s *Service) businessSpeak(ctx context.Context, text, emotion string) (string, error) {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > 4000 {
		return "", apperror.FieldInvalid("text", nil)
	}
	if emotion != "" && !strings.Contains("|happy|excited|calm|gentle|sad|angry|surprised|laughing|whisper|sigh|", "|"+emotion+"|") {
		return "", apperror.FieldInvalid("emotion", nil)
	}
	st := s.st.Snapshot()
	raw, _ := json.Marshal(st.Meta["voice.runtime"])
	var config map[string]any
	if err := json.Unmarshal(raw, &config); err != nil {
		return "", apperror.Wrap(apperror.CodeInternal, err, nil)
	}
	if config["enabled"] != true {
		return "", apperror.New(apperror.CodeHTTPConflict, nil)
	}
	setting := func(key, env, fallback string) string {
		if value, ok := config[key].(string); ok {
			return value
		}
		if value := os.Getenv(env); value != "" {
			return value
		}
		return fallback
	}
	key := setting("fish_api_key", "FISH_AUDIO_API_KEY", "")
	if key == "" {
		return "", apperror.New(apperror.CodeHTTPConflict, nil)
	}
	speed := 1.0
	if v, ok := config["speed"].(float64); ok {
		speed = v
	}
	temperature := 0.7
	if v, ok := config["temperature"].(float64); ok {
		temperature = v
	}
	if speed < 0.5 || speed > 2 || temperature < 0 || temperature > 1 {
		return "", apperror.FieldInvalid("voice", nil)
	}
	spoken := text
	if emotion != "" {
		spoken = "[" + emotion + "] " + text
	}
	body := map[string]any{"text": spoken, "temperature": temperature, "top_p": 0.7, "normalize": true, "format": "mp3", "chunk_length": 200, "latency": "balanced", "prosody": map[string]any{"speed": speed}}
	if ref := setting("reference_id", "FISH_AUDIO_REFERENCE_ID", ""); ref != "" {
		body["reference_id"] = ref
	}
	b, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.fish.audio/v1/tts", bytes.NewReader(b))
	if err != nil {
		return "", apperror.Wrap(apperror.CodeInternal, err, nil)
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("model", setting("model", "FISH_AUDIO_MODEL", "s2.1-pro-free"))
	client := &http.Client{Timeout: 60 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return "", apperror.Wrap(apperror.CodeInternal, err, nil)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", apperror.New(apperror.CodeInternal, nil)
	}
	audio, err := io.ReadAll(io.LimitReader(res.Body, (16<<20)+1))
	if err != nil {
		return "", apperror.Wrap(apperror.CodeInternal, err, nil)
	}
	if len(audio) == 0 || len(audio) > 16<<20 {
		return "", apperror.New(apperror.CodeInternal, nil)
	}
	// Fish returns MP3; reject JSON/HTML failures even when a provider sends 200.
	mime := http.DetectContentType(audio)
	if mime != "audio/mpeg" {
		return "", apperror.New(apperror.CodeInternal, nil)
	}
	name := store.NewID("audio") + ".mp3"
	dir := filepath.Join(s.dataDir, "business-audio")
	if err = os.MkdirAll(dir, 0700); err != nil {
		return "", apperror.Wrap(apperror.CodeInternal, err, nil)
	}
	if err = os.WriteFile(filepath.Join(dir, name), audio, 0600); err != nil {
		return "", apperror.Wrap(apperror.CodeInternal, err, nil)
	}
	url := "/littly/api/audio/" + name
	return jsonResult(map[string]any{"ok": true, "text": text, "audioUrl": url, "mime": "audio/mpeg", "artifact": map[string]any{"type": "audio", "url": url, "mimeType": "audio/mpeg"}}), nil
}

// BusinessAudio is mounted behind the owner's existing authenticated API group.
func (h *Handler) BusinessAudio(c echo.Context) error {
	name := c.Param("name")
	if filepath.Base(name) != name || !strings.HasPrefix(name, "audio_") || !strings.HasSuffix(name, ".mp3") || strings.ContainsAny(name, "\\\x00") {
		return apperror.FieldInvalid("name", nil)
	}
	path := filepath.Join(h.svc.dataDir, "business-audio", name)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return apperror.New(apperror.CodeHTTPNotFound, nil)
	}
	c.Response().Header().Set("Content-Type", "audio/mpeg")
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	c.Response().Header().Set("Cache-Control", "private, max-age=3600")
	return c.File(path)
}

// ConsumeBusinessMedia runs in the same transaction that persists the assistant
// message. It attaches prepared media exactly once to that real message.
func (s *Service) ConsumeBusinessMedia(st *store.State, convID, messageID string) {
	pending := businessMetaMap(st, "pending_message_media")
	raw, ok := pending[convID]
	if !ok {
		return
	}
	delete(pending, convID)
	st.Meta["pending_message_media"] = pending
	meta := businessMetaMap(st, "message_meta")
	entry := map[string]any{}
	if old, ok := meta[messageID]; ok {
		b, _ := json.Marshal(old)
		_ = json.Unmarshal(b, &entry)
	}
	entry["pieces"] = raw
	meta[messageID] = entry
	st.Meta["message_meta"] = meta
}

// ClearBusinessMedia discards artifacts from a failed or abandoned generation.
func (s *Service) ClearBusinessMedia(ctx context.Context, convID string) error {
	return s.st.Mutate(func(st *store.State) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		pending := businessMetaMap(st, "pending_message_media")
		delete(pending, convID)
		st.Meta["pending_message_media"] = pending
		return nil
	})
}

func businessMetaMap(st *store.State, key string) map[string]any {
	out := map[string]any{}
	b, _ := json.Marshal(st.Meta[key])
	_ = json.Unmarshal(b, &out)
	if out == nil {
		out = map[string]any{}
	}
	return out
}
func (s *Service) queueBusinessMedia(ctx context.Context, convID, kind, url, text string) error {
	return s.st.Mutate(func(st *store.State) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		pending := businessMetaMap(st, "pending_message_media")
		pieces := []map[string]any{}
		b, _ := json.Marshal(pending[convID])
		_ = json.Unmarshal(b, &pieces)
		if len(pieces) >= 10 {
			return apperror.New(apperror.CodeHTTPConflict, nil)
		}
		for _, piece := range pieces {
			if piece["url"] == url {
				return nil
			}
		}
		piece := map[string]any{"type": kind, "url": url, "text": text}
		if kind == "audio" {
			piece["audioUrl"] = url
			piece["mimeType"] = "audio/mpeg"
		} else {
			piece["imageUrl"] = url
		}
		pending[convID] = append(pieces, piece)
		st.Meta["pending_message_media"] = pending
		return nil
	})
}
