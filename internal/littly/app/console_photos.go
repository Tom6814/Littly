package app

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

type consolePhoto struct {
	ID             string    `json:"id"`
	BotID          string    `json:"botId"`
	URL            string    `json:"url"`
	Caption        string    `json:"caption"`
	Tags           []string  `json:"tags"`
	Category       string    `json:"category"`
	SHA256         string    `json:"sha256"`
	Mime           string    `json:"mime"`
	SemanticStatus string    `json:"semanticStatus"`
	SemanticAt     time.Time `json:"semanticAt,omitempty"`
	SemanticError  string    `json:"semanticError,omitempty"`
	Meme           string    `json:"meme,omitempty"`
	CreatedAt      time.Time `json:"createdAt"`
	File           string    `json:"file"`
}

func (h *Handler) consolePhotos(c echo.Context, path string) error {
	method := c.Request().Method
	st := h.svc.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil {
		return consoleInternal(err)
	}
	if path == "photos" && method == "GET" {
		out := d.Photos
		if out == nil {
			out = []consolePhoto{}
		}
		return consoleOK(c, map[string]any{"photos": out})
	}
	if path == "photos" && method == "POST" {
		c.Request().Body = http.MaxBytesReader(c.Response(), c.Request().Body, 16<<20)
		file, err := c.FormFile("file")
		if err != nil {
			return consoleError(400)
		}
		src, err := file.Open()
		if err != nil {
			return consoleInternal(err)
		}
		defer src.Close()
		b, err := io.ReadAll(io.LimitReader(src, 12<<20+1))
		if err != nil {
			return consoleInternal(err)
		}
		if len(b) == 0 || len(b) > 12<<20 {
			return consoleError(413)
		}
		mime := http.DetectContentType(b)
		ext := ""
		switch mime {
		case "image/png":
			ext = ".png"
		case "image/jpeg":
			ext = ".jpg"
		case "image/gif":
			ext = ".gif"
		case "image/webp":
			ext = ".webp"
		default:
			return consoleError(415)
		}
		digest := sha256.Sum256(b)
		hash := hex.EncodeToString(digest[:])
		for _, photo := range d.Photos {
			if photo.SHA256 == hash {
				return consoleOK(c, map[string]any{"photo": photo, "deduplicated": true})
			}
		}
		dir := filepath.Join(h.svc.dataDir, "console-photos")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return consoleInternal(err)
		}
		name := hash + ext
		target := filepath.Join(dir, name)
		if err := os.WriteFile(target, b, 0600); err != nil {
			return consoleInternal(err)
		}
		photo := consolePhoto{ID: store.NewID("photo"), BotID: "owner", URL: "/littly/api/console/photos/file/" + name, Caption: c.FormValue("caption"), Tags: []string{}, SHA256: hash, Mime: mime, SemanticStatus: "none", CreatedAt: nowUTC(), File: name}
		if err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
			d.Photos = append([]consolePhoto{photo}, d.Photos...)
			return nil
		}); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"photo": photo, "deduplicated": false})
	}
	if strings.HasPrefix(path, "photos/file/") && method == "GET" {
		name := strings.TrimPrefix(path, "photos/file/")
		if filepath.Base(name) != name {
			return consoleError(400)
		}
		for _, photo := range d.Photos {
			if photo.File == name {
				c.Response().Header().Set("Content-Type", photo.Mime)
				c.Response().Header().Set("X-Content-Type-Options", "nosniff")
				return c.File(filepath.Join(h.svc.dataDir, "console-photos", name))
			}
		}
		return consoleError(404)
	}
	if path == "photos/analyze" {
		return h.consoleAnalyzePhotos(c)
	}
	if strings.HasPrefix(path, "photos/") {
		id := strings.TrimPrefix(path, "photos/")
		var patch map[string]any
		if method == "PATCH" {
			if err := consoleBody(c, &patch); err != nil {
				return err
			}
			for key := range patch {
				if key != "caption" && key != "tags" && key != "category" {
					return consoleError(400)
				}
			}
		} else if method != "DELETE" {
			return consoleError(405)
		}
		var out consolePhoto
		err := h.mutateConsole(func(d *consoleState, _ *store.State) error {
			for i, p := range d.Photos {
				if p.ID != id {
					continue
				}
				if method == "DELETE" {
					out = p
					d.Photos = append(d.Photos[:i], d.Photos[i+1:]...)
					return nil
				}
				if err := mergeConsole(&p, patch); err != nil {
					return consoleError(400)
				}
				d.Photos[i] = p
				out = p
				return nil
			}
			return consoleError(404)
		})
		if err != nil {
			return err
		}
		return consoleOK(c, map[string]any{"photo": out})
	}
	return consoleError(501)
}
