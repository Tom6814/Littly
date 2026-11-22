package app

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"os"
	"path/filepath"
	"strings"

	"github.com/labstack/echo/v4"
	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const mailDecodedLimit = 8 << 20

type decodedMailAttachment struct {
	Filename string `json:"filename"`
	Mime     string `json:"mime"`
	Size     int    `json:"size"`
	URL      string `json:"url,omitempty"`
	data     []byte
}
type decodedMail struct {
	From        string                  `json:"from"`
	To          string                  `json:"to"`
	Subject     string                  `json:"subject"`
	Date        string                  `json:"date"`
	MessageID   string                  `json:"messageId"`
	Text        string                  `json:"text"`
	HTML        string                  `json:"html"`
	Attachments []decodedMailAttachment `json:"attachments"`
}

func mailHeaderDecoded(value string) string {
	decoder := &mime.WordDecoder{CharsetReader: func(cs string, r io.Reader) (io.Reader, error) { return charset.NewReaderLabel(cs, r) }}
	decoded, err := decoder.DecodeHeader(value)
	if err != nil {
		return value
	}
	return decoded
}
func decodeConsoleMail(raw string) (decodedMail, error) {
	result := decodedMail{Attachments: []decodedMailAttachment{}}
	if len(raw) > mailDecodedLimit {
		return result, fmt.Errorf("mail exceeds decoded size limit")
	}
	message, err := mail.ReadMessage(strings.NewReader(raw))
	if err != nil {
		return result, err
	}
	result.From = mailHeaderDecoded(message.Header.Get("From"))
	result.To = mailHeaderDecoded(message.Header.Get("To"))
	result.Subject = mailHeaderDecoded(message.Header.Get("Subject"))
	result.Date = message.Header.Get("Date")
	result.MessageID = message.Header.Get("Message-ID")
	budget := mailDecodedLimit
	parts := 0
	var walk func(mapHeader func(string) string, body io.Reader, depth int) error
	walk = func(header func(string) string, body io.Reader, depth int) error {
		parts++
		if parts > 128 || depth > 12 {
			return fmt.Errorf("mail MIME structure limit exceeded")
		}
		contentType := header("Content-Type")
		if contentType == "" {
			contentType = "text/plain"
		}
		typ, params, err := mime.ParseMediaType(contentType)
		if err != nil {
			return fmt.Errorf("invalid MIME content type: %w", err)
		}
		var reader io.Reader = body
		switch strings.ToLower(strings.TrimSpace(header("Content-Transfer-Encoding"))) {
		case "base64":
			reader = base64.NewDecoder(base64.StdEncoding, body)
		case "quoted-printable":
			reader = quotedprintable.NewReader(body)
		}
		if strings.HasPrefix(typ, "multipart/") {
			if params["boundary"] == "" {
				return fmt.Errorf("missing MIME boundary")
			}
			mr := multipart.NewReader(reader, params["boundary"])
			for {
				part, e := mr.NextRawPart()
				if e == io.EOF {
					break
				}
				if e != nil {
					return e
				}
				e = walk(part.Header.Get, part, depth+1)
				part.Close()
				if e != nil {
					return e
				}
			}
			return nil
		}
		payload, err := io.ReadAll(io.LimitReader(reader, int64(budget)+1))
		if err != nil {
			return err
		}
		if len(payload) > budget {
			return fmt.Errorf("mail decoded size limit exceeded")
		}
		budget -= len(payload)
		disposition, disp, _ := mime.ParseMediaType(header("Content-Disposition"))
		name := disp["filename"]
		if name == "" {
			name = params["name"]
		}
		if disposition == "attachment" || name != "" || (!strings.HasPrefix(typ, "text/") && len(payload) > 0) {
			name = filepath.Base(strings.ReplaceAll(mailHeaderDecoded(name), "\\", "/"))
			if name == "." || name == "" {
				name = "attachment"
			}
			if len(name) > 240 {
				name = "attachment"
			}
			result.Attachments = append(result.Attachments, decodedMailAttachment{Filename: name, Mime: typ, Size: len(payload), data: payload})
			return nil
		}
		if typ != "text/plain" && typ != "text/html" {
			return nil
		}
		if cs := params["charset"]; cs != "" && !strings.EqualFold(cs, "utf-8") {
			converted, e := charset.NewReaderLabel(cs, bytes.NewReader(payload))
			if e != nil {
				return e
			}
			originalSize := len(payload)
			payload, e = io.ReadAll(io.LimitReader(converted, int64(budget+originalSize)+1))
			if e != nil {
				return e
			}
			if len(payload) > budget+originalSize {
				return fmt.Errorf("mail text exceeds size limit")
			}
			budget += originalSize - len(payload)
		}
		if typ == "text/html" {
			if result.HTML != "" {
				result.HTML += "\n"
			}
			result.HTML += string(payload)
		} else {
			if result.Text != "" {
				result.Text += "\n"
			}
			result.Text += string(payload)
		}
		return nil
	}
	err = walk(message.Header.Get, message.Body, 0)
	if err == nil && strings.TrimSpace(result.Text) == "" && result.HTML != "" {
		result.Text = mailHTMLText(result.HTML)
	}
	return result, err
}

func mailHTMLText(source string) string {
	doc, err := xhtml.Parse(strings.NewReader(source))
	if err != nil {
		return ""
	}
	var out strings.Builder
	var walk func(*xhtml.Node, int)
	walk = func(n *xhtml.Node, depth int) {
		if depth > 128 || out.Len() > mailDecodedLimit {
			return
		}
		if n.Type == xhtml.ElementNode && (n.Data == "script" || n.Data == "style" || n.Data == "template" || n.Data == "head") {
			return
		}
		if n.Type == xhtml.TextNode {
			out.WriteString(n.Data)
		}
		if n.Type == xhtml.ElementNode && (n.Data == "br" || n.Data == "div" || n.Data == "p" || n.Data == "li") {
			out.WriteString("\n")
		}
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			walk(child, depth+1)
		}
	}
	walk(doc, 0)
	return strings.TrimSpace(out.String())
}
func (h *Handler) persistMailAttachments(message *decodedMail) error {
	if len(message.Attachments) == 0 {
		return nil
	}
	dir := filepath.Join(h.svc.dataDir, "mail-attachments")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	for i := range message.Attachments {
		item := &message.Attachments[i]
		digest := sha256.Sum256(item.data)
		name := hex.EncodeToString(digest[:])
		target := filepath.Join(dir, name)
		f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if os.IsExist(err) {
			item.URL = "/littly/api/console/mail/attachment/" + name
			continue
		}
		if err != nil {
			return err
		}
		_, writeErr := f.Write(item.data)
		closeErr := f.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
		item.URL = "/littly/api/console/mail/attachment/" + name
	}
	return nil
}
func (h *Handler) consoleMailAttachment(c echo.Context, path string) error {
	if c.Request().Method != "GET" {
		return consoleError(405)
	}
	name := strings.TrimPrefix(path, "mail/attachment/")
	if len(name) != 64 {
		return consoleError(400)
	}
	if _, err := hex.DecodeString(name); err != nil {
		return consoleError(400)
	}
	target := filepath.Join(h.svc.dataDir, "mail-attachments", name)
	info, err := os.Lstat(target)
	if err != nil || !info.Mode().IsRegular() {
		return consoleError(404)
	}
	c.Response().Header().Set("X-Content-Type-Options", "nosniff")
	c.Response().Header().Set("Content-Type", "application/octet-stream")
	return c.Attachment(target, "attachment")
}
