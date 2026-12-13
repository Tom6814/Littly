package acp

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// URLFetcher is the narrow read-only network edge available to bounded work.
// It deliberately is not shell network access: arbitrary workspace commands
// remain networkless, while reading public material is a normal part of her
// autonomy.
type URLFetcher interface {
	FetchURL(ctx context.Context, rawURL string) (body []byte, contentType string, err error)
}

type SafeHTTPFetcher struct {
	timeout  time.Duration
	maxBytes int64
}

func NewSafeHTTPFetcher(timeout time.Duration, maxBytes int64) SafeHTTPFetcher {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if maxBytes <= 0 {
		maxBytes = 256 * 1024
	}
	return SafeHTTPFetcher{timeout: timeout, maxBytes: maxBytes}
}

func (f SafeHTTPFetcher) FetchURL(ctx context.Context, rawURL string) ([]byte, string, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed == nil {
		return nil, "", fmt.Errorf("invalid url")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, "", fmt.Errorf("only http/https reading is allowed")
	}
	if parsed.User != nil {
		return nil, "", fmt.Errorf("url credentials are not allowed")
	}
	host := parsed.Hostname()
	if host == "" || strings.EqualFold(host, "localhost") {
		return nil, "", fmt.Errorf("local network targets are not allowed")
	}
	transport := &http.Transport{
		TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: host},
		DialContext: func(dialCtx context.Context, network, addr string) (net.Conn, error) {
			_, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(dialCtx, host)
			if err != nil {
				return nil, err
			}
			for _, ip := range ips {
				if publicIP(ip.IP) {
					dialer := net.Dialer{Timeout: f.timeout}
					return dialer.DialContext(dialCtx, network, net.JoinHostPort(ip.IP.String(), port))
				}
			}
			return nil, fmt.Errorf("no public ip for %q", host)
		},
	}
	client := &http.Client{
		Timeout: f.timeout, Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 3 {
				return fmt.Errorf("too many redirects")
			}
			return nil
		},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("user-agent", "Littly-ACP-reader/0.1")
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("fetch status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, f.maxBytes+1))
	if err != nil {
		return nil, "", err
	}
	if int64(len(body)) > f.maxBytes {
		body = body[:f.maxBytes]
	}
	return body, resp.Header.Get("content-type"), nil
}

func publicIP(ip net.IP) bool {
	addr, err := netip.ParseAddr(ip.String())
	if err != nil {
		return false
	}
	return addr.IsGlobalUnicast() && !addr.IsLoopback() && !addr.IsPrivate() && !addr.IsLinkLocalUnicast() && !addr.IsLinkLocalMulticast() && !addr.IsMulticast()
}
