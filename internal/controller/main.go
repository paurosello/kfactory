// The package documentation is in doc.go.

package controller

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/paurosello/kfactory/internal/ghclient"
)

// Main runs the command with its arguments and returns the process exit code. It takes no
// arguments: the configuration is the KFACTORY_* environment. It runs until SIGTERM or SIGINT.
func Main(args []string) int {
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Println("usage: kfactory controller\n\nTakes no arguments; configured by KFACTORY_* environment variables.")
		return 0
	}
	if len(args) > 0 {
		fmt.Fprintf(os.Stderr, "kfactory controller takes no arguments (configured by KFACTORY_* environment variables)\n")
		return 2
	}
	cfg, err := defaultConfigFromEnv()
	if err != nil {
		fmt.Fprintf(os.Stderr, "kfactory controller: %v\n", err)
		return 1
	}
	kube, err := newKubeClient(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "kfactory controller: Kubernetes client: %v\n", err)
		return 1
	}
	c := New(cfg, kube, &http.Client{Transport: ghclient.Transport()})
	c.decisions = slog.New(slog.NewJSONHandler(os.Stdout, nil))
	for _, repo := range cfg.Repos[1:] {
		c.addPeer(repo)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if err := c.run(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "kfactory controller: %v\n", err)
		return 1
	}
	return 0
}

// run is the loop: a pass, then the wait plan() gives, until ctx ends. A delivery ends the wait
// early and makes the next pass a full one, after the settle time.
func (c *Controller) run(ctx context.Context) error {
	c.ctx = ctx
	for _, p := range c.peers {
		p.ctx = ctx
	}
	c.kagent.ctx = ctx
	if kube, ok := c.kube.(*kubeClient); ok {
		kube.parent = ctx
	}
	if c.cfg.WebhookPort != 0 {
		if err := c.startWebhookFn(); err != nil {
			return err
		}
		defer c.stopWebhook()
	}
	go func() {
		<-ctx.Done()
		if w, ok := c.wake.(*waker); ok {
			close(w.stop)
		}
	}()
	resync := "no resync"
	if c.cfg.Resync > 0 {
		resync = fmt.Sprintf("a resync every %ds", c.cfg.Resync)
	}
	how := fmt.Sprintf("every %ds", c.cfg.Poll)
	if c.cfg.WebhookPort != 0 {
		how = fmt.Sprintf("on webhook deliveries (POST %s, port %d), %s; Agents are tended every %ds",
			webhookPath, c.cfg.WebhookPort, resync, c.cfg.Poll)
	}
	classes := strings.Join(c.cfg.AutoClasses, ", ")
	if classes == "" {
		classes = "none (shadow only)"
	}
	c.logf(fmt.Sprintf("kfactory controller started in namespace %s: watching %s %s; automatic classes: %s",
		c.cfg.Namespace, strings.Join(c.cfg.Repos, ", "), how, classes))
	// why names what started a full pass; in webhook mode each full pass is logged with it, so a
	// delivery can be followed to its pass even when the pass changes nothing.
	woken, full, lastFull, why := false, true, 0.0, "start"
	for {
		if ctx.Err() != nil {
			c.logf("kfactory controller stopped")
			return nil
		}
		// Cleared before the pass, not after: a delivery that arrives during it starts the next.
		c.wake.Clear()
		c.again = true // stays so when the pass fails
		started := c.wall()
		if full {
			lastFull = started
		}
		err := guard(func() error { return c.pass(full) })
		if err != nil {
			c.logf(fmt.Sprintf("tick error: %v", err))
		}
		if full && c.cfg.WebhookPort != 0 {
			outcome := "done"
			if err != nil {
				outcome = "failed"
			}
			c.logf(fmt.Sprintf("full pass (%s) %s in %.1fs", why, outcome, c.wall()-started))
		}
		if ctx.Err() != nil {
			c.logf("kfactory controller stopped")
			return nil
		}
		// A pass a delivery asked for is followed by one more full pass after the poll interval,
		// even when it found nothing: GitHub's lists can be a moment behind the delivery.
		var dueIn *float64
		if c.due != 0 {
			d := c.due - c.now()
			dueIn = &d
		}
		// A skipped repository must be retried even with webhook resync disabled.
		if len(c.tokenRepos) < len(c.cfg.Repos) && c.nextRefresh > 0 {
			d := c.nextRefresh - c.wall()
			if dueIn == nil || d < *dueIn {
				dueIn = &d
			}
		}
		p := plan(c.cfg.Poll, c.cfg.Resync, c.cfg.WebhookPort != 0, c.again || woken, c.active, c.wall()-lastFull, dueIn)
		full = p.Full
		why = "resync or time limit"
		if c.again || woken {
			why = "follow-up"
		}
		woken = c.wake.Wait(p.Wait, p.Unlimited)
		if woken {
			full, why = true, "delivery"
			c.sleepFn(settle(c.wall() - lastFull))
		}
	}
}

// pass is one pass: the token refresh when due, then a full pass or a tick.
func (c *Controller) pass(full bool) error {
	refreshFailed := false
	if c.wall() >= c.nextRefresh {
		if err := guard(c.refreshTokens); err != nil { // a token minted earlier may still be good for a while
			refreshFailed = true
			c.logf(fmt.Sprintf("token refresh failed: %v", err))
			if len(c.tokenRepos) == 0 {
				return err
			}
		}
	}
	run := func(x *Controller) error {
		if !c.tokenRepos[x.cfg.Repo] {
			x.again, x.active, x.due = false, false, 0
			return nil
		}
		if full {
			return x.reconcileFn()
		}
		return x.tickFn()
	}
	err := guard(func() error { return run(c) })
	if err != nil && len(c.peers) > 0 {
		err = fmt.Errorf("%s: %w", c.cfg.Repo, err)
	}
	// Each watched repository has its pass; one failing leaves the others to theirs.
	for _, p := range c.peers {
		p.tokens, p.logins = c.tokens, c.logins
		if perr := guard(func() error { return run(p) }); perr != nil {
			p.again = true
			c.logf(fmt.Sprintf("%s: tick error: %v", p.cfg.Repo, perr))
		}
		if err != nil {
			continue // c's own fields are left as its failed pass left them
		}
		c.again = c.again || p.again
		c.active = c.active || p.active
		if p.due != 0 && (c.due == 0 || p.due < c.due) {
			c.due = p.due
		}
	}
	if err != nil {
		return err
	}
	c.again = c.again || refreshFailed
	return nil
}

func (c *Controller) stopWebhook() {
	if c.webhookServer != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = c.webhookServer.Shutdown(ctx)
	}
}
