package eidos

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// blackholeProxy forwards TCP to a backend until cut(): from then on the
// connections already open swallow every byte without closing, which is what a
// client sees when the network drops under an open connection.
type blackholeProxy struct {
	ln      net.Listener
	backend string
	mu      sync.Mutex
	dead    []*deadFlag
}

type deadFlag struct {
	mu   sync.Mutex
	dead bool
}

func (f *deadFlag) isDead() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dead
}

func newBlackholeProxy(t *testing.T, backend string) *blackholeProxy {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	p := &blackholeProxy{ln: ln, backend: backend}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", p.backend)
			if err != nil {
				_ = in.Close()
				continue
			}
			flag := &deadFlag{}
			p.mu.Lock()
			p.dead = append(p.dead, flag)
			p.mu.Unlock()
			go pipe(in, out, flag)
			go pipe(out, in, flag)
		}
	}()
	return p
}

func pipe(dst, src net.Conn, flag *deadFlag) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if n > 0 && !flag.isDead() {
			if _, werr := dst.Write(buf[:n]); werr != nil {
				return
			}
		}
		if err != nil {
			if err != io.EOF || !flag.isDead() {
				_ = dst.Close()
			}
			return
		}
	}
}

func (p *blackholeProxy) cut() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, f := range p.dead {
		f.mu.Lock()
		f.dead = true
		f.mu.Unlock()
	}
}

// TestStalledConnectionIsCut: an unrepeatable request over a connection that stops answering
// ends with a *ConnectionError within the per-attempt time, and the next call
// opens a new connection.
func TestStalledConnectionIsCut(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"environment":"pruebas","eidos":{"signing":"operational"},"sri":{"reception":"operational","authorization":"operational","known":true},"queued":0}`))
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	t.Cleanup(srv.Close)
	proxy := newBlackholeProxy(t, srv.Listener.Addr().String())

	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	tr := newTransport()
	tr.TLSClientConfig = &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}
	tr.HTTP2.SendPingTimeout, tr.HTTP2.PingTimeout = 200*time.Millisecond, 200*time.Millisecond
	c, err := NewClient(WithAPIKey(testKey("test")), WithBaseURL("https://"+proxy.ln.Addr().String()),
		WithHTTPClient(&http.Client{Transport: tr}), WithTimeout(2*time.Second))
	require.NoError(t, err)

	require.NoError(t, callStatus(c), "the first call goes through")

	proxy.cut()
	started := time.Now()
	resp, err := c.gen.GetStatus(withPolicy(context.Background(), callPolicy{class: classUnsafe}))
	assert.Nil(t, resp)
	var ce *ConnectionError
	require.ErrorAs(t, err, &ce)
	assert.Less(t, time.Since(started), 1500*time.Millisecond, "the dead connection is noticed before the attempt timeout")

	assert.NoError(t, callStatus(c), "the next call opens a new connection")
}
