package web

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/paurosello/kfactory/internal/cluster"
)

//go:embed static
var assets embed.FS

// Each update contains the current state and recent events. A slow tab can
// skip frames without slowing down the watch or building an unbounded queue.
type feed struct {
	mu      sync.Mutex
	frame   []byte
	changed chan struct{}
}

func (f *feed) publish(d dashboard) {
	data, err := json.Marshal(d)
	if err != nil {
		log.Print(err)
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.frame = data
	if f.changed != nil {
		close(f.changed)
	}
	f.changed = make(chan struct{})
}

func (f *feed) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	rc := http.NewResponseController(w)
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	var sent chan struct{}
	for {
		f.mu.Lock()
		frame, next := f.frame, f.changed
		f.mu.Unlock()
		if err := rc.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return
		}
		// Keep idle connections alive without resending the full run history.
		var err error
		if next == sent {
			_, err = fmt.Fprint(w, ": keepalive\n\n")
		} else {
			_, err = fmt.Fprintf(w, "data: %s\n\n", frame)
			sent = next
		}
		if err != nil || rc.Flush() != nil {
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-next:
		case <-heartbeat.C:
		}
	}
}

func (f *feed) handler(addr string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Reject DNS rebinding and cross-origin subresource requests to localhost.
		host, _, _ := net.SplitHostPort(r.Host)
		local := host == "localhost" || host == "127.0.0.1" || host == "::1" || r.Host == "localhost" || r.Host == "127.0.0.1"
		site := r.Header.Get("Sec-Fetch-Site")
		if (!local && r.Host != addr) || (site == "cross-site" || site == "same-site") && r.URL.Path != "/" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "GET only", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'; form-action 'none'")
		switch r.URL.Path {
		case "/events":
			f.stream(w, r)
		case "/", "/app.js", "/style.css":
			path := r.URL.Path
			if path == "/" {
				path = "/index.html"
			}
			http.ServeFileFS(w, r, assets, "static"+path)
		default:
			http.NotFound(w, r)
		}
	})
}

// Serve shares one namespace watch between all open dashboards.
func Serve(ctx context.Context, listener net.Listener, opts Options) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	f := new(feed)
	d := dashboard{Context: opts.Context, Namespace: opts.Namespace, Status: "connecting", Repos: []repository{}, Events: []event{}}
	f.publish(d)
	go cluster.Watch(ctx, opts.Kubeconfig, opts.Context, opts.Namespace, func(s cluster.Snapshot) {
		if s.Err != "" && d.Status != "stale" {
			log.Printf("kfactory web: %s", s.Err)
		}
		d.update(s, opts.KagentURL)
		f.publish(d)
	})
	srv := &http.Server{Handler: f.handler(listener.Addr().String()), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	stop := context.AfterFunc(ctx, func() { _ = srv.Close() })
	defer stop()
	err := srv.Serve(listener)
	if errors.Is(err, http.ErrServerClosed) {
		return ctx.Err()
	}
	return err
}
