// Package merge is kfactory's merge step. No I/O of its own.
//
// Decide is pure: it says which route a pull request head takes (a person, automatic, or
// automatic in shadow mode) and whether everything the decision asks for is there. DecideFeature is
// its counterpart for a sub-issue's pull request into a feature branch. Execute approves
// and merges with the merger App's token through an injected GitHub function, so this package
// never holds a token and can be tested without a network.
//
// GitHub REST API (version 2022-11-28) as documented:
//
//   - Create a review: POST /repos/{owner}/{repo}/pulls/{n}/reviews with commit_id, body and
//     event (APPROVE, REQUEST_CHANGES or COMMENT).
//   - Merge a pull request: PUT /repos/{owner}/{repo}/pulls/{n}/merge with sha (the head the pull
//     request must still be at), merge_method, commit_title and commit_message. Answers 200 {sha, merged, message}, 403, 404,
//     405, 409 (the head moved), 422.
//
// Unverified (nothing here has run against GitHub): whether an approval by a GitHub App counts
// toward a branch protection rule that requires one approving review, which App permissions each
// call needs, and whether merging a change to .github/workflows/** needs the Workflows
// permission.
//
// What the tests cover (merge_test.go): every route and blocker of Decide, an exhaustive check
// of when the route is automatic, the reason texts, and Execute against a fake GitHub function.
package merge

import (
	"fmt"
	"slices"
	"strings"

	"github.com/paurosello/kfactory/internal/policy"
)

// AutomaticClasses are the classes that may merge without a person.
var AutomaticClasses = []string{policy.Low, policy.SecurityPatch}

// The routes Decide gives.
const (
	RouteHuman     = "human"
	RouteAutomatic = "automatic"
	RouteShadow    = "automatic (shadow)"
)

// Verdict is one reviewer's verdict: "pass", "changes", or "" when it has none yet.
type Verdict struct {
	Role    string
	Verdict string
}

// Verdicts holds one entry per reviewer of the definition's review stage, in the stage's order.
type Verdicts []Verdict

// View is what Decide looks at for one pull request head.
type View struct {
	Class             string // "" when the head has no route class
	Head              string
	Statuses          map[string]string // context -> state
	Required          []string
	Verdicts          Verdicts
	SecurityReviewers []string // reviewers with security: true
	Rounds            int
	MaxRounds         int // the definition's limits.rounds
	Behind            bool
	SecurityPatch     *policy.SecurityCheck // nil when the check did not run
	SecurityFindings  int
}

// Decision is the route of a head.
type Decision struct {
	Route   string
	Ready   bool
	Reasons []string
}

func orMissing(s string) string {
	if s == "" {
		return "missing"
	}
	return s
}

// Decide gives the route of a head.
//
// ready: every required context is success and every verdict is pass. When it is false the first
// reason is the first thing missing (what the kfactory/decision status says).
// automatic: ready, class low or security-patch, at least one security reviewer, not behind, no
// security finding, Rounds <= MaxRounds, and for security-patch the check OK. A head that
// qualifies but whose class is not in autoClasses gets "automatic (shadow)": a person merges it.
func Decide(view View, autoClasses []string) Decision {
	cls := view.Class
	missing, common := conditions(view)
	var blocks []string
	if cls != "" && !slices.Contains(AutomaticClasses, cls) {
		blocks = append(blocks, fmt.Sprintf("class %s is merged by a person", cls))
	}
	blocks = append(blocks, common...)
	if cls == policy.SecurityPatch {
		check := view.SecurityPatch
		switch {
		case check == nil:
			blocks = append(blocks, "the security patch check did not run")
		case !check.OK:
			reasons := strings.Join(check.Reasons, "; ")
			if reasons == "" {
				reasons = "no reason given"
			}
			blocks = append(blocks, "the security patch check failed: "+reasons)
		}
	}

	ready := len(missing) == 0
	if !ready || len(blocks) > 0 {
		return Decision{Route: RouteHuman, Ready: ready, Reasons: append(missing, blocks...)}
	}
	route := RouteShadow
	if slices.Contains(autoClasses, cls) {
		route = RouteAutomatic
	}
	reasons := []string{passed(view)}
	if cls == policy.SecurityPatch {
		reasons = append(reasons, "the security patch check passed")
		reasons = append(reasons, view.SecurityPatch.Reasons...)
	}
	if route == RouteShadow {
		reasons = append(reasons, fmt.Sprintf("class %s is not switched on for automatic merges", cls))
	}
	return Decision{Route: route, Ready: true, Reasons: reasons}
}

// DecideFeature gives the route of a sub-issue's head into its feature branch. Every class may
// merge there without a person, whatever the install's automatic classes: the feature branch's own
// pull request goes through Decide, at the highest class merged into it. The other conditions are
// Decide's: ready, at least one security reviewer, not behind, no security finding, and Rounds <=
// MaxRounds. The security patch check does not apply. There is no shadow route.
func DecideFeature(view View) Decision {
	missing, blocks := conditions(view)
	ready := len(missing) == 0
	if !ready || len(blocks) > 0 {
		return Decision{Route: RouteHuman, Ready: ready, Reasons: append(missing, blocks...)}
	}
	return Decision{Route: RouteAutomatic, Ready: true, Reasons: []string{passed(view),
		"a sub-issue merges into its feature branch"}}
}

// conditions are what both decisions ask for: what keeps the head from being ready, and what
// leaves a ready head to a person.
func conditions(view View) (missing, blocks []string) {
	missing = []string{}
	if view.Class == "" {
		missing = append(missing, "no route class on the head")
	}
	for _, context := range view.Required {
		state := view.Statuses[context]
		if state != "success" {
			missing = append(missing, fmt.Sprintf("%s is %s", context, orMissing(state)))
		}
	}
	for _, v := range view.Verdicts { // in the review stage's order
		if v.Verdict != "pass" {
			missing = append(missing, fmt.Sprintf("%s review is %s", v.Role, orMissing(v.Verdict)))
		}
	}
	// Without a security reviewer nothing has looked for security problems, so a person merges.
	if len(view.SecurityReviewers) == 0 {
		blocks = append(blocks, "no security reviewer in the definition")
	}
	if view.Rounds > view.MaxRounds {
		blocks = append(blocks, fmt.Sprintf("round %d is over the limit of %d", view.Rounds, view.MaxRounds))
	}
	if view.Behind {
		blocks = append(blocks, "the branch is behind its base")
	}
	if view.SecurityFindings != 0 {
		blocks = append(blocks, fmt.Sprintf("the security review has %d finding(s)", view.SecurityFindings))
	}
	return missing, blocks
}

// passed is the reason of a head that meets them all.
func passed(view View) string {
	return fmt.Sprintf("class %s, every required check success, every review pass, up to date, "+
		"no security finding, round %d of %d", view.Class, view.Rounds, view.MaxRounds)
}

// GitHub calls GitHub's REST API with the merger token. It returns the HTTP status and the
// decoded JSON object of the answer (nil when the body is not an object), and an error only when
// no answer came (an HTTP error status is not an error).
type GitHub func(method, path string, body any) (status int, answer map[string]any, err error)

// Result is what Execute did: the status and message are what GitHub answered to the last call
// made.
type Result struct {
	Merged  bool   `json:"merged"`
	Status  int    `json:"status"`
	Message string `json:"message"`
}

// message is the "message" string of a GitHub answer, "" when there is none.
func message(answer map[string]any) string {
	m, _ := answer["message"].(string)
	return m
}

// Commit is the message of the squash commit.
type Commit struct {
	Title string
	Body  string
}

// Execute approves the pull request at head and squash-merges it, passing sha=head so GitHub
// refuses if the head moved. The commit gets the given message, not GitHub's own, which quotes the
// messages of the commits with their round trailers. It never retries a refusal; when the approval is refused the merge
// is not attempted. An error of gh is returned as it is, with the result of the calls made
// before it.
func Execute(gh GitHub, repo string, number int, head string, commit Commit) (Result, error) {
	status, answer, err := gh("POST", fmt.Sprintf("/repos/%s/pulls/%d/reviews", repo, number), map[string]any{
		"commit_id": head, "event": "APPROVE",
		"body": "Approved by the kfactory merge step: kfactory/decision passed for this head."})
	if err != nil {
		return Result{}, err
	}
	if status != 200 {
		text := message(answer)
		if text == "" {
			text = "no message"
		}
		return Result{Merged: false, Status: status, Message: "approval refused: " + text}, nil
	}
	status, answer, err = gh("PUT", fmt.Sprintf("/repos/%s/pulls/%d/merge", repo, number),
		map[string]any{"sha": head, "merge_method": "squash", "commit_title": commit.Title, "commit_message": commit.Body})
	if err != nil {
		return Result{}, err
	}
	merged := status == 200 && answer != nil && answer["merged"] == true
	text := message(answer)
	if !merged {
		if text == "" {
			text = "no message"
		}
		text = "merge refused: " + text
	}
	return Result{Merged: merged, Status: status, Message: text}, nil
}
