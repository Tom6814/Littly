package app

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/mail"
	"net/smtp"
	"strconv"
	"strings"
	"time"

	"github.com/felinics/memoh/internal/littly/store"
	"github.com/labstack/echo/v4"
)

type consoleMailAccount struct {
	Address    string `json:"address"`
	ImapHost   string `json:"imapHost"`
	ImapPort   int    `json:"imapPort"`
	ImapSecure bool   `json:"imapSecure"`
	SmtpHost   string `json:"smtpHost"`
	SmtpPort   int    `json:"smtpPort"`
	SmtpSecure bool   `json:"smtpSecure"`
	Username   string `json:"username"`
	Password   string `json:"password"`
	FromName   string `json:"fromName"`
	AllowWrite bool   `json:"allowWrite"`
	VerifiedAt string `json:"verifiedAt"`
}

func consoleMailView(a consoleMailAccount) map[string]any {
	return map[string]any{"configured": a.Address != "" && a.Password != "" && a.ImapHost != "" && a.SmtpHost != "", "address": a.Address, "fromName": a.FromName, "imap": map[string]any{"host": a.ImapHost, "port": a.ImapPort, "secure": a.ImapSecure, "hasPassword": a.Password != ""}, "smtp": map[string]any{"host": a.SmtpHost, "port": a.SmtpPort, "secure": a.SmtpSecure, "hasPassword": a.Password != ""}, "allowWrite": a.AllowWrite, "verifiedAt": a.VerifiedAt, "lastError": ""}
}
func validMailHost(s string) bool { return s != "" && !strings.ContainsAny(s, " \t\r\n\x00/") }
func mailUsername(a consoleMailAccount) string {
	if a.Username != "" {
		return a.Username
	}
	return a.Address
}
func consoleSMTP(ctx context.Context, a consoleMailAccount) (*smtp.Client, error) {
	addr := net.JoinHostPort(a.SmtpHost, strconv.Itoa(a.SmtpPort))
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	tlsConfig, err := consoleMailTLSConfig(a.SmtpHost)
	if err != nil {
		return nil, err
	}
	if a.SmtpSecure {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(25 * time.Second))
	client, err := smtp.NewClient(conn, a.SmtpHost)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if !a.SmtpSecure {
		if ok, _ := client.Extension("STARTTLS"); ok {
			if err = client.StartTLS(tlsConfig); err != nil {
				client.Close()
				return nil, err
			}
		}
	}
	if a.Password != "" {
		if err = client.Auth(smtp.PlainAuth("", mailUsername(a), a.Password, a.SmtpHost)); err != nil {
			client.Close()
			return nil, err
		}
	}
	return client, nil
}

type consoleIMAP struct {
	conn net.Conn
	r    *bufio.Reader
	seq  int
}

func consoleIMAPOpen(ctx context.Context, a consoleMailAccount) (*consoleIMAP, error) {
	addr := net.JoinHostPort(a.ImapHost, strconv.Itoa(a.ImapPort))
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	tlsConfig, err := consoleMailTLSConfig(a.ImapHost)
	if err != nil {
		return nil, err
	}
	if a.ImapSecure {
		conn, err = (&tls.Dialer{NetDialer: dialer, Config: tlsConfig}).DialContext(ctx, "tcp", addr)
	} else {
		conn, err = dialer.DialContext(ctx, "tcp", addr)
	}
	if err != nil {
		return nil, err
	}
	_ = conn.SetDeadline(time.Now().Add(25 * time.Second))
	client := &consoleIMAP{conn: conn, r: bufio.NewReader(conn)}
	if _, err = client.r.ReadString('\n'); err != nil {
		conn.Close()
		return nil, err
	}
	if !a.ImapSecure {
		if _, err = client.command("STARTTLS"); err != nil {
			conn.Close()
			return nil, err
		}
		secure := tls.Client(conn, tlsConfig)
		if err = secure.HandshakeContext(ctx); err != nil {
			conn.Close()
			return nil, err
		}
		client.conn = secure
		client.r = bufio.NewReader(secure)
	}
	if _, err = client.command("LOGIN " + imapQuote(mailUsername(a)) + " " + imapQuote(a.Password)); err != nil {
		client.conn.Close()
		return nil, err
	}
	// NetEase (163/126) refuses SELECT until the client identifies itself with
	// RFC 2971 ID. Other IMAP servers may reject the extension; in that case the
	// normal EXAMINE path below still applies.
	_, _ = client.command(`ID ("name" "Littly" "version" "1.0" "vendor" "Littly")`)
	if _, err = client.command("EXAMINE INBOX"); err != nil {
		client.conn.Close()
		return nil, err
	}
	return client, nil
}
func imapQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
func (i *consoleIMAP) command(command string) (string, error) {
	i.seq++
	tag := fmt.Sprintf("A%04d", i.seq)
	if _, err := fmt.Fprintf(i.conn, "%s %s\r\n", tag, command); err != nil {
		return "", err
	}
	var out strings.Builder
	for {
		line, err := i.r.ReadString('\n')
		if err != nil {
			return "", err
		}
		if out.Len()+len(line) > 4<<20 {
			return "", fmt.Errorf("IMAP response exceeds limit")
		}
		out.WriteString(line)
		trimmed := strings.TrimSpace(line)
		if strings.HasSuffix(trimmed, "}") {
			start := strings.LastIndex(trimmed, "{")
			if start >= 0 {
				n, err := strconv.Atoi(trimmed[start+1 : len(trimmed)-1])
				if err == nil && n >= 0 {
					if n > 4<<20-out.Len() {
						return "", fmt.Errorf("IMAP literal exceeds limit")
					}
					b := make([]byte, n)
					if _, err = io.ReadFull(i.r, b); err != nil {
						return "", err
					}
					out.Write(b)
				}
			}
		}
		if strings.HasPrefix(line, tag+" ") {
			if !strings.HasPrefix(line, tag+" OK") {
				return "", fmt.Errorf("IMAP command failed")
			}
			return out.String(), nil
		}
	}
}
func (h *Handler) consoleMail(c echo.Context, path string) error {
	method := c.Request().Method
	st := h.svc.st.Snapshot()
	d, err := readConsole(&st)
	if err != nil {
		return consoleInternal(err)
	}
	a := d.Mail
	if path == "mail/status" && method == "GET" {
		return consoleOK(c, consoleMailView(a))
	}
	if path == "mail/account" && method == "PUT" {
		var patch map[string]any
		if err := consoleBody(c, &patch); err != nil {
			return err
		}
		for key := range patch {
			if key != "address" && key != "imapHost" && key != "imapPort" && key != "imapSecure" && key != "smtpHost" && key != "smtpPort" && key != "smtpSecure" && key != "username" && key != "password" && key != "fromName" {
				return consoleError(400)
			}
		}
		if p, ok := patch["password"].(string); ok && (p == "" || strings.Trim(p, "*") == "") {
			delete(patch, "password")
		}
		if err := mergeConsole(&a, patch); err != nil {
			return consoleError(400)
		}
		if _, err := mail.ParseAddress(a.Address); err != nil {
			return consoleError(400)
		}
		if !validMailHost(a.ImapHost) || !validMailHost(a.SmtpHost) || a.ImapPort < 1 || a.ImapPort > 65535 || a.SmtpPort < 1 || a.SmtpPort > 65535 {
			return consoleError(400)
		}
		a.VerifiedAt = ""
		if err := h.mutateConsole(func(d *consoleState, st *store.State) error {
			d.Mail = a
			h.svc.st.AppendEvent(st, "mail_config", "Mail account updated", "", "owner", "")
			return nil
		}); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"ok": true, "status": consoleMailView(a)})
	}
	if path == "mail/account" && method == "DELETE" {
		if err := h.mutateConsole(func(d *consoleState, _ *store.State) error { d.Mail = consoleMailAccount{}; return nil }); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"ok": true, "status": consoleMailView(consoleMailAccount{})})
	}
	if path == "mail/settings" && method == "PUT" {
		var body struct {
			AllowWrite *bool `json:"allowWrite"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if body.AllowWrite == nil {
			return consoleError(400)
		}
		a.AllowWrite = *body.AllowWrite
		if err := h.mutateConsole(func(d *consoleState, _ *store.State) error { d.Mail = a; return nil }); err != nil {
			return consoleInternal(err)
		}
		return consoleOK(c, map[string]any{"ok": true, "status": consoleMailView(a)})
	}
	if path == "mail/test" && method == "POST" {
		if a.Address == "" || a.Password == "" {
			return consoleError(409)
		}
		smtpOK := false
		imapOK := false
		client, smtpErr := consoleSMTP(c.Request().Context(), a)
		if smtpErr == nil {
			smtpOK = true
			client.Quit()
		}
		imap, imapErr := consoleIMAPOpen(c.Request().Context(), a)
		if imapErr == nil {
			imapOK = true
			imap.conn.Close()
		}
		if smtpOK && imapOK {
			a.VerifiedAt = nowUTC().Format(time.RFC3339Nano)
			if err := h.mutateConsole(func(d *consoleState, _ *store.State) error { d.Mail.VerifiedAt = a.VerifiedAt; return nil }); err != nil {
				return consoleInternal(err)
			}
		}
		return consoleOK(c, map[string]any{"ok": smtpOK && imapOK, "smtp": smtpOK, "imap": imapOK, "error": func() string {
			if smtpOK && imapOK {
				return ""
			}
			return "邮箱连接或认证失败，请检查服务器和凭据"
		}()})
	}
	if path == "mail/cmd" && method == "POST" {
		var body struct {
			Command string         `json:"command"`
			Params  map[string]any `json:"params"`
			DryRun  bool           `json:"dryRun"`
		}
		if err := consoleBody(c, &body); err != nil {
			return err
		}
		if a.Address == "" || a.Password == "" {
			return consoleError(409)
		}
		inReplyTo, references := "", ""
		if body.Command == "reply" {
			uid, _ := body.Params["uid"].(string)
			if !validConsoleMailUID(uid) {
				return consoleError(400)
			}
			client, err := consoleIMAPOpen(c.Request().Context(), a)
			if err != nil {
				return consoleInternal(err)
			}
			raw, readErr := client.command("UID FETCH " + uid + " (BODY.PEEK[HEADER])")
			client.conn.Close()
			if readErr != nil {
				return consoleInternal(readErr)
			}
			literal, err := consoleMailLiteral(raw)
			if err != nil {
				return consoleInternal(err)
			}
			message, err := mail.ReadMessage(strings.NewReader(literal + "\r\n"))
			if err != nil {
				return consoleInternal(err)
			}
			to := message.Header.Get("Reply-To")
			if to == "" {
				to = message.Header.Get("From")
			}
			addresses, err := mail.ParseAddressList(mailHeaderDecoded(to))
			if err != nil || len(addresses) == 0 {
				return consoleError(400)
			}
			toList := []string{}
			for _, address := range addresses {
				toList = append(toList, address.String())
			}
			body.Params["to"] = strings.Join(toList, ", ")
			subject := mailHeaderDecoded(message.Header.Get("Subject"))
			if !strings.HasPrefix(strings.ToLower(subject), "re:") {
				subject = "Re: " + subject
			}
			body.Params["subject"] = subject
			inReplyTo, references, err = mailThreadHeaders(message.Header)
			if err != nil {
				return consoleError(400)
			}
		}
		if body.Command == "mark-read" || body.Command == "mark-unread" {
			uid, _ := body.Params["uid"].(string)
			if !validConsoleMailUID(uid) {
				return consoleError(400)
			}
			if body.DryRun || !a.AllowWrite {
				return consoleOK(c, map[string]any{"ok": true, "dryRun": true, "data": map[string]any{"uid": uid, "operation": body.Command}})
			}
			client, err := consoleIMAPOpen(c.Request().Context(), a)
			if err != nil {
				return consoleInternal(err)
			}
			defer client.conn.Close()
			if err = consoleSetMailSeen(client, uid, body.Command == "mark-read"); err != nil {
				return consoleInternal(err)
			}
			if err := h.mutateConsole(func(_ *consoleState, st *store.State) error {
				h.svc.st.AppendEvent(st, "mail_flags", body.Command, "", "owner", "")
				return nil
			}); err != nil {
				return consoleInternal(err)
			}
			return consoleOK(c, map[string]any{"ok": true, "dryRun": false, "data": map[string]any{"uid": uid, "operation": body.Command, "accepted": true}})
		}
		if body.Command == "send" || body.Command == "reply" {
			to, _ := body.Params["to"].(string)
			subject, _ := body.Params["subject"].(string)
			text, _ := body.Params["text"].(string)
			addresses, err := mail.ParseAddressList(to)
			if err != nil || len(addresses) == 0 || strings.ContainsAny(subject, "\r\n") || strings.ContainsAny(to, "\r\n") || len(subject) > 4096 || len(text) > 1<<20 {
				return consoleError(400)
			}
			if body.DryRun || !a.AllowWrite {
				return consoleOK(c, map[string]any{"ok": true, "dryRun": true, "data": map[string]any{"to": to, "subject": subject, "text": text}})
			}
			client, err := consoleSMTP(c.Request().Context(), a)
			if err != nil {
				return consoleInternal(err)
			}
			defer client.Close()
			if err = client.Mail(a.Address); err != nil {
				return consoleInternal(err)
			}
			for _, recipient := range addresses {
				if err = client.Rcpt(recipient.Address); err != nil {
					return consoleInternal(err)
				}
			}
			writer, err := client.Data()
			if err != nil {
				return consoleInternal(err)
			}
			from := (&mail.Address{Name: a.FromName, Address: a.Address}).String()
			headers := ""
			if inReplyTo != "" {
				headers += "In-Reply-To: " + inReplyTo + "\r\n"
			}
			if references != "" {
				headers += "References: " + references + "\r\n"
			}
			message := "From: " + from + "\r\nTo: " + to + "\r\n" + headers + "Subject: =?UTF-8?B?" + base64.StdEncoding.EncodeToString([]byte(subject)) + "?=\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte(text)) + "\r\n"
			if _, err = io.WriteString(writer, message); err != nil {
				return consoleInternal(err)
			}
			if err = writer.Close(); err != nil {
				return consoleInternal(err)
			}
			_ = client.Quit()
			if err = h.mutateConsole(func(_ *consoleState, st *store.State) error {
				h.svc.st.AppendEvent(st, "mail_send", "SMTP accepted a message", "", "owner", "")
				return nil
			}); err != nil {
				return consoleInternal(err)
			}
			return consoleOK(c, map[string]any{"ok": true, "dryRun": false, "data": map[string]any{"accepted": true}})
		}
		if body.Command != "list" && body.Command != "search" && body.Command != "read" {
			return consoleError(501)
		}
		client, err := consoleIMAPOpen(c.Request().Context(), a)
		if err != nil {
			return consoleInternal(err)
		}
		defer client.conn.Close()
		if body.Command == "read" {
			uid, _ := body.Params["uid"].(string)
			if !validConsoleMailUID(uid) {
				return consoleError(400)
			}
			raw, err := client.command("UID FETCH " + uid + " (BODY.PEEK[])")
			if err != nil {
				return consoleInternal(err)
			}
			text, err := consoleMailLiteral(raw)
			if err != nil {
				return consoleInternal(err)
			}
			decoded, err := decodeConsoleMail(text)
			if err != nil {
				return consoleInternal(err)
			}
			if err := h.persistMailAttachments(&decoded); err != nil {
				return consoleInternal(err)
			}
			return consoleOK(c, map[string]any{"ok": true, "dryRun": false, "data": map[string]any{"uid": uid, "from": decoded.From, "to": decoded.To, "subject": decoded.Subject, "date": decoded.Date, "messageId": decoded.MessageID, "text": decoded.Text, "html": decoded.HTML, "attachments": decoded.Attachments}})
		}
		query := "ALL"
		if body.Command == "search" {
			q, _ := body.Params["query"].(string)
			if strings.ContainsAny(q, "\r\n\x00") {
				return consoleError(400)
			}
			query = "TEXT " + imapQuote(q)
		}
		raw, err := client.command("UID SEARCH " + query)
		if err != nil {
			return consoleInternal(err)
		}
		ids := []string{}
		for _, line := range strings.Split(raw, "\n") {
			if strings.HasPrefix(line, "* SEARCH ") {
				ids = strings.Fields(strings.TrimPrefix(line, "* SEARCH "))
			}
		}
		limit := 10
		if v, ok := body.Params["limit"].(float64); ok && v > 0 && v <= 100 {
			limit = int(v)
		}
		if len(ids) > limit {
			ids = ids[len(ids)-limit:]
		}
		messages := []map[string]any{}
		for i := len(ids) - 1; i >= 0; i-- {
			uid := ids[i]
			if !validConsoleMailUID(uid) {
				return consoleError(502)
			}
			raw, err := client.command("UID FETCH " + uid + " (BODY.PEEK[HEADER.FIELDS (FROM SUBJECT DATE)] FLAGS)")
			if err != nil {
				return consoleInternal(err)
			}
			start := strings.Index(raw, "}\r\n")
			if start < 0 {
				continue
			}
			header := raw[start+3:]
			end := strings.Index(header, "\r\n\r\n")
			if end >= 0 {
				header = header[:end+4]
			}
			msg, err := mail.ReadMessage(strings.NewReader(header + "\r\n"))
			if err != nil {
				continue
			}
			messages = append(messages, map[string]any{"uid": uid, "from": mailHeaderDecoded(msg.Header.Get("From")), "subject": mailHeaderDecoded(msg.Header.Get("Subject")), "date": msg.Header.Get("Date"), "unread": !strings.Contains(raw, `\Seen`), "snippet": ""})
		}
		return consoleOK(c, map[string]any{"ok": true, "dryRun": false, "data": map[string]any{"messages": messages}})
	}
	return consoleError(501)
}

var _ = json.Valid
