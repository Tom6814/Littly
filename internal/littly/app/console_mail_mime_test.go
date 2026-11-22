package app

import (
	"encoding/base64"
	"fmt"
	"github.com/labstack/echo/v4"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestMailMIMEDecodesAlternativeAndAttachments(t *testing.T) {
	raw := "From: =?UTF-8?B?5bCP55KD?= <sender@example.test>\r\nSubject: =?UTF-8?B?5rWL6K+V?=\r\nMessage-ID: <a@example.test>\r\nContent-Type: multipart/mixed; boundary=outer\r\n\r\n--outer\r\nContent-Type: multipart/alternative; boundary=inner\r\n\r\n--inner\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n" + base64.StdEncoding.EncodeToString([]byte("你好\n正文")) + "\r\n--inner\r\nContent-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n<p>=E4=BD=A0=E5=A5=BD</p>\r\n--inner--\r\n--outer\r\nContent-Type: application/octet-stream\r\nContent-Disposition: attachment; filename*=utf-8''%E6%96%87%E4%BB%B6.bin\r\nContent-Transfer-Encoding: base64\r\n\r\nAAECAw==\r\n--outer--\r\n"
	m, err := decodeConsoleMail(raw)
	if err != nil {
		t.Fatal(err)
	}
	if m.Subject != "测试" || !strings.Contains(m.From, "小璃") || m.Text != "你好\n正文" || !strings.Contains(m.HTML, "你好") {
		t.Fatalf("decoded=%+v", m)
	}
	if len(m.Attachments) != 1 || m.Attachments[0].Filename != "文件.bin" || m.Attachments[0].Size != 4 {
		t.Fatalf("attachments=%+v", m.Attachments)
	}
	s := newTestService(t)
	h := NewHandler(s)
	if err := h.persistMailAttachments(&m); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", m.Attachments[0].URL, nil)
	rec := httptest.NewRecorder()
	ctx := echo.New().NewContext(req, rec)
	if err := h.consoleMailAttachment(ctx, strings.TrimPrefix(m.Attachments[0].URL, "/littly/api/console/")); err != nil {
		t.Fatal(err)
	}
	if rec.Code != 200 || rec.Body.Len() != 4 {
		t.Fatalf("download=%d %s", rec.Code, rec.Body.String())
	}
}
func TestMailHTMLOnlyRendersReadableText(t *testing.T) {
	m, err := decodeConsoleMail("Content-Type: text/html; charset=utf-8\r\n\r\n<head><style>hidden</style></head><p>你好 &amp; 欢迎</p><script>doBadThing()</script><div>正文</div>")
	if err != nil || !strings.Contains(m.Text, "你好 & 欢迎") || !strings.Contains(m.Text, "正文") || strings.Contains(m.Text, "doBadThing") || strings.Contains(m.Text, "hidden") {
		t.Fatalf("HTML text %q %v", m.Text, err)
	}
}

func TestMailMIMECharsetBoundsAndInvalidBase64(t *testing.T) {
	m, err := decodeConsoleMail("Content-Type: text/plain; charset=iso-8859-1\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\ncaf=E9")
	if err != nil || m.Text != "café" {
		t.Fatalf("charset=%q %v", m.Text, err)
	}
	if _, err := decodeConsoleMail("Content-Transfer-Encoding: base64\r\n\r\n%%%bad"); err == nil {
		t.Fatal("invalid encoded mail accepted")
	}
	if _, err := decodeConsoleMail(strings.Repeat("a", mailDecodedLimit+1)); err == nil {
		t.Fatal("oversize mail accepted")
	}
	body := "Content-Type: multipart/mixed; boundary=b\r\n\r\n"
	for i := 0; i < 130; i++ {
		body += fmt.Sprintf("--b\r\nContent-Type: text/plain\r\n\r\n%d\r\n", i)
	}
	body += "--b--\r\n"
	if _, err := decodeConsoleMail(body); err == nil {
		t.Fatal("MIME part limit missing")
	}
}
