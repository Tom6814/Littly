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

	"github.com/labstack/echo/v4"
)

const characterPNGMaxBytes = 8 << 20
const characterPNGMaxPixels = 4 << 20

// Validate the complete carrier before accepting persona data. Metadata before
// truncated/corrupt image bytes is not proof of a usable character card.
func consolePNGCard(data []byte) (map[string]any, error) {
	reject := func() (map[string]any, error) { return nil, consoleError(400) }
	if len(data) < 8 || len(data) > characterPNGMaxBytes || !bytes.Equal(data[:8], []byte{137, 80, 78, 71, 13, 10, 26, 10}) {
		return reject()
	}
	var payload []byte
	ended := false
	for offset := 8; offset < len(data); {
		if offset+12 > len(data) {
			return reject()
		}
		size := int(binary.BigEndian.Uint32(data[offset:]))
		if size > 4<<20 || size < 0 || size > len(data)-offset-12 {
			return reject()
		}
		kind := string(data[offset+4 : offset+8])
		chunk := data[offset+8 : offset+8+size]
		checksum := binary.BigEndian.Uint32(data[offset+8+size : offset+12+size])
		if crc32.ChecksumIEEE(data[offset+4:offset+8+size]) != checksum {
			return reject()
		}
		if kind == "tEXt" && bytes.HasPrefix(chunk, []byte("chara\x00")) {
			if payload != nil {
				return reject()
			} // Ambiguous duplicate metadata is invalid.
			decoded, err := base64.StdEncoding.DecodeString(string(chunk[6:]))
			if err != nil {
				return reject()
			}
			payload = decoded
		}
		offset += size + 12
		if kind == "IEND" {
			if size != 0 || offset != len(data) {
				return reject()
			}
			ended = true
			break
		}
	}
	if !ended || len(payload) == 0 {
		return reject()
	}
	dimensions, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil || dimensions.Width <= 0 || dimensions.Height <= 0 || int64(dimensions.Width)*int64(dimensions.Height) > characterPNGMaxPixels {
		return reject()
	}
	if _, err := png.Decode(bytes.NewReader(data)); err != nil {
		return reject()
	}
	var card map[string]any
	if err := json.Unmarshal(payload, &card); err != nil || card == nil {
		return reject()
	}
	if wrapped, ok := card["data"]; ok {
		inner, ok := wrapped.(map[string]any)
		if !ok {
			return reject()
		}
		card = inner
	}
	// Only fields consumed by the host are accepted as strings; otherwise a
	// malformed import could silently retain half of the existing persona.
	for _, field := range []string{"name", "description", "personality", "scenario", "first_mes"} {
		if value, ok := card[field]; ok {
			if _, ok := value.(string); !ok {
				return reject()
			}
		}
	}
	return card, nil
}

func (h *Handler) consolePNG(c echo.Context, path string) error {
	return h.characterPNGHTTP(c, path, true)
}

func (h *Handler) characterPNGHTTP(c echo.Context, path string, compat bool) error {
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
		b, err := io.ReadAll(io.LimitReader(reader, characterPNGMaxBytes+1))
		if err != nil {
			return consoleInternal(err)
		}
		if len(b) > characterPNGMaxBytes {
			return consoleError(http.StatusRequestEntityTooLarge)
		}
		card, err := consolePNGCard(b)
		if err != nil {
			return err
		}
		name, _ := card["name"].(string)
		if strings.TrimSpace(name) == "" {
			return consoleError(400)
		}
		if err := h.svc.saveCharacter(&name, card, nil); err != nil {
			return consoleInternal(err)
		}

		if compat {
			return consoleOK(c, map[string]any{"character": h.consoleCharacter()})
		}
		return c.JSON(200, map[string]any{"character": h.consoleCharacter()})
	}
	return consoleError(501)
}
