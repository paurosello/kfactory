package controller

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"sync/atomic"
	"time"
)

// Controller is the reconciler: one loop, every poll, that never waits on one issue. There is
// no ledger: state lives on the kfactory Agents (labels and annotations) and on GitHub, so a
// restarted controller carries on where the last one stopped. See doc.go for the whole story.
type Controller struct {
	ctx        context.Context
	cacheMu    sync.Mutex
	cacheBytes int
	saidMu     sync.Mutex
	retry      map[int]retryState
	// Feature branches: when a parent whose sub-issues could not be read is read again.
	featureRetry map[int]retryState
	feats        *features  // what this pass read, nil with the setting off
	mergeMu      sync.Mutex // one merge into a feature branch at a time
	cfg          *Config
	kube         Kube
	kagent       *Kagent
	client       *http.Client

	// now is the one clock the phases and the checks timeout are timed with (the tests move it).
	now func() float64
	// wall is the clock of token refreshes, JWTs and the loop's waits (wall-clock seconds).
	wall func() float64
	// logf writes one log line (the time is added by the default).
	logf      func(string)
	decisions *slog.Logger
	// appJWT signs an App JWT (the tests replace it).
	appJWT func(app string) (string, error)

	tokens      map[string]string // "author" (controller's own calls), "merger": in memory only
	tokenRepos  map[string]bool   // watched repositories covered by every token
	nextRefresh float64
	logins      map[string]string    // App -> its bot login, "<app-slug>[bot]"
	etags       map[string]etagEntry // URL path -> (ETag, body)
	said        map[int]string       // issue number -> last wait reason logged

	defState
	approvals
	runs *runPass // observational only, replaced on each full pass

	wake wakeEvent // set by a webhook delivery: the next pass starts now

	// What the last pass left, for plan().
	again  bool           // something only a full pass picks up
	active bool           // an unfinished Agent
	moved  atomic.Bool    // an Agent ended its turn or was deleted during this pass
	due    float64        // the earliest time limit no Agent is running for; 0 for none
	heads  map[int]string // issue -> pull request head ("" for none), as the last full pass saw them

	// The run loop's seams, replaced in tests.
	reconcileFn    func() error
	tickFn         func() error
	startWebhookFn func() error
	sleepFn        func(seconds float64)

	webhookServer *http.Server

	// peers are the controllers of the other watched repositories. They share this one's loop,
	// tokens, webhook and clients; each keeps its own issues, Agents and definition.
	peers []*Controller
}

// addPeer adds the controller of one more watched repository.
func (c *Controller) addPeer(repo string) *Controller {
	p := New(c.cfg.forRepo(repo), c.kube, c.client)
	p.kagent, p.decisions, p.logf, p.now, p.wall = c.kagent, c.decisions, c.logf, c.now, c.wall
	c.peers = append(c.peers, p)
	return p
}

// New builds a controller over the given Kubernetes client and HTTP client (GitHub and kagent).
func New(cfg *Config, kube Kube, client *http.Client) *Controller {
	c := &Controller{
		ctx:   context.Background(),
		retry: make(map[int]retryState), featureRetry: map[int]retryState{},
		cfg:  cfg,
		kube: kube,
		kagent: &Kagent{URL: cfg.KagentURL, Namespace: cfg.Namespace, TokenFile: cfg.KagentTokenFile,
			Client: client},
		client:     client,
		now:        wallClock,
		wall:       wallClock,
		logf:       logLine,
		tokens:     map[string]string{},
		tokenRepos: map[string]bool{},
		logins:     map[string]string{},
		etags:      map[string]etagEntry{},
		said:       map[int]string{},
		wake:       newWaker(),
		again:      true,
		heads:      map[int]string{},
	}
	c.defState.definitionOK = true
	c.appJWT = c.defaultAppJWT
	c.reconcileFn = c.reconcile
	c.tickFn = c.tick
	c.startWebhookFn = c.startWebhook
	c.sleepFn = func(s float64) {
		t := time.NewTimer(time.Duration(s * float64(time.Second)))
		defer t.Stop()
		w, _ := c.wake.(*waker)
		if w == nil {
			<-t.C
			return
		}
		select { // shutdown ends the settle time too
		case <-t.C:
		case <-w.stop:
		}
	}
	return c
}

var logMu sync.Mutex

// logLine prints "<time> <message>" to stdout.
func logLine(msg string) {
	logMu.Lock()
	defer logMu.Unlock()
	fmt.Fprintf(os.Stdout, "%s %s\n", iso(wallClock()), msg)
}

// waker is a threading.Event: set by a delivery, waited on by the loop.
type waker struct {
	mu sync.Mutex
	ch chan struct{}
	// stop ends every wait (shutdown).
	stop chan struct{}
}

func newWaker() *waker {
	return &waker{ch: make(chan struct{}, 1), stop: make(chan struct{})}
}

// Set wakes the loop; a set waker stays set until Clear.
func (w *waker) Set() {
	select {
	case w.ch <- struct{}{}:
	default:
	}
}

// Clear forgets an earlier Set.
func (w *waker) Clear() {
	select {
	case <-w.ch:
	default:
	}
}

// Wait waits up to seconds (forever when unlimited) and says whether it was set. A stop ends
// the wait with false.
func (w *waker) Wait(seconds float64, unlimited bool) bool {
	var timer <-chan time.Time
	if !unlimited {
		t := time.NewTimer(time.Duration(seconds * float64(time.Second)))
		defer t.Stop()
		timer = t.C
	}
	select {
	case <-w.ch:
		w.Set() // stays set, as an Event does, until the loop clears it
		return true
	case <-timer:
		return false
	case <-w.stop:
		return false
	}
}

// wakeEvent is what the loop needs of a threading.Event; the run loop's tests replace it.
type wakeEvent interface {
	Set()
	Clear()
	Wait(seconds float64, unlimited bool) bool
}
