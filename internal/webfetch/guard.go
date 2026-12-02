// SSRF-safe HTTP transport selectively adapted from Magpie
// internal/gateway/image_fetch_guard.go (publicTransport/publicClient) at
// commits 4534561f6bb8f8353a67801fbe864a6502517022 and
// 74563e10410e4e3fe3a90cad4f06fc2f5ea38707 (fake-IP through local proxies).
// Magpie's settings and netproxy dependencies are replaced by Satchel's
// explicit proxy string.
package webfetch

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"syscall"
	"time"

	"satchel/internal/netguard"
)

var (
	errPrivateAddress      = errors.New("refusing a private, loopback, link-local, or otherwise non-public address")
	errEmbeddedCredentials = errors.New("URLs with embedded credentials are not supported")
)

type lookupIPFunc func(context.Context, string) ([]netip.Addr, error)
type dialPinnedFunc func(context.Context, *net.Dialer, string, string) (net.Conn, error)

// upstreamTLS is a test hook for trusting a local TLS origin; production
// leaves it nil and uses the system roots.
var upstreamTLS *tls.Config

func defaultLookupIP(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

func parseHTTPURL(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		// url.Error can quote the complete input, including userinfo.
		return nil, errors.New("invalid URL")
	}
	if err := validateHTTPURL(u); err != nil {
		return nil, err
	}
	return u, nil
}

func validateHTTPURL(u *url.URL) error {
	if u == nil || u.Host == "" || u.Hostname() == "" {
		return errors.New("URL must name a host")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("only http:// and https:// URLs are supported")
	}
	if u.User != nil {
		return errEmbeddedCredentials
	}
	return nil
}

type resolvedTarget struct {
	addr    netip.Addr
	fake    bool
	literal bool
}

func resolveTarget(ctx context.Context, u *url.URL, lookup lookupIPFunc) (resolvedTarget, error) {
	host := u.Hostname()
	normalized := strings.TrimRight(strings.ToLower(host), ".")
	if normalized == "localhost" || strings.HasSuffix(normalized, ".localhost") {
		return resolvedTarget{}, errPrivateAddress
	}
	if lookup == nil {
		lookup = defaultLookupIP
	}
	var addrs []netip.Addr
	literal := false
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{a}
		literal = true
	} else {
		var err error
		addrs, err = lookup(ctx, host)
		if err != nil {
			return resolvedTarget{}, fmt.Errorf("resolve URL host: %w", err)
		}
	}
	addrs = netguard.DropPaired(addrs)
	if len(addrs) == 0 {
		return resolvedTarget{}, errors.New("URL host resolved to no addresses")
	}
	// Fake-IP answers are usable only as a whole answer: one other address
	// beside them means the name is judged as usual.
	fake := !literal && netguard.FakeAnswer(addrs)
	if !fake {
		// Every answer must be safe, not just the one selected for dialing.
		for _, a := range addrs {
			if !netguard.Public(a) {
				return resolvedTarget{}, errPrivateAddress
			}
		}
	}
	return resolvedTarget{addr: addrs[0].Unmap(), fake: fake, literal: literal}, nil
}

// onThisComputer reports a proxy listening on this computer (Clash's
// 127.0.0.1:7890, Surge's 127.0.0.1:6152).
func onThisComputer(proxy *url.URL) bool {
	if proxy == nil {
		return false
	}
	host := strings.ToLower(proxy.Hostname())
	if host == "localhost" {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.Unmap().IsLoopback()
}

func urlPort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// guardDialer rechecks the actual socket address immediately before dialing.
func guardDialer(allow func(netip.Addr) bool) *net.Dialer {
	return &net.Dialer{
		Timeout:   30 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !allow(ap.Addr()) {
				return errPrivateAddress
			}
			return nil
		},
	}
}

// guardedTransport resolves and validates each request, including every
// redirect. Direct connections are pinned to the checked address. A local
// proxy may resolve a fake-IP name itself, and HTTPS through an HTTP(S) proxy
// is CONNECTed by name before origin TLS authenticates it.
type guardedTransport struct {
	proxy      *url.URL
	lookupIP   lookupIPFunc
	dialPinned dialPinnedFunc // package-private test hook; production dials the pinned IP
}

func (t *guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := validateHTTPURL(req.URL); err != nil {
		return nil, err
	}
	target, err := resolveTarget(req.Context(), req.URL, t.lookupIP)
	if err != nil {
		return nil, err
	}
	if target.fake && t.proxy != nil && !onThisComputer(t.proxy) {
		// A proxy elsewhere has no fake-IP resolver of ours to ask: neither
		// the name nor the fake address is known to reach the real host.
		return nil, errPrivateAddress
	}
	host := req.URL.Hostname()
	port := urlPort(req.URL)
	byName := false
	if t.proxy != nil {
		// A local proxy resolves a fake-IP name itself; never hand it the
		// fake address, which it cannot route.
		byName = target.fake && onThisComputer(t.proxy)
		// HTTPS through an HTTP(S) proxy is CONNECTed by name, so the proxy
		// resolves the origin before origin TLS authenticates it.
		if !target.literal && req.URL.Scheme == "https" && (t.proxy.Scheme == "http" || t.proxy.Scheme == "https") {
			byName = true
		}
	}
	tlsConfig := &tls.Config{}
	if upstreamTLS != nil {
		tlsConfig = upstreamTLS.Clone()
	}
	tlsConfig.ServerName = host
	transport := &http.Transport{
		TLSClientConfig:       tlsConfig,
		ForceAttemptHTTP2:     true,
		DisableKeepAlives:     true,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	if t.proxy != nil {
		proxy := t.proxy
		transport.Proxy = func(*http.Request) (*url.URL, error) { return proxy, nil }
		if proxy.Scheme == "https" {
			// TLSClientConfig belongs to the origin; the proxy's outer TLS
			// handshake must authenticate and name the proxy instead.
			tlsDialer := &tls.Dialer{
				NetDialer: &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second},
				Config:    &tls.Config{ServerName: proxy.Hostname()},
			}
			transport.DialTLSContext = func(ctx context.Context, network, address string) (net.Conn, error) {
				ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				return tlsDialer.DialContext(ctx, network, address)
			}
		}
	} else {
		dialer := guardDialer(func(a netip.Addr) bool {
			return netguard.Public(a) || target.fake && a.Unmap() == target.addr
		})
		address := net.JoinHostPort(target.addr.String(), port)
		transport.DialContext = func(ctx context.Context, network, _ string) (net.Conn, error) {
			if t.dialPinned != nil {
				return t.dialPinned(ctx, dialer, network, address)
			}
			return dialer.DialContext(ctx, network, address)
		}
	}

	out := req.Clone(req.Context())
	if byName {
		out.URL.Host = net.JoinHostPort(host, port)
	} else {
		out.URL.Host = net.JoinHostPort(target.addr.String(), port)
	}
	out.Host = req.Host
	if out.Host == "" {
		out.Host = req.URL.Host
	}
	if t.proxy != nil && req.URL.Scheme == "http" && (t.proxy.Scheme == "http" || t.proxy.Scheme == "https") {
		// A plain HTTP proxy otherwise resolves the Host name itself.
		out.Host = out.URL.Host
	}
	return transport.RoundTrip(out)
}
