package controller

import (
	"fmt"
	"sync"
	"time"

	"k8s.io/client-go/util/workqueue"
)

type retryState struct {
	delay time.Duration
	until float64
}

func (c *Controller) schedule(at float64) {
	if at > 0 && (c.due == 0 || at < c.due) {
		c.due = at
	}
}

// runIssues uses a fresh queue for each snapshot. Join workers before adopting
// another definition, refreshing credentials or advancing any issue again.
func (c *Controller) runIssues(numbers []int, run func(int)) {
	if len(numbers) == 0 {
		return
	}
	q := workqueue.NewTyped[int]()
	for _, n := range numbers {
		q.Add(n)
	}
	q.ShutDown() // drain only the snapshot already enqueued
	var group sync.WaitGroup
	for range min(max(c.cfg.IssueWorkers, 1), len(numbers)) {
		group.Go(func() {
			for c.ctx.Err() == nil {
				n, done := q.Get()
				if done {
					return
				}
				run(n)
				q.Done(n)
			}
		})
	}
	group.Wait()
}

// Only workers touch one issue's Agents. Pass-wide scheduling data is
// merged under a short lock, never held over a network request.
func (c *Controller) processIssues(numbers []int, issues map[int]ghIssue, byIssue map[int][]map[string]any, d *Def) bool {
	for n := range c.retry {
		if _, ok := issues[n]; !ok {
			delete(c.retry, n)
		}
	}
	for n := range c.said {
		if _, ok := issues[n]; !ok {
			delete(c.said, n)
		}
	}
	ready := numbers[:0]
	for _, n := range numbers {
		if at := c.retry[n].until; at > c.now() {
			c.schedule(at)
			continue
		}
		ready = append(ready, n)
	}
	var mu sync.Mutex
	busy := false
	c.runIssues(ready, func(n int) {
		agents := byIssue[n]
		var v View
		var s Step
		var head string
		var failed bool
		err := guard(func() error {
			var err error
			v, s, err = c.reconcileIssue(issues[n], agents, d)
			if err != nil || s.Action == actionCleanup || s.Action == actionCloseSub {
				return err
			}
			if v.PR != nil {
				head = v.PR.Head
			}
			failed = c.tendAgents(n, agents, d, head)
			return nil
		})
		if c.runs != nil {
			c.runs.observe(issues[n], v, s, err)
		}
		mu.Lock()
		defer mu.Unlock()
		if err != nil {
			delay := min(5*time.Minute, max(time.Second, 2*c.retry[n].delay))
			until := c.now() + delay.Seconds()
			c.retry[n] = retryState{delay, until}
			c.schedule(until)
			c.logf(fmt.Sprintf("%s#%d: step failed: %v; retry in %s", c.cfg.Repo, n, err, delay))
			return
		}
		delete(c.retry, n)
		busy = busy || s.Action != actionWait || failed
		if s.Action != actionCleanup && s.Action != actionCloseSub {
			c.schedule(s.Until)
			c.heads[n] = head
		}
	})
	return busy
}
