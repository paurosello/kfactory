// Package server is the kfactory MCP server: the tools of the four agent kinds, and the author's
// write path.
//
// It sits behind agentgateway, which verifies the caller's Actor JWT and adds a GitHub token
// header. The server does not rely on the gateway for identity: it verifies the Actor JWT again
// itself (identity.go), so a request that reaches it some other way gets nothing. Then it:
//
//   - maps the JWT's subject, actor/<namespace>/session-<id>, to the kfactory Agent in its own
//     namespace whose kfactory.dev/session-id label is <id>, and denies any other session;
//   - reads the caller's kind from the Agent's kfactory.dev/kind label (gate, author, router,
//     reviewer) and denies a tool the kind does not own, whatever route the call came in on; an
//     Agent without a kind is denied everything. The role name (kfactory.dev/role) only names the
//     reviewer's marker and status context and the profile get_pr reports;
//   - takes the GitHub token from the header that belongs to the kind (x-github-author-token for
//     gate and author, x-github-review-token for router and reviewer), never from the other one;
//   - takes no repository, issue or pull request argument: all of them come from the Agent;
//   - takes the base of a sub-issue's change, its parent's branch, from the Agent too;
//   - caps sizes and counts, refuses text that names the factory's environment (forbidden);
//   - never returns or logs request headers or tokens.
//
// What the factory does (labels, stages, roles, route policy) comes from the factory definition,
// which the controller publishes as JSON in the ConfigMap kfactory-definition, one key
// <owner>.<name>.json per repository in KFACTORY_REPOS. The server reads that ConfigMap with the
// Agents and holds no rules of its own: each call uses the definition of its Agent's repository,
// and until a valid one is there, every tool and the write path answer that the
// definition is not loaded yet (503 on HTTP).
//
// Tools, by kind:
//
//	gate      get_issue, ask, accept
//	author    get_task, get_feedback, resolve_base, decline, and POST /author/change (the write path)
//	router    get_pr, set_route
//	reviewer  get_pr, post_review, read_security_source (security reviewers only)
//
// HTTP paths served:
//
//	/mcp                   the MCP endpoint (streamable HTTP, stateless, JSON responses). The
//	                       gateway's /author/mcp and /review/mcp routes must both rewrite to /mcp.
//	POST /author/change    the write path; Content-Type application/x-tar, optionally base64
//	                       text; kind author only.
//	GET /author/submit.sh  the helper the author runs in its sandbox (embedded in the binary). It
//	                       holds nothing secret and is served without identity.
//
// /author/change and /author/submit.sh are served under exactly those paths: the gateway passes
// them without rewriting.
//
// The unit tests drive every tool, the write path and the MCP endpoint over HTTP with in-memory
// Kubernetes and GitHub fakes and an httptest key set. On a cluster this package has served one
// issue end to end (author, router and three reviewers; the write path with one commit); the
// gate tools, get_feedback, decline and the conflict answer have not run there.
package server

import (
	"net/http"
	"sync"
	"time"

	wp "github.com/paurosello/kfactory/internal/writepath"
)

const (
	notLoaded        = "the factory definition is not loaded yet; try again shortly"
	ctxRoute         = "kfactory/route"
	criteriaHeading  = "## Acceptance criteria"
	questionsHeading = "**kfactory spec gate: questions**"
	maxDecline       = 2000

	maxComments        = 30
	maxBody            = 20000
	maxCommentBody     = 4000
	maxFilePages       = 30 // GitHub lists at most 3000 files of a pull request, 100 per page
	maxListPages       = 10
	maxPrevComments    = 50
	prevCommentChars   = 500
	maxIssueComments   = 50
	maxIssueBody       = 20000
	maxSubIssues       = 100 // GitHub's own limit for one parent
	maxSubIssueBody    = 2000
	maxReasons         = 2000
	maxCheckSummary    = 2000
	maxLogTail         = 4000
	maxLogBytes        = 1 << 20          // of a job log read from GitHub Actions: its end
	defaultMaxTarBytes = 12 * 1024 * 1024 // of request body; base64 text is a third larger than the tar
)

// forbidden are strings that only exist inside the factory's environment; text that contains one
// is not posted.
var forbidden = []string{"svc.cluster.local", "kagent-credential-injected", "kfactory-gw", "x-github-token",
	"x-github-author-token", "x-github-review-token", "/data/workspace", "/data/submit.sh",
	"/data/description.md"}

var tokenHeader = map[string]string{"gate": "x-github-author-token", "author": "x-github-author-token",
	"router": "x-github-review-token", "reviewer": "x-github-review-token"}

var owners = map[string][]string{
	"get_issue": {"gate"}, "ask": {"gate"}, "accept": {"gate"},
	"get_task": {"author"}, "get_feedback": {"author"}, "resolve_base": {"author"}, "decline": {"author"}, "change": {"author"},
	"get_pr": {"router", "reviewer"}, "set_route": {"router"}, "post_review": {"reviewer"}, "read_security_source": {"reviewer"},
}

// deniedError is a refusal of the caller (403 on HTTP).
type deniedError struct{ msg string }

func (e *deniedError) Error() string { return e.msg }

// runtimeError is a failure of the moment: GitHub or Kubernetes unreachable or erroring, the
// definition not loaded (503 on HTTP for identity, 502 for GitHub during a write).
type runtimeError struct{ msg string }

func (e *runtimeError) Error() string { return e.msg }

// GitHubFunc is one GitHub call with a token: (status, JSON). An HTTP error status is returned;
// only an unreachable GitHub is an error.
type GitHubFunc func(token, method, path string, body any) (int, any, error)

// Server holds the configuration, the seams to the outside, and the session table.
type Server struct {
	cfg             Config
	log             *logger
	kube            Kube
	verify          func(raw string) (string, error)
	github          GitHubFunc
	sourceTransport http.RoundTripper
	now             func() time.Time

	maxTarBytes int
	writeLimits wp.Limits // caps of the write path; forbidden and protected paths are added per call

	listMu    sync.Mutex // held for a whole refresh
	listed    bool
	listedAt  time.Time
	listError string
	defNote   map[string]string // repository -> last note logged; "" -> a failed read

	mu    sync.Mutex // guards index and defs
	index map[string]*entry
	defs  map[string]*factoryDef // repository -> its definition
}

func newServer(cfg Config, log *logger, kube Kube, verify func(string) (string, error), github GitHubFunc) *Server {
	lim := wp.DefaultLimits()
	lim.MaxDescription = maxBody
	return &Server{cfg: cfg, log: log, kube: kube, verify: verify, github: github, now: time.Now,
		maxTarBytes: defaultMaxTarBytes, writeLimits: lim, index: map[string]*entry{}}
}
