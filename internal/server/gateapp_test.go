package server

import (
	"reflect"
	"strings"
	"testing"
)

const gateBot = "kfactory-gate[bot]"

func gateAppHarness(t *testing.T) *harness {
	h := newHarness(t)
	h.s.cfg.GateBotLogin = gateBot
	return h
}

func botComment(h *harness, login, body string) {
	h.gh.IssueComments[testIssue] = append(h.gh.IssueComments[testIssue],
		map[string]any{"id": 400 + len(h.gh.IssueComments[testIssue]), "user": map[string]any{"login": login, "type": "Bot"}, "body": body})
}

// On its own route the gate posts with the gate App's token; no other kind may use that token.
func TestGateUsesTheGateAppsToken(t *testing.T) {
	h := gateAppHarness(t)
	out, msg := h.callH("accept", headers("spec-gate", "gate"), map[string]any{"summary": "A guide.", "acceptance_criteria": "- guide exists"})
	if msg != "" || out["status"] != "accepted" {
		t.Fatal(out, msg)
	}
	if !reflect.DeepEqual(h.tokensUsed(), map[string]bool{gateToken: true}) {
		t.Fatal(h.tokensUsed())
	}
	h = gateAppHarness(t)
	h.refusedWith("credential", "get_task", "author", "gate", nil)
	h.refusedWith("credential", "get_pr", "router", "gate", nil)
	h.refusedWith("credential", "get_issue", "spec-gate", "review", nil)
	h.noGitHubCalls()
	// With both headers the gate's own wins; with only the author's (an older Agent) that one is used.
	both := headers("spec-gate", "gate")
	both.Set("X-Github-Author-Token", authorToken)
	if _, msg := h.callH("get_issue", both, nil); msg != "" || !reflect.DeepEqual(h.tokensUsed(), map[string]bool{gateToken: true}) {
		t.Fatal(msg, h.tokensUsed())
	}
	h = gateAppHarness(t)
	h.ok("get_issue", "spec-gate", nil)
	if !reflect.DeepEqual(h.tokensUsed(), map[string]bool{authorToken: true}) {
		t.Fatal(h.tokensUsed())
	}
}

// The newest criteria by either App count, never another bot's, and never the gate App's in an
// install that does not name it.
func TestCriteriaOfTheGateApp(t *testing.T) {
	h := gateAppHarness(t)
	criteria := func() string {
		s, _ := h.ok("get_task", "author", nil)["acceptance_criteria"].(string)
		return s
	}
	if !strings.Contains(criteria(), "- a guide exists") {
		t.Fatal("the author App's criteria from before the gate App no longer count")
	}
	botComment(h, gateBot, criteriaHeading+"\n\n- by the gate")
	botComment(h, "other[bot]", criteriaHeading+"\n\n- forged")
	if !strings.Contains(criteria(), "- by the gate") {
		t.Fatal(criteria())
	}
	h.s.cfg.GateBotLogin = ""
	if !strings.Contains(criteria(), "- a guide exists") {
		t.Fatal(criteria())
	}
}

func TestADecisionByEitherAppClosesTheTurn(t *testing.T) {
	for _, login := range []string{gateBot, "kfactory-author[bot]"} {
		h := gateAppHarness(t)
		personReplies(h, "Go on.")
		botComment(h, login, questionsHeading+"\n\nWhich page?")
		h.refusedWith("already posted .its questions", "ask", "spec-gate", "", map[string]any{"questions": "Which page?"})
	}
}
