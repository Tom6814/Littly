package app

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"time"
)

// RSS is a public-source capability. Resolve and validate at dial time, then
// connect to that exact address: validating a hostname before http.Client
// resolves it again would permit DNS rebinding. Do not inherit proxy settings.
func publicFeedClient() *http.Client {
	transport := &http.Transport{
		DialContext:           publicFeedDial(net.DefaultResolver.LookupIPAddr, (&net.Dialer{Timeout: 5 * time.Second}).DialContext),
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		DisableKeepAlives:     true,
	}
	return &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return fmt.Errorf("too many feed redirects")
		}
		return validateFeedURL(req.URL)
	}}
}

func validateFeedURL(u *url.URL) error {
	if u == nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("feed requires a public http(s) URL without credentials")
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil && !publicFeedIP(ip) {
		return fmt.Errorf("feed destination is not public")
	}
	return nil
}

var feedReservedPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"), netip.MustParsePrefix("2002::/16"),
}

func publicFeedIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	// Restrict IPv6 to global unicast, excluding transition and reserved ranges.
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	for _, prefix := range feedReservedPrefixes {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func publicFeedDial(lookup func(context.Context, string) ([]net.IPAddr, error), dial func(context.Context, string, string) (net.Conn, error)) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, err
		}
		ips, err := lookup(ctx, host)
		if err != nil {
			return nil, err
		}
		if len(ips) == 0 {
			return nil, fmt.Errorf("feed destination has no addresses")
		}
		for _, entry := range ips {
			ip, ok := netip.AddrFromSlice(entry.IP)
			if !ok || entry.Zone != "" || !publicFeedIP(ip) {
				return nil, fmt.Errorf("feed destination is not public")
			}
		}
		var last error
		for _, entry := range ips {
			conn, err := dial(ctx, network, net.JoinHostPort(entry.IP.String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
}
