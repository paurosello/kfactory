package controller

import (
	"bufio"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

const secretText = "It's a Secret to Everybody"

// The example in GitHub's "Validating webhook deliveries": this secret and this payload give this header.
var githubExample = struct {
	body   []byte
	header string
}{[]byte("Hello, World!"), "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"}

func signed(body []byte, secret string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func pieces(parts ...[]byte) (chunks, *int) {
	read := 0
	return func(yield func([]byte) bool) {
		for _, p := range parts {
			read++
			if !yield(p) {
				return
			}
		}
	}, &read
}

// delivery is one raw HTTP request, written as bytes, to the real handler behind a real server.
type delivery struct {
	body      []byte
	signature string // "" for no header
	secret    string
	method    string
	path      string
	event     string
	length    *int // nil: the body's length; noLength: no header
}

var noLength = -999

func deliver(t *testing.T, d delivery) (int, bool, []string) {
	t.Helper()
	if d.method == "" {
		d.method = "POST"
	}
	if d.path == "" {
		d.path = "/webhook"
	}
	if d.event == "" {
		d.event = "ping"
	}
	if d.body == nil {
		d.body = []byte(`{"zen": "x"}`)
	}
	var woke atomic.Bool
	var logs []string
	secret := d.secret
	srv := httptest.NewServer(webhookHandler(func() { woke.Store(true) }, func() string { return secret },
		func(s string) { logs = append(logs, s) }))
	defer srv.Close()
	conn, err := net.Dial("tcp", strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	head := []string{fmt.Sprintf("%s %s HTTP/1.1", d.method, d.path), "Host: kfactory", "X-GitHub-Event: " + d.event}
	switch {
	case d.length == nil:
		head = append(head, fmt.Sprintf("Content-Length: %d", len(d.body)))
	case *d.length != noLength:
		head = append(head, fmt.Sprintf("Content-Length: %d", *d.length))
	}
	if d.signature != "" {
		head = append(head, "X-Hub-Signature-256: "+d.signature)
	}
	raw := strings.Join(head, "\r\n") + "\r\n\r\n" + string(d.body)
	if _, err := conn.Write([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode, woke.Load(), logs
}

func TestWebhookDelivery(t *testing.T) {
	t.Run("test_github_documented_example", func(t *testing.T) {
		if !chunksSigned(secretText, func(yield func([]byte) bool) { yield(githubExample.body) }, githubExample.header) {
			t.Error("GitHub's example does not verify")
		}
		if signed(githubExample.body, secretText) != githubExample.header {
			t.Error("the test's signer differs from GitHub's example")
		}
	})
	t.Run("test_signature", func(t *testing.T) {
		body := []byte(`{"action": "labeled"}`)
		sig := signed(body, secretText)
		cases := []struct {
			secret string
			body   []byte
			header string
			want   bool
			why    string
		}{
			{secretText, body, sig, true, "signed"},
			{secretText, append(append([]byte{}, body...), ' '), sig, false, "another body"},
			{"other", body, sig, false, "another secret"},
			{secretText, body, strings.TrimPrefix(sig, "sha256="), false, "no sha256= prefix"},
			{secretText, body, "", false, "no header"},
			{secretText, body, "sha256=é", false, "not ASCII: refused, not an error"},
			{"", body, signed(body, ""), false, "an empty secret signs nothing"},
		}
		for _, c := range cases {
			if got := chunksSigned(c.secret, func(yield func([]byte) bool) { yield(c.body) }, c.header); got != c.want {
				t.Errorf("%s: %v", c.why, got)
			}
		}
	})
	t.Run("test_signed_delivery_wakes_the_loop", func(t *testing.T) {
		body := []byte(`{"action": "labeled"}`)
		status, woke, logs := deliver(t, delivery{body: body, signature: signed(body, secretText), secret: secretText, event: "issues"})
		if status != 202 || !woke {
			t.Errorf("%d %v", status, woke)
		}
		if strings.Join(logs, "|") != "webhook: delivery issues" {
			t.Errorf("logs %q", logs)
		}
	})
	t.Run("test_event_name_is_not_logged_as_sent", func(t *testing.T) {
		body := []byte("{}")
		status, woke, logs := deliver(t, delivery{body: body, signature: signed(body, secretText), secret: secretText, event: "x\tforged line"})
		if status != 202 || !woke {
			t.Errorf("%d %v", status, woke)
		}
		if strings.Join(logs, "|") != "webhook: delivery (unnamed)" {
			t.Errorf("logs %q", logs)
		}
	})
	t.Run("test_refused_deliveries_do_not_wake", func(t *testing.T) {
		body := []byte(`{"action": "labeled"}`)
		good := signed(body, secretText)
		tooLarge := maxDelivery + 1
		cases := []struct {
			d    delivery
			want int
			why  string
		}{
			{delivery{body: body, secret: secretText}, 401, "no signature"},
			{delivery{body: body, signature: signed(body, "guess"), secret: secretText}, 401, "wrong secret"},
			{delivery{body: body, signature: signed([]byte("other"), secretText), secret: secretText}, 401, "signature of another body"},
			{delivery{body: body, signature: good, secret: ""}, 503, "no secret configured"},
			{delivery{body: body, signature: good, secret: secretText, path: "/"}, 404, "path /"},
			{delivery{body: body, signature: good, secret: secretText, path: "/webhook/x"}, 404, "path /webhook/x"},
			{delivery{body: body, signature: good, secret: secretText, method: "GET"}, 405, "GET"},
			{delivery{body: body, signature: good, secret: secretText, length: &noLength}, 411, "no Content-Length"},
			{delivery{body: body, signature: good, secret: secretText, length: &tooLarge}, 413, "too large"},
		}
		for _, c := range cases {
			status, woke, logs := deliver(t, c.d)
			if status != c.want || woke || len(logs) > 0 {
				t.Errorf("%s: %d %v %q", c.why, status, woke, logs)
			}
		}
	})
	t.Run("test_secret_file", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "secret")
		if err := os.WriteFile(p, []byte(secretText+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := readWebhookSecret(p); got != secretText {
			t.Errorf("%q", got)
		}
		if got := readWebhookSecret(p + ".missing"); got != "" {
			t.Errorf("%q", got)
		}
		c := New(&Config{WebhookSecretFile: p + ".missing"}, nil, http.DefaultClient)
		err := c.startWebhook()
		if err == nil || !strings.Contains(err.Error(), "needs a shared secret") {
			t.Errorf("%v", err)
		}
	})
	t.Run("test_plan", func(t *testing.T) {
		f := func(v float64) *float64 { return &v }
		type want struct {
			wait      float64
			unlimited bool
			full      bool
		}
		cases := []struct {
			resync              int
			webhook, again, act bool
			since               float64
			due                 *float64
			want                want
			why                 string
		}{
			// polling: every pass is full, every poll interval
			{300, false, false, false, 0, nil, want{15, false, true}, "polling"},
			{300, false, false, true, 0, nil, want{15, false, true}, "polling, active"},
			// webhook: a step, an error, a delivery's follow-up or an ended turn asks for a full pass
			{300, true, true, false, 0, nil, want{15, false, true}, "again"},
			{300, true, true, true, 0, nil, want{15, false, true}, "again, active"},
			// an unfinished Agent and nothing else: the Agents are tended, GitHub is not read
			{300, true, false, true, 0, nil, want{15, false, false}, "active"},
			{300, true, false, true, 200, nil, want{15, false, false}, "active at 200"},
			{300, true, false, true, 290, nil, want{10, false, true}, "the resync comes first"},
			{300, true, false, true, 0, f(7), want{7, false, true}, "a time limit comes first"},
			{300, true, false, true, 0, f(100), want{15, false, false}, "a far time limit"},
			// nothing in flight: the resync or a time limit, whichever is sooner
			{300, true, false, false, 0, nil, want{300, false, true}, "idle"},
			{300, true, false, false, 100, nil, want{200, false, true}, "idle at 100"},
			{300, true, false, false, 100, f(50), want{50, false, true}, "idle with a limit"},
			{300, true, false, false, 400, nil, want{1, false, true}, "overdue: soon, never a spin"},
			{300, true, false, false, 0, f(-5), want{1, false, true}, "limit passed"},
			// resync off: nothing in flight waits for a delivery, however long
			{0, true, false, false, 99999, nil, want{0, true, true}, "resync off, idle"},
			{0, true, false, true, 99999, nil, want{15, false, false}, "resync off, active"},
			{0, true, false, false, 99999, f(40), want{40, false, true}, "a time limit still ends the wait"},
			{0, true, true, false, 0, nil, want{15, false, true}, "resync off, again"},
			{0, false, false, false, 0, nil, want{15, false, true}, "polling does not know the resync"},
		}
		for _, c := range cases {
			got := plan(15, c.resync, c.webhook, c.again, c.act, c.since, c.due)
			if (want{got.Wait, got.Unlimited, got.Full}) != c.want {
				t.Errorf("%s: %+v, want %+v", c.why, got, c.want)
			}
		}
	})
}

func testSettle(t *testing.T) { // RunLoop.test_settle, run by TestRunLoop
	if settle(0) != minGap {
		t.Error("right after a pass: the minimum gap")
	}
	if settle(minGap-2) != 2 {
		t.Error(settle(minGap - 2))
	}
	if settle(300) != settleSecs {
		t.Error("an idle controller answers a delivery after the settle time")
	}
}

func testLargeBodyIsCheckedInPieces(t *testing.T) { // RunLoop.test_large_body_is_checked_in_pieces, run by TestRunLoop
	body := []byte(strings.Repeat("x", 200000))
	var parts [][]byte
	for i := 0; i < len(body); i += 65536 {
		parts = append(parts, body[i:min(i+65536, len(body))])
	}
	all, _ := pieces(parts...)
	if s, text := acceptDelivery(secretText, all, signed(body, secretText)); s != 202 || text != "accepted" {
		t.Errorf("%d %s", s, text)
	}
	short, _ := pieces(parts[:len(parts)-1]...)
	if s, _ := acceptDelivery(secretText, short, signed(body, secretText)); s != 401 {
		t.Errorf("%d", s)
	}
	unread, read := pieces(parts...)
	if s, _ := acceptDelivery(secretText, unread, ""); s != 401 {
		t.Errorf("%d", s)
	}
	if s, _ := acceptDelivery("", unread, signed(body, secretText)); s != 503 {
		t.Errorf("%d", s)
	}
	if *read != 0 {
		t.Error("no secret or no signature: the body is not read")
	}
}
