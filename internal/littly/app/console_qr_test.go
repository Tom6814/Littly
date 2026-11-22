package app

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/labstack/echo/v4"
)

type consolePassportFixture struct{}

func (consolePassportFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	body := `{"code":0,"data":{"url":"https://example.invalid/bili-qr","qrcode_key":"fixture-key"}}`
	if strings.Contains(req.URL.Path, "poll") {
		body = `{"code":0,"data":{"code":86090}}`
	}
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
}
func TestConsoleBiliQRActualContract(t *testing.T) {
	old := biliHTTP
	biliHTTP = &http.Client{Transport: consolePassportFixture{}}
	defer func() { biliHTTP = old }()
	s := newTestService(t)
	e := echo.New()
	NewHandler(s).RegisterConsole(e)
	code, out := consoleTestRequest(t, e, "POST", "bili/qr/start", `{}`)
	if code != 200 || out["link"] != "https://example.invalid/bili-qr" {
		t.Fatal(code, out)
	}
	id := out["sessionId"].(string)
	code, out = consoleTestRequest(t, e, "GET", "bili/qr/status?sessionId="+id, "")
	if code != 200 || out["status"] != "scanned" {
		t.Fatal(code, out)
	}
	code, _ = consoleTestRequest(t, e, "GET", "bili/qr/status?sessionId=other", "")
	if code != 404 {
		t.Fatal(code)
	}
}
