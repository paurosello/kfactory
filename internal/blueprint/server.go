package blueprint

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode"
)

const maxNote = 8000

// outcome is what the person did with the page.
type outcome struct {
	Note string // asked for changes
	Sent []Sent // or sent
}

var errLabel = errors.New("the trigger label in the checkout changed since the page was loaded: look at it again before you send")

// preview serves one blueprint to one person: on the loopback address, below a random path.
type preview struct {
	path  string
	token string
	host  string // the listener's address
	info  func(*Blueprint) checkout
	send  func(ctx context.Context, b *Blueprint, hash, label string) ([]Sent, error)

	busy sync.Mutex // one answer at a time
	over bool
	done chan outcome
}

func newToken() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}

func (p *preview) url() string { return "http://" + p.host + "/" + p.token + "/" }

func (p *preview) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
	// The exact host keeps out DNS rebinding, the token other programs and pages.
	token, file, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if r.Host != p.host || subtle.ConstantTimeCompare([]byte(token), []byte(p.token)) != 1 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch {
	case r.Method == http.MethodGet && file == "":
		p.page(w)
	case r.Method == http.MethodGet && (file == "style.css" || file == "app.js"):
		http.ServeFileFS(w, r, static, "static/"+file)
	case r.Method == http.MethodPost && (file == "changes" || file == "send"):
		if r.Header.Get("Origin") != "http://"+p.host || r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		p.answer(w, r, file)
	default:
		http.NotFound(w, r)
	}
}

func (p *preview) page(w http.ResponseWriter) {
	// Read again on every load: a reload shows the file as it is now.
	b, err := Load(p.path)
	var check Check
	if err == nil {
		check, err = readCheck(p.path, b)
	}
	var out bytes.Buffer
	if err == nil {
		err = pageTemplate.Execute(&out, newPage(b, check, p.info(b)))
	}
	if err != nil {
		http.Error(w, "The blueprint cannot be shown: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(out.Bytes())
}

func (p *preview) answer(w http.ResponseWriter, r *http.Request, action string) {
	reply := func(status int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(v)
	}
	refuse := func(status int, text string) { reply(status, map[string]string{"error": text}) }
	var in struct{ Note, Hash, Label string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		refuse(http.StatusBadRequest, "unreadable request")
		return
	}
	if !p.busy.TryLock() {
		refuse(http.StatusConflict, "The blueprint is being sent already.")
		return
	}
	defer p.busy.Unlock()
	if p.over {
		refuse(http.StatusConflict, "This preview was already answered.")
		return
	}
	var o outcome
	if action == "changes" {
		o.Note = strings.TrimSpace(strings.Map(func(r rune) rune {
			if unicode.IsControl(r) && r != '\n' && r != '\t' {
				return -1
			}
			return r
		}, in.Note))
		if o.Note == "" || len([]rune(o.Note)) > maxNote {
			refuse(http.StatusBadRequest, fmt.Sprintf("Write what should change, in at most %d characters.", maxNote))
			return
		}
	} else {
		b, err := Load(p.path)
		if err == nil && (in.Hash == "" || in.Hash != b.Hash()) {
			err = errChanged
		}
		if err == nil && in.Label != p.info(b).Label {
			err = errLabel
		}
		if err == nil {
			// Closing the tab must not stop a send halfway.
			o.Sent, err = p.send(context.WithoutCancel(r.Context()), b, in.Hash, in.Label)
		}
		if err != nil {
			text := err.Error()
			if errors.Is(err, errChanged) || errors.Is(err, errLabel) {
				text += ". Reload this page."
			}
			refuse(http.StatusConflict, text)
			return
		}
	}
	p.over = true
	reply(http.StatusOK, map[string]any{"issues": o.Sent})
	p.done <- o
}

// listen takes the port, or the next free one of the 20 after it.
func listen(port int) (net.Listener, error) {
	var first error
	for n := port; n <= min(port+20, 65535); n++ {
		l, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", n))
		if err == nil {
			return l, nil
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

// serve shows the page until the person answers or ctx ends.
func (p *preview) serve(ctx context.Context, l net.Listener, ready func(url string)) (outcome, error) {
	token, err := newToken()
	if err != nil {
		return outcome{}, err
	}
	p.token, p.host, p.done = token, l.Addr().String(), make(chan outcome, 1)
	srv := &http.Server{Handler: p, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(l) }()
	stop := func() { // lets the last answer reach the page
		end, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = srv.Shutdown(end)
	}
	ready(p.url())
	select {
	case o := <-p.done:
		stop()
		return o, nil
	case err := <-failed:
		return outcome{}, err
	case <-ctx.Done():
		_ = srv.Close()
		// A send may still be running: let it finish rather than leave half a plan.
		p.busy.Lock()
		defer p.busy.Unlock()
		select {
		case o := <-p.done:
			return o, nil
		default:
			return outcome{}, ctx.Err()
		}
	}
}

func printSent(out io.Writer, sent []Sent) {
	for _, s := range sent {
		name := s.ID
		if name == "" {
			name = "parent"
		}
		fmt.Fprintf(out, "%s #%d %s\n", name, s.Number, s.URL)
	}
}
