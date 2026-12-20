package eidos

import (
	"crypto/tls"
	"net/http"
	"time"
)

// Per-attempt timeouts and the connection check: a connection that hears nothing
// for 10 s is pinged and closed when no answer comes within 5 s (HTTP/2).
const (
	pingAfter = 10 // seconds
	pingWait  = 5  // seconds
)

// newTransport is a clone of http.DefaultTransport with HTTP/2 liveness pings and
// TLS 1.2 as the minimum.
func newTransport() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	h2 := http.HTTP2Config{}
	if t.HTTP2 != nil {
		h2 = *t.HTTP2
	}
	h2.SendPingTimeout = pingAfter * time.Second
	h2.PingTimeout = pingWait * time.Second
	t.HTTP2 = &h2
	t.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	return t
}

// copyHTTPClient copies h so the caller's client is never touched: redirects
// are not followed (Authorization must not leave the base URL), the per-attempt
// timeout replaces Timeout and cookies are not kept.
func copyHTTPClient(h *http.Client) *http.Client {
	n := *h
	n.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	n.Timeout = 0
	n.Jar = nil
	if n.Transport == nil {
		n.Transport = newTransport()
	}
	return &n
}
