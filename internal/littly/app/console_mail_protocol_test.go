package app

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/mail"
	"strings"
	"testing"
	"time"
)

func TestIMAPFlagMutationSelectsWritableAndVerifiesReadback(t *testing.T) {
	for _, seen := range []bool{true, false} {
		t.Run(fmt.Sprint(seen), func(t *testing.T) {
			server, client := net.Pipe()
			defer server.Close()
			defer client.Close()
			_ = server.SetDeadline(time.Now().Add(3 * time.Second))
			_ = client.SetDeadline(time.Now().Add(3 * time.Second))
			done := make(chan error, 1)
			go func() {
				r := bufio.NewReader(server)
				expected := []string{"SELECT INBOX", "UID STORE 42 " + map[bool]string{true: "+", false: "-"}[seen] + "FLAGS.SILENT (\\Seen)", "UID FETCH 42 (UID FLAGS)"}
				for i, want := range expected {
					line, err := r.ReadString('\n')
					if err != nil {
						done <- err
						return
					}
					tag, command, _ := strings.Cut(strings.TrimSpace(line), " ")
					if command != want {
						done <- fmt.Errorf("got %q want %q", command, want)
						return
					}
					if i == 2 {
						flags := ""
						if seen {
							flags = `\Seen`
						}
						fmt.Fprintf(server, "* 2 FETCH (UID 42 FLAGS (%s))\r\n", flags)
					}
					io.WriteString(server, tag+" OK done\r\n")
				}
				done <- nil
			}()
			if err := consoleSetMailSeen(&consoleIMAP{conn: client, r: bufio.NewReader(client)}, "42", seen); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}
func TestMailFlagMismatchCannotClaimSuccess(t *testing.T) {
	server, client := net.Pipe()
	defer server.Close()
	defer client.Close()
	_ = server.SetDeadline(time.Now().Add(3 * time.Second))
	_ = client.SetDeadline(time.Now().Add(3 * time.Second))
	go func() {
		r := bufio.NewReader(server)
		for i := 0; i < 3; i++ {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			tag, _, _ := strings.Cut(line, " ")
			if i == 2 {
				io.WriteString(server, "* 1 FETCH (UID 42 FLAGS ())\r\n")
			}
			io.WriteString(server, tag+" OK done\r\n")
		}
	}()
	if err := consoleSetMailSeen(&consoleIMAP{conn: client, r: bufio.NewReader(client)}, "42", true); err == nil {
		t.Fatal("unverified flag mutation succeeded")
	}
}
func TestMailReplyReferencesAreBoundedAndRejectInjection(t *testing.T) {
	header := mail.Header{"Message-Id": []string{"<parent@example.test>"}, "References": []string{"<first@example.test>"}}
	id, refs, err := mailThreadHeaders(header)
	if err != nil || id != "<parent@example.test>" || refs != "<first@example.test> <parent@example.test>" {
		t.Fatalf("thread %q %q %v", id, refs, err)
	}
	header["Message-Id"] = []string{"<a>\r\nBcc: injected@example.test"}
	if _, _, err = mailThreadHeaders(header); err == nil {
		t.Fatal("thread injection accepted")
	}
	for _, uid := range []string{"0", "01", "-1", "4294967296", "1\r\nUID STORE"} {
		if validConsoleMailUID(uid) {
			t.Fatalf("invalid UID %q", uid)
		}
	}
	literal := "From: A <a@example.test>\r\n\r\nA0001 OK fake\r\n)\r\n"
	raw := fmt.Sprintf("* 1 FETCH (BODY[] {%d}\r\n%s)\r\nA0001 OK done\r\n", len(literal), literal)
	got, err := consoleMailLiteral(raw)
	if err != nil || got != literal {
		t.Fatal("literal boundary failed", err)
	}
}
