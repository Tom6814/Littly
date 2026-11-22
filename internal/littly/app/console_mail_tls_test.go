package app

import (
	"crypto/tls"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestMailCustomCAExtendsTrustWithoutDisablingHostname(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer server.Close()
	path := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.TLS.Certificates[0].Certificate[0]}), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LITTLY_MAIL_CA_FILE", path)
	cfg, err := consoleMailTLSConfig("example.com")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.InsecureSkipVerify || cfg.RootCAs == nil || cfg.MinVersion < tls.VersionTLS12 {
		t.Fatal("mail TLS verification disabled")
	}
	conn, err := tls.Dial("tcp", server.Listener.Addr().String(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	conn.Close()
	cfg.ServerName = "wrong.invalid"
	if conn, err = tls.Dial("tcp", server.Listener.Addr().String(), cfg); err == nil {
		conn.Close()
		t.Fatal("wrong TLS hostname accepted")
	}
	if err := os.WriteFile(path, []byte("not a certificate"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := consoleMailTLSConfig("localhost"); err == nil {
		t.Fatal("bad CA silently ignored")
	}
}
