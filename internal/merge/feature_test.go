package merge

import (
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/policy"
)

func TestDecideFeature(t *testing.T) {
	for _, cls := range []string{"low", "security-patch", "normal", "sensitive"} {
		if d := DecideFeature(view(func(v *View) { v.Class = cls })); d.Route != RouteAutomatic || !d.Ready {
			t.Errorf("%s: %+v", cls, d)
		}
	}
	// the attestation and the install's classes say nothing about a merge into a feature branch
	if d := DecideFeature(view(func(v *View) {
		v.Class, v.SecurityPatch = "security-patch", &policy.SecurityCheck{Reasons: []string{"no advisory"}}
	})); d.Route != RouteAutomatic {
		t.Errorf("%+v", d)
	}
	for text, change := range map[string]func(*View){
		"no route class":        func(v *View) { v.Class = "" },
		"ci is pending":         func(v *View) { v.Statuses["ci"] = "pending" },
		"security review is":    func(v *View) { v.Verdicts[1].Verdict = "" },
		"no security reviewer":  func(v *View) { v.SecurityReviewers = nil },
		"behind its base":       func(v *View) { v.Behind = true },
		"2 finding(s)":          func(v *View) { v.SecurityFindings = 2 },
		"round 4 is over the l": func(v *View) { v.Rounds = 4 },
	} {
		d := DecideFeature(view(change))
		if d.Route != RouteHuman || !strings.Contains(strings.Join(d.Reasons, "\n"), text) {
			t.Errorf("%s: %+v", text, d)
		}
	}
}
