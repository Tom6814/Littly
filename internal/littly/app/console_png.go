package app

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"

	"github.com/felinics/memoh/internal/littly/config"
	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

func consolePNGCard(data []byte) (map[string]any, error) {
	if len(data) < 8 || !bytes.Equal(data[:8], []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		return nil, consoleError(400)
	}
	for offset := 8; offset+12 <= len(data); {
		size := int(binary.BigEndian.Uint32(data[offset:]))
		if size > 4<<20 || size < 0 || offset+12+size > len(data) {
			return nil, consoleError(400)
		}
		kind := string(data[offset+4 : offset+8])
		chunk := data[offset+8 : offset+8+size]
		if kind == "tEXt" && bytes.HasPrefix(chunk, []byte("chara\x00")) {
			raw, err := base64.StdEncoding.DecodeString(string(chunk[6:]))
			if err != nil {
				return nil, consoleError(400)
			}
			var card map[string]any
			if err = json.Unmarshal(raw, &card); err != nil {
				return nil, consoleError(400)
			}
			if inner, ok := card["data"].(map[string]any); ok {
				return inner, nil
			}
			return card, nil
		}
		offset += size + 12
	}
	return nil, consoleError(400)
}
func (h *Handler) consolePNG(c echo.Context, path string) error {
	if path == "characters/owner/export-png" && c.Request().Method == "GET" {
		card := h.consoleCharacter()["card"]
		payload, err := json.Marshal(map[string]any{"spec": "chara_card_v2", "spec_version": "2.0", "data": card})
		if err != nil {
			return consoleInternal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 64, 64))
		for y := 0; y < 64; y++ {
			for x := 0; x < 64; x++ {
				img.Set(x, y, color.RGBA{245, 243, 240, 255})
			}
		}
		var buf bytes.Buffer
		if err = png.Encode(&buf, img); err != nil {
			return consoleInternal(err)
		}
		b := buf.Bytes()
		chunk := append([]byte("chara\x00"), []byte(base64.StdEncoding.EncodeToString(payload))...)
		encoded := make([]byte, len(chunk)+12)
		binary.BigEndian.PutUint32(encoded, uint32(len(chunk)))
		copy(encoded[4:], "tEXt")
		copy(encoded[8:], chunk)
		binary.BigEndian.PutUint32(encoded[8+len(chunk):], crc32.ChecksumIEEE(encoded[4:8+len(chunk)]))
		out := append(append(append([]byte{}, b[:len(b)-12]...), encoded...), b[len(b)-12:]...)
		c.Response().Header().Set("Content-Disposition", "attachment; filename=character.png")
		return c.Blob(200, "image/png", out)
	}
	if path == "characters/import-png" && c.Request().Method == "POST" {
		c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, 8<<20)
		file, err := c.FormFile("file")
		if err != nil {
			return consoleError(400)
		}
		reader, err := file.Open()
		if err != nil {
			return consoleInternal(err)
		}
		defer reader.Close()
		b, err := io.ReadAll(io.LimitReader(reader, 8<<20))
		if err != nil {
			return consoleInternal(err)
		}
		card, err := consolePNGCard(b)
		if err != nil {
			return err
		}
		name, _ := card["name"].(string)
		if strings.TrimSpace(name) == "" {
			return consoleError(400)
		}
		if err := h.svc.UpdateConfig(func(cfg *config.Config) {
			cfg.Person.Name = name
			if v, ok := card["description"].(string); ok {
				cfg.Person.Bio = v
			}
			if v, ok := card["personality"].(string); ok {
				cfg.Person.Self = v
			}
			if v, ok := card["scenario"].(string); ok {
				cfg.Person.Style = v
			}
		}); err != nil {
			return consoleInternal(err)
		}
		if err := h.svc.vault.WriteSelf(h.svc.Config().Person.Self); err != nil {
			return consoleInternal(err)
		}
		if err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
			if v, ok := card["first_mes"].(string); ok {
				d.FirstMessage = v
			}
			return nil
		}); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"character": h.consoleCharacter()})
	}
	return consoleError(501)
}
