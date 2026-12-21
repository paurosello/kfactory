package controller

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Webhook mode: GitHub deliveries on POST /webhook start a pass at once. The payload is never
// read beyond its signature, so the pass is the same one polling runs and GitHub stays the only
// source of state. Tested with values made the way GitHub documents them; no delivery from
// GitHub has been received.

// chunks is a body that comes in pieces, so a large one is never held in memory.
type chunks func(yield func([]byte) bool)

// chunksSigned is true when header (X-Hub-Signature-256: "sha256=<hex>") is the HMAC-SHA256 of
// the raw request body under the webhook's secret. Compared in constant time.
func chunksSigned(secret string, body chunks, header string) bool {
	if secret == "" || header == "" {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	body(func(c []byte) bool {
		mac.Write(c)
		return true
	})
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(want), []byte(strings.TrimSpace(header)))
}

// acceptDelivery gives the HTTP status and text for one delivery whose body comes as chunks.
// 202 is the only answer that starts a pass. Without a secret or a signature header the body
// is not read at all.
func acceptDelivery(secret string, body chunks, header string) (int, string) {
	if secret == "" {
		return 503, "no webhook secret is configured"
	}
	if !chunksSigned(secret, body, header) {
		return 401, "X-Hub-Signature-256 is missing or does not match"
	}
	return 202, "accepted"
}

// planned is what comes next unless a delivery comes first.
type planned struct {
	Wait      float64 // seconds to wait
	Unlimited bool    // no limit: wait for a delivery, however long
	Full      bool    // the pass after the wait reads GitHub; otherwise it only tends the Agents
}

// plan decides the wait before the next pass and its kind.
//
//	webhook    false: polling, every pass is full
//	again      the last pass left something only a full pass picks up: it took a step, met an
//	           error, was asked for by a delivery, or an Agent ended its turn or was deleted
//	active     an Agent is unfinished: it moves on kagent's and the clock's time
//	sinceFull  seconds since the last full pass started
//	dueIn      seconds until a time limit that no Agent is running for passes; nil for none
//
// A delivery always starts a full pass; that is the caller's to do.
func plan(poll, resync int, webhook, again, active bool, sinceFull float64, dueIn *float64) planned {
	if !webhook || again {
		return planned{Wait: float64(poll), Full: true}
	}
	limits := []float64{}
	if resync > 0 {
		limits = append(limits, float64(resync)-sinceFull)
	}
	if dueIn != nil {
		limits = append(limits, *dueIn)
	}
	if len(limits) == 0 {
		if active {
			return planned{Wait: float64(poll)}
		}
		return planned{Unlimited: true, Full: true}
	}
	untilFull := math.Inf(1)
	for _, l := range limits {
		untilFull = math.Min(untilFull, l)
	}
	untilFull = math.Max(1, untilFull) // never 0: the loop must not spin
	if active && untilFull > float64(poll) {
		return planned{Wait: float64(poll)}
	}
	return planned{Wait: untilFull, Full: true}
}

// settle is the seconds to let pass after a delivery before its pass starts, elapsed seconds
// after the last full pass started: long enough for the deliveries of one change to arrive
// together, and for passes to start at least minGap apart.
func settle(elapsed float64) float64 {
	return math.Max(settleSecs, minGap-elapsed)
}

// readWebhookSecret reads the shared secret on every delivery, so a rotated Secret needs no
// restart. Surrounding whitespace is dropped; a missing file is "".
func readWebhookSecret(file string) string {
	raw, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(strings.ToValidUTF8(string(raw), "�"))
}

var eventName = regexp.MustCompile(`^[a-z_]{1,40}$`)

// webhookHandler checks a delivery and calls wake. It never reconciles itself; the one loop does.
func webhookHandler(wake func(), readSecret func() string, logf func(string)) http.Handler {
	answer := func(w http.ResponseWriter, status int, text string) {
		raw := []byte(text + "\n")
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Length", strconv.Itoa(len(raw)))
		w.Header().Set("Connection", "close")
		w.WriteHeader(status)
		_, _ = w.Write(raw)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "POST":
		case "GET":
			answer(w, 405, "POST "+webhookPath)
			return
		default:
			answer(w, 501, "unsupported method")
			return
		}
		if r.URL.Path != webhookPath {
			answer(w, 404, "not found")
			return
		}
		length, err := strconv.Atoi(strings.TrimSpace(r.Header.Get("Content-Length")))
		if err != nil {
			answer(w, 411, "Content-Length is required")
			return
		}
		if length < 0 || length > maxDelivery {
			answer(w, 413, "payload too large")
			return
		}
		body := func(yield func([]byte) bool) {
			left := length
			buf := make([]byte, 65536)
			for left > 0 {
				n, err := r.Body.Read(buf[:min(left, len(buf))])
				if n > 0 {
					left -= n
					if !yield(buf[:n]) {
						return
					}
				}
				if err != nil {
					return
				}
			}
		}
		status, text := acceptDelivery(readSecret(), body, r.Header.Get("X-Hub-Signature-256"))
		if status == 202 {
			event := r.Header.Get("X-GitHub-Event")
			if !eventName.MatchString(event) {
				event = "(unnamed)"
			}
			logf("webhook: delivery " + event)
			wake()
		}
		answer(w, status, text)
	})
}

// startWebhook serves POST /webhook on its own goroutine; a signed delivery sets c.wake.
func (c *Controller) startWebhook() error {
	if readWebhookSecret(c.cfg.WebhookSecretFile) == "" {
		return fmt.Errorf("webhook mode needs a shared secret in %s: the file is missing or empty", c.cfg.WebhookSecretFile)
	}
	l, err := net.Listen("tcp", fmt.Sprintf(":%d", c.cfg.WebhookPort))
	if err != nil {
		return err
	}
	file := c.cfg.WebhookSecretFile
	c.webhookServer = &http.Server{
		Handler:     webhookHandler(c.wake.Set, func() string { return readWebhookSecret(file) }, c.logf),
		ReadTimeout: 10 * time.Second, // a slow or silent client is dropped
		IdleTimeout: 10 * time.Second,
	}
	go func() { _ = c.webhookServer.Serve(l) }()
	return nil
}
