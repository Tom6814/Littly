package app

import (
	"fmt"
	"net/mail"
	"strconv"
	"strings"
)

func validConsoleMailUID(uid string) bool {
	n, err := strconv.ParseUint(uid, 10, 32)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == uid
}

// UID FETCH replies can contain a literal that resembles the enclosing tagged
// protocol. The IMAP reader has already consumed literals by their byte length.
func consoleMailLiteral(raw string) (string, error) {
	start := strings.Index(raw, "}\r\n")
	if start < 0 {
		return "", fmt.Errorf("mail literal missing")
	}
	prefix := raw[:start]
	open := strings.LastIndex(prefix, "{")
	if open < 0 {
		return "", fmt.Errorf("invalid mail literal")
	}
	count, err := strconv.Atoi(strings.TrimSuffix(prefix[open+1:], "+"))
	if err != nil || count < 0 || count > mailDecodedLimit {
		return "", fmt.Errorf("invalid mail literal length")
	}
	body := raw[start+3:]
	if len(body) < count {
		return "", fmt.Errorf("truncated mail literal")
	}
	return body[:count], nil
}
func mailThreadHeaders(message mail.Header) (string, string, error) {
	id := strings.TrimSpace(message.Get("Message-ID"))
	if id != "" && !safeMessageID(id) {
		return "", "", fmt.Errorf("invalid message ID")
	}
	refs := strings.Fields(message.Get("References"))
	if len(refs) > 30 {
		refs = refs[len(refs)-30:]
	}
	for _, ref := range refs {
		if !safeMessageID(ref) {
			return "", "", fmt.Errorf("invalid references")
		}
	}
	if id != "" {
		if len(refs) == 0 || refs[len(refs)-1] != id {
			refs = append(refs, id)
		}
	}
	return id, strings.Join(refs, " "), nil
}
func safeMessageID(id string) bool {
	return len(id) >= 3 && len(id) < 256 && strings.HasPrefix(id, "<") && strings.HasSuffix(id, ">") && !strings.ContainsAny(id, "\r\n\t ") && strings.Count(id, "<") == 1 && strings.Count(id, ">") == 1
}
