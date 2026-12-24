package ghclient

import (
	"crypto/tls"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// proxy forwards TCP connections to target. freeze makes the open ones silent, as after a sleep:
// they stay open and carry nothing any more. Later connections work.
type proxy struct {
	net.Listener
	mu     sync.Mutex
	frozen []*atomic.Bool
	opened atomic.Int32
}

func newProxy(t *testing.T, target string) *proxy {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{Listener: l}
	var conns []net.Conn
	go func() {
		for {
			in, err := l.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", target)
			if err != nil {
				in.Close()
				return
			}
			silent := &atomic.Bool{}
			p.mu.Lock()
			p.frozen, conns = append(p.frozen, silent), append(conns, in, out)
			p.mu.Unlock()
			p.opened.Add(1)
			go pipe(out, in, silent)
			go pipe(in, out, silent)
		}
	}()
	t.Cleanup(func() {
		l.Close()
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, c := range conns {
			c.Close()
		}
	})
	return p
}

func pipe(dst, src net.Conn, silent *atomic.Bool) {
	buf := make([]byte, 32<<10)
	for {
		n, err := src.Read(buf)
		if err != nil {
			if !silent.Load() {
				dst.Close()
			}
			return
		}
		if silent.Load() {
			continue
		}
		if _, err := dst.Write(buf[:n]); err != nil {
			return
		}
	}
}

func (p *proxy) freeze() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, f := range p.frozen {
		f.Store(true)
	}
}

func TestADeadConnectionIsReplaced(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, r.Proto) }))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()
	p := newProxy(t, srv.Listener.Addr().String())

	tr := transport(100*time.Millisecond, 100*time.Millisecond)
	pool := x509.NewCertPool()
	pool.AddCert(srv.Certificate())
	tr.TLSClientConfig = &tls.Config{RootCAs: pool, ServerName: "example.com"}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, Timeout: 2 * time.Second}
	get := func() (string, error) {
		resp, err := client.Get("https://" + p.Addr().String())
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}

	for range 2 {
		if proto, err := get(); err != nil || proto != "HTTP/2.0" {
			t.Fatal(proto, err)
		}
	}
	if n := p.opened.Load(); n != 1 {
		t.Fatalf("%d connections for two calls: the test needs a shared one", n)
	}
	p.freeze()
	get() // may fail: it can be the call that finds the connection dead
	if proto, err := get(); err != nil || proto != "HTTP/2.0" {
		t.Fatalf("still on the dead connection: %q, %v", proto, err)
	}
	if n := p.opened.Load(); n != 2 {
		t.Errorf("%d connections, want 2", n)
	}
}

func TestTransportKeepsTheDefaults(t *testing.T) {
	tr := Transport()
	if tr.HTTP2 == nil || tr.HTTP2.SendPingTimeout != sendPing || tr.HTTP2.PingTimeout != pingTimeout {
		t.Errorf("%+v", tr.HTTP2)
	}
	if tr.Proxy == nil || !tr.ForceAttemptHTTP2 {
		t.Error("the default transport's proxy or HTTP/2 setting is gone")
	}
	if d := http.DefaultTransport.(*http.Transport).HTTP2; d != nil && d.SendPingTimeout != 0 {
		t.Error("the shared default transport was changed")
	}
}
