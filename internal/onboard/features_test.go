package onboard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFeatureBranchRules(t *testing.T) {
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	for _, c := range []struct {
		rules, patterns string
		want            []string
	}{
		{"deletion\nnon_fast_forward", "main\nrelease/*", []string{"ok: No branch rule covers"}},
		{"", "", []string{"ok: No branch rule covers"}},
		{"creation\ndeletion\npull_request\npull_request", "main", []string{"warning: A ruleset covers feature branches (kfactory/issue-<n>) with creation, pull_request:"}},
		{"", "**/*", []string{`warning: The branch protection rule "**/*" also covers`}},
	} {
		script := "#!/bin/sh\ncase \"$*\" in\n *rules/branches/kfactory%2Fissue-1*) echo '" + c.rules + "' ;;\n *graphql*) echo '" + c.patterns + "' ;;\n *) exit 1 ;;\nesac\n"
		if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
		rows := options{root: "."}.featureBranchRules()
		if len(rows) != len(c.want) {
			t.Fatalf("%q: %v", c.rules, rows)
		}
		for i, r := range rows {
			if !strings.HasPrefix(r.Level+": "+r.Message, c.want[i]) {
				t.Errorf("%v, want %q", r, c.want[i])
			}
		}
	}
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0755); err != nil {
		t.Fatal(err)
	}
	if rows := (options{root: "."}).featureBranchRules(); len(rows) != 2 || rows[0].Level != "warning" || rows[1].Level != "warning" {
		t.Error(rows)
	}
}
