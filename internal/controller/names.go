package controller

import (
	"fmt"
	"regexp"
	"strings"
)

// Labels on Agents.
const (
	lName    = "app.kubernetes.io/name"
	lRole    = "kfactory.dev/role"
	lKind    = "kfactory.dev/kind"
	lRepo    = "kfactory.dev/repo-key"
	lIssue   = "kfactory.dev/issue"
	lPR      = "kfactory.dev/pr-number"
	lHead    = "kfactory.dev/head"
	lSession = "kfactory.dev/session-id"
)

// Annotations on Agents.
const (
	aIssue      = "kfactory.dev/issue-ref"
	aPR         = "kfactory.dev/pull-request"
	aBranch     = "kfactory.dev/branch"
	aMergeBase  = "kfactory.dev/merge-base"
	aPhase      = "kfactory.dev/phase"
	aAttempt    = "kfactory.dev/attempt"
	aTask       = "kfactory.dev/task-id"
	aSince      = "kfactory.dev/phase-since"
	aRetry      = "kfactory.dev/retry-after"
	aError      = "kfactory.dev/last-error"
	aRound      = "kfactory.dev/round"
	aTurnFor    = "kfactory.dev/turn-for"
	aTurnQueued = "kfactory.dev/turn-queued"
	aDefinition = "kfactory.dev/definition"
	aIssueHash  = "kfactory.dev/issue-hash" // gate: the title and body its last turn was queued for
	aBase       = "kfactory.dev/base"       // a sub-issue's Agents: the feature branch, kfactory/issue-<parent>
	aFeature    = "kfactory.dev/feature"    // "true" on the Agents of a parent whose sub-issues are built
)

// Per-Agent phases.
type agentPhase string

const (
	phasePending     = "Pending"
	phaseReady       = "Ready"
	phaseSessionOpen = "SessionOpen"
	phaseTurnSent    = "TurnSent"
	phaseIdle        = "Idle"
	phaseDone        = "Done"
	phaseFailed      = "Failed"
)

// waiting starts the error annotation while a phase step is tried again without a new attempt: a
// transient error, or a send that waits for the session's running turn.
const waiting = "waiting: "

// Status contexts the factory itself sets.
const (
	cRoute      = "kfactory/route"
	cDecision   = "kfactory/decision"
	cDefinition = "kfactory/definition"
)

// handoff is the first line of every hand-off comment.
const handoff = "**kfactory: with a person**"

// criteriaHeading is the first line of the gate's accept comment, which the server reads the
// criteria from. Without a gate stage the controller posts the issue body in the same form.
const criteriaHeading = "## Acceptance criteria"

func isActive(phase string) bool {
	return phase == phasePending || phase == phaseReady || phase == phaseSessionOpen || phase == phaseTurnSent
}

func isTerminal(phase string) bool { return phase == phaseDone || phase == phaseFailed }

// longLived: the role kinds that live as long as the issue.
func longLived(kind string) bool { return kind == "gate" || kind == "author" }

// The chart's ModelConfigs for `model: default` and `model: security`, the defaults of
// KFACTORY_MODEL_CONFIG and KFACTORY_SECURITY_MODEL_CONFIG.
const (
	defaultModelConfig  = "kfactory-model"
	securityModelConfig = "kfactory-security-model"
)

var mcpServers = map[string]string{"gate": "kfactory-author", "author": "kfactory-author",
	"router": "kfactory-review", "reviewer": "kfactory-review"}

// mcpServer is the RemoteMCPServer of a kind's inline Agents. The gate has its own, whose route
// carries the gate App's token, when the install has that App.
func (c *Config) mcpServer(kind string) string {
	if _, ok := c.Apps["gate"]; ok && kind == "gate" {
		return "kfactory-gate"
	}
	return mcpServers[kind]
}

// roleKinds is definition.ROLE_KINDS.
var roleKinds = map[string]bool{"gate": true, "author": true, "router": true, "reviewer": true}

// repoKey is a label value for a repository: "owner/name" holds a character a label value cannot.
func repoKey(repo string) string { return sha256Hex(repo)[:12] }

var slugRE = regexp.MustCompile(`[^a-z0-9]+`)

// agentName is <role>-<repository>-<number>[-<sha7>], a valid object name of at most 63
// characters. A repository name that had to be changed or trimmed (uppercase, "_", ".", or too
// long) gets a short hash of "owner/name", so two repositories never share a name. A role name
// is at most 20 characters, so the repository part always has room.
func agentName(role, repo string, number int, head string) string {
	prefix := role + "-"
	tail := fmt.Sprintf("-%d", number)
	if head != "" {
		tail += "-" + head[:min(7, len(head))]
	}
	room := 63 - len(prefix) - len(tail)
	_, raw, _ := strings.Cut(repo, "/")
	slug := strings.Trim(slugRE.ReplaceAllString(strings.ToLower(raw), "-"), "-")
	if slug != raw || len(slug) > room {
		suffix := sha256Hex(repo)[:6]
		cut := room - 7
		if cut < 0 {
			cut = 0
		}
		slug = strings.Trim(strings.Trim(slug[:min(cut, len(slug))], "-")+"-"+suffix, "-")
	}
	return prefix + slug + tail
}

// meta gives the name, labels and annotations of an Agent object.
func meta(agent map[string]any) (string, map[string]string, map[string]string) {
	m, _ := agent["metadata"].(map[string]any)
	return str(m["name"]), stringMap(m["labels"]), stringMap(m["annotations"])
}

func stringMap(v any) map[string]string {
	out := map[string]string{}
	switch t := v.(type) {
	case map[string]any:
		for k, x := range t {
			out[k] = str(x)
		}
	case map[string]string:
		for k, x := range t {
			out[k] = x
		}
	}
	return out
}

// backoff is the seconds to wait after attempt `attempt` failed, before the next one starts.
func backoff(retryBackoff, attempt int) float64 {
	b := float64(retryBackoff)
	for i := 1; i < attempt; i++ {
		b *= 2
	}
	return b
}
