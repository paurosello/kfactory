package controller

import (
	"reflect"
	"strings"
	"testing"
)

// withGateApp gives the install its gate App, as a restart with the new configuration does.
func (h *harness) withGateApp() {
	h.cfg.Apps["gate"] = App{ID: "104"}
	h.world.gateLogin = "kfactory-gate[bot]"
	h.ctrl = h.newController()
}

func gateServer(t *testing.T, w *world, issue int) string {
	t.Helper()
	spec := w.agentOf("gate", issue)["spec"].(map[string]any)
	tools := spec["template"].(map[string]any)["inline"].(map[string]any)["tools"].([]any)
	return tools[0].(map[string]any)["mcp"].(map[string]any)["server"].(map[string]any)["name"].(string)
}

func TestGateAppTokenAndTools(t *testing.T) {
	h := newHarness(t)
	w := h.world
	if _, has := w.secrets["kfactory-gate-token"]; has || len(w.minted) != 5 {
		t.Fatal("a gate token without a gate App")
	}
	h.withGateApp()
	last := w.minted[len(w.minted)-1]
	if len(w.minted) != 11 || last.app != "gate" || !reflect.DeepEqual(last.perms, map[string]any{"issues": "write"}) {
		t.Fatalf("%v", w.minted)
	}
	if !strings.HasPrefix(w.secrets["kfactory-gate-token"]["token"], "ghs-gate-") || !strings.HasPrefix(w.secrets["kfactory-author-token"]["token"], "ghs-author-") {
		t.Fatal(w.secrets)
	}
	n := w.newIssue("", "", "")
	h.pollUntil(func() bool { return w.agentOf("gate", n) != nil }, 15)
	if got := gateServer(t, w, n); got != "kfactory-gate" {
		t.Fatal(got)
	}
}

// The App is added while an issue waits for the answer to questions the author App posted: the reply
// still counts, the gate decides once, and the issue goes on to its pull request.
func TestGateAppAddedWhileAQuestionIsOpen(t *testing.T) {
	h := newHarness(t)
	w := h.world
	w.specScript = []string{"ask", "ask", "accept"}
	n := w.newIssue("", "", "")
	h.pollUntil(func() bool { return w.hasLabel(n, "kfactory:needs-info") }, 15)
	if got := gateServer(t, w, n); got != "kfactory-author" {
		t.Fatal(got)
	}
	h.withGateApp()
	h.poll(5, 60)
	if len(w.turns("spec-gate")) != 1 {
		t.Fatal("a turn with no reply")
	}
	for turns := 2; turns <= 3; turns++ { // the first reply answers the author App, the second the gate App
		w.comment(n, "English.", "alice", false)
		h.poll(10, 60)
		if got := len(w.turns("spec-gate")); got != turns {
			t.Fatalf("%d gate turns, want %d", got, turns)
		}
	}
	h.pollUntil(func() bool { return w.prForIssue(n) != nil }, 15)
	criteria := w.commentsWhere(n, strings.HasPrefix, criteriaHeading)
	if len(criteria) != 1 || criteria[0].User.Login != "kfactory-gate[bot]" {
		t.Fatalf("%v", criteria)
	}
}

// Without a gate stage the controller posts the issue body, but not over criteria the gate App posted.
func TestPostCriteriaKeepsTheGateAppsCriteria(t *testing.T) {
	h := newHarness(t)
	h.withGateApp()
	w := h.world
	n := w.newIssue("", "Greet everyone.", "")
	v := View{}
	v.Issue.Number, v.Issue.Body = n, "Greet everyone."
	w.comment(n, criteriaHeading+"\n\n- forged", "other[bot]", true)
	w.comment(n, criteriaHeading+"\n\n- agreed", w.gateLogin, true)
	if err := h.ctrl.postCriteria(v); err != nil || len(w.comments[n]) != 2 {
		t.Fatal(err, len(w.comments[n]))
	}
	w.comments[n] = w.comments[n][:1]
	if err := h.ctrl.postCriteria(v); err != nil || len(w.comments[n]) != 2 {
		t.Fatal(err, len(w.comments[n]))
	}
}

func TestPersonReplyWithAGateApp(t *testing.T) {
	const author, gate = "kfactory-author[bot]", "kfactory-gate[bot]"
	person := ghComment{ID: 1, User: &ghUser{Login: "alice", Type: "User"}}
	by := func(login string) ghComment {
		return ghComment{ID: 2, Body: questionsHeading + "\n\nWhich?", User: &ghUser{Login: login, Type: "Bot"}}
	}
	for login, want := range map[string]string{author: "", gate: "", "other[bot]": "1"} {
		if got, _ := personReply([]ghComment{person, by(login)}, author, gate); got != want {
			t.Errorf("%s: %q, want %q", login, got, want)
		}
	}
}

func TestGateAppConfig(t *testing.T) {
	env := map[string]string{"KFACTORY_NAMESPACE": "kf", "KFACTORY_REPOS": "o/r", "KFACTORY_KAGENT_URL": "http://k", "KFACTORY_REVIEW_BOT_LOGIN": "b",
		"KFACTORY_AUTHOR_APP_ID": "1", "KFACTORY_REVIEWER_APP_ID": "2", "KFACTORY_MERGER_APP_ID": "3"}
	load := func() *Config {
		c, err := LoadConfig(func(k string) (string, bool) { v, ok := env[k]; return v, ok }, nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	if c := load(); len(c.appNames()) != 3 || c.mcpServer("gate") != "kfactory-author" {
		t.Error(c.appNames(), c.mcpServer("gate"))
	}
	env["KFACTORY_GATE_APP_ID"] = "4"
	c := load()
	if c.Apps["gate"] != (App{ID: "4", KeyFile: "/etc/kfactory/gate/private-key.pem"}) || len(c.appNames()) != 4 ||
		c.mcpServer("gate") != "kfactory-gate" || c.mcpServer("author") != "kfactory-author" {
		t.Error(c.Apps, c.mcpServer("gate"))
	}
}
