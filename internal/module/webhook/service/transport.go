package service

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

// cgnat is 100.64.0.0/10, shared address space that is not public either.
var cgnat = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

// isPrivateIP reports whether ip is an address a webhook must not reach by
// default: loopback, private, link-local, unspecified, multicast or CGNAT.
func isPrivateIP(ip net.IP) bool {
	return ip.IsLoopback() ||
		ip.IsPrivate() ||
		ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() ||
		ip.IsUnspecified() ||
		ip.IsMulticast() ||
		cgnat.Contains(ip)
}

// newDeliveryTransport returns the HTTP transport used for webhook POSTs.
//
// It resolves the host itself and dials the resolved IP, so an address checked
// here is the address connected to (no DNS rebinding between check and dial).
// TLS still verifies the certificate against the URL host. Redirects are not
// followed, so a receiver cannot send the request somewhere else.
func newDeliveryTransport(allowPrivate bool) *http.Transport {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	return &http.Transport{
		Proxy:                 nil,
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(addr)
			if err != nil {
				return nil, err
			}
			ips, err := net.DefaultResolver.LookupIPAddr(ctx, host)
			if err != nil {
				return nil, err
			}
			var lastErr error
			for _, ipAddr := range ips {
				if !allowPrivate && isPrivateIP(ipAddr.IP) {
					lastErr = fmt.Errorf("target resolves to a private address")
					continue
				}
				conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ipAddr.IP.String(), port))
				if err == nil {
					return conn, nil
				}
				lastErr = err
			}
			if lastErr == nil {
				lastErr = fmt.Errorf("no address for host")
			}
			return nil, lastErr
		},
	}
}
