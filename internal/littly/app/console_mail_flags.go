package app

import (
	"fmt"
	"strings"
)

func consoleSetMailSeen(client *consoleIMAP, uid string, seen bool) error {
	if !validConsoleMailUID(uid) {
		return fmt.Errorf("invalid UID")
	}
	// EXAMINE is read-only. Upgrade the selected mailbox deliberately before
	// issuing a mutation, then verify the requested flag from a fresh UID FETCH.
	if _, err := client.command("SELECT INBOX"); err != nil {
		return err
	}
	op := "+FLAGS.SILENT"
	if !seen {
		op = "-FLAGS.SILENT"
	}
	if _, err := client.command("UID STORE " + uid + " " + op + " (\\Seen)"); err != nil {
		return err
	}
	raw, err := client.command("UID FETCH " + uid + " (UID FLAGS)")
	if err != nil {
		return err
	}
	verified := false
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "* ") {
			continue
		}
		fields := strings.Fields(strings.NewReplacer("(", " ", ")", " ").Replace(line))
		uidMatched := false
		for i, value := range fields {
			if strings.EqualFold(value, "UID") && i+1 < len(fields) && fields[i+1] == uid {
				uidMatched = true
			}
		}
		if !uidMatched {
			continue
		}
		actual := false
		for _, flag := range fields {
			if strings.EqualFold(flag, `\Seen`) {
				actual = true
			}
		}
		if actual != seen {
			return fmt.Errorf("mail flag readback did not match")
		}
		verified = true
	}
	if !verified {
		return fmt.Errorf("mail flag readback unavailable")
	}
	return nil
}
