package app

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/labstack/echo/v4"
)

func pngChunk(kind string, data []byte) []byte {
	out := make([]byte, len(data)+12)
	binary.BigEndian.PutUint32(out, uint32(len(data)))
	copy(out[4:], kind)
	copy(out[8:], data)
	binary.BigEndian.PutUint32(out[8+len(data):], crc32.ChecksumIEEE(out[4:8+len(data)]))
	return out
}
func cardCarrier(t *testing.T, metadata string) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	image := buf.Bytes()
	meta := pngChunk("tEXt", []byte("chara\x00"+base64.StdEncoding.EncodeToString([]byte(metadata))))
	out := append([]byte{}, image[:len(image)-12]...)
	out = append(out, meta...)
	return append(out, image[len(image)-12:]...)
}
func TestCharacterPNGRejectsIncompleteCorruptAndAmbiguousCarrier(t *testing.T) {
	good := cardCarrier(t, `{"name":"valid","personality":"new-self"}`)
	badCRC := append([]byte{}, good...)
	badCRC[len(badCRC)-5] ^= 1
	// Keep a valid CRC but make the image huge: rejected before pixel allocation.
	huge := append([]byte{}, good...)
	binary.BigEndian.PutUint32(huge[16:20], 100000)
	binary.BigEndian.PutUint32(huge[20:24], 100000)
	binary.BigEndian.PutUint32(huge[29:33], crc32.ChecksumIEEE(huge[12:29]))
	// A correct chunk CRC does not prove the compressed pixel stream decodes.
	brokenPixels := append([]byte{}, good...)
	for offset := 8; offset+12 <= len(brokenPixels); {
		size := int(binary.BigEndian.Uint32(brokenPixels[offset:]))
		if string(brokenPixels[offset+4:offset+8]) == "IDAT" && size > 0 {
			brokenPixels[offset+8] ^= 0xff
			binary.BigEndian.PutUint32(brokenPixels[offset+8+size:offset+12+size], crc32.ChecksumIEEE(brokenPixels[offset+4:offset+8+size]))
			break
		}
		offset += size + 12
	}
	duplicate := append([]byte{}, good[:len(good)-12]...)
	duplicate = append(duplicate, pngChunk("tEXt", []byte("chara\x00"+base64.StdEncoding.EncodeToString([]byte(`{"name":"other"}`))))...)
	duplicate = append(duplicate, good[len(good)-12:]...)
	for name, data := range map[string][]byte{
		"truncated-iend": good[:len(good)-12], "bad-crc": badCRC, "huge-image": huge,
		"duplicate-card": duplicate, "invalid-pixel-stream": brokenPixels, "trailing-junk": append(append([]byte{}, good...), 1),
		"wrong-field-type": cardCarrier(t, `{"name":"valid","personality":123}`),
		"wrong-wrapper":    cardCarrier(t, `{"data":"wrong"}`),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := consolePNGCard(data); err == nil {
				t.Fatal("malformed carrier accepted")
			}
		})
	}
	if _, err := consolePNGCard(good); err != nil {
		t.Fatalf("valid card rejected: %v", err)
	}
}
func TestCharacterInvalidPNGImportPreservesPersona(t *testing.T) {
	s := newTestService(t)
	before := s.Config()
	selfBefore, err := s.vault.ReadSelf()
	if err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	NewHandler(s).Register(e)
	carrier := cardCarrier(t, `{"name":"must-not-apply","personality":"must-not-apply"}`)
	carrier = carrier[:len(carrier)-12]
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", "bad.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(carrier); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := authenticatedTestRequest(http.MethodPost, "/littly/api/characters/import-png", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	rec := httptest.NewRecorder()
	e.ServeHTTP(rec, request)
	if rec.Code != 400 {
		t.Fatalf("bad import status=%d body=%s", rec.Code, rec.Body.String())
	}
	selfAfter, err := s.vault.ReadSelf()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, s.Config()) || selfAfter != selfBefore {
		t.Fatal("invalid import changed persona or SELF")
	}
}
