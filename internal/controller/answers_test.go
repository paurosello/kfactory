package controller

import (
	"net/url"
	"strings"
	"testing"
)

// On a public repository only the issue's author and people with access answer the gate.
func TestWhoAnswersTheGate(t *testing.T) {
	const asked, criteria = "kfactory:needs-info", "kfactory:ready"
	type access struct {
		status           int
		permission, role string
	}
	start := func(t *testing.T, private bool, who map[string]access) (*harness, int) {
		h := newHarness(t)
		w := h.world
		w.githubHook = func(method, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
			if p == "/repos/"+w.repo {
				return 200, map[string]any{"default_branch": "main", "private": private}, true
			}
			if login, ok := strings.CutPrefix(p, "/repos/"+w.repo+"/collaborators/"); ok {
				a, known := who[strings.TrimSuffix(login, "/permission")]
				if !known {
					t.Errorf("access of %s was looked up", login)
				}
				return a.status, map[string]any{"permission": a.permission, "role_name": a.role}, true
			}
			return 0, nil, false
		}
		n := w.newIssue("", "", "") // by alice
		w.specScript = []string{"ask", "accept"}
		h.pollUntil(func() bool { return w.hasLabel(n, asked) }, 15)
		return h, n
	}

	for _, tc := range []struct {
		name, login, association string
		private                  bool
		access                   map[string]access
		counts                   bool
	}{
		{name: "author of the issue", login: "alice", association: "NONE", counts: true},
		{name: "owner", login: "olga", association: "OWNER", counts: true},
		{name: "member", login: "mia", association: "MEMBER", counts: true},
		{name: "collaborator", login: "cara", association: "COLLABORATOR", counts: true},
		{name: "member with hidden membership", login: "hana", association: "CONTRIBUTOR", counts: true,
			access: map[string]access{"hana": {200, "write", "maintain"}}},
		{name: "triage role", login: "tom", association: "NONE", counts: true, access: map[string]access{"tom": {200, "read", "triage"}}},
		{name: "stranger", login: "mallory", association: "NONE", access: map[string]access{"mallory": {200, "read", "read"}}},
		{name: "earlier contributor", login: "carl", association: "CONTRIBUTOR", access: map[string]access{"carl": {200, "read", "read"}}},
		{name: "unknown to GitHub", login: "gone", association: "NONE", access: map[string]access{"gone": {status: 404}}},
		{name: "deleted account", login: "", association: "NONE"},
		{name: "anyone on a private repository", login: "rita", association: "NONE", private: true, counts: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, n := start(t, tc.private, tc.access)
			w := h.world
			w.comment(n, "English, please.", tc.login, false).Association = tc.association
			if tc.counts {
				h.pollUntil(func() bool { return w.hasLabel(n, criteria) }, 15)
				return
			}
			h.poll(20, 15)
			if got := len(w.turns("spec-gate")); got != 1 || !w.hasLabel(n, asked) {
				t.Errorf("the comment was taken for an answer: %d gate turns", got)
			}
		})
	}

	t.Run("a stranger neither hides an answer nor delays it", func(t *testing.T) {
		h, n := start(t, false, map[string]access{"mallory": {200, "read", "read"}})
		w := h.world
		answer := w.comment(n, "English, please.", "olga", false)
		answer.Association = "OWNER"
		for range 3 {
			w.comment(n, "No, Klingon!", "mallory", false).Association = "NONE"
			h.poll(1, 25) // each would restart the wait if it counted
		}
		h.pollUntil(func() bool { return w.hasLabel(n, criteria) }, 15)
		if got := len(w.turns("spec-gate")); got != 2 {
			t.Errorf("%d gate turns", got)
		}
	})
}

func TestAnswersFailsWhenAccessIsUnknown(t *testing.T) {
	h := newHarness(t)
	w := h.world
	w.githubHook = func(_, p string, _ url.Values, _ map[string]any, _ string) (int, any, bool) {
		if strings.Contains(p, "/collaborators/") {
			return 502, map[string]any{"message": "boom"}, true
		}
		return 200, map[string]any{"private": false}, true
	}
	cm := ghComment{ID: 1, User: &ghUser{Login: "hana", Type: "User"}, Association: "NONE"}
	if _, err := h.ctrl.answers(ghIssue{}, []ghComment{cm}); err == nil {
		t.Error("a failed lookup was taken for an answer about access")
	}
}
