package app

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
)

// Private mail servers may use an organization CA. This opt-in trust extension
// never disables hostname checks or replaces the system roots.
func consoleMailTLSConfig(host string) (*tls.Config, error) {
	cfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	if path := os.Getenv("LITTLY_MAIL_CA_FILE"); path != "" {
		pem, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("mail CA unavailable")
		}
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("invalid mail CA")
		}
		cfg.RootCAs = roots
	}
	return cfg, nil
}
