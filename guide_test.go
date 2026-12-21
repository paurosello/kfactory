package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/catalog"
	"github.com/paurosello/kfactory/internal/definition"
)

func query(t *testing.T, args ...string) result {
	t.Helper()
	var out, errs bytes.Buffer
	if code := guide(append(args, "--json"), &out, &errs); code != 0 {
		t.Fatalf("%v: %s", args, errs.String())
	}
	var r result
	if err := json.Unmarshal(out.Bytes(), &r); err != nil {
		t.Fatal(err)
	}
	if r.Version != version {
		t.Fatal("missing version")
	}
	return r
}

func TestCatalogMatchesCheckout(t *testing.T) {
	index, err := os.ReadFile("llms.txt")
	if err != nil {
		t.Fatal(err)
	}
	full := query(t, "full")
	if full.Content != string(index) || len(full.Documents) != len(full.Topics) {
		t.Fatal("incomplete export")
	}
	for _, topic := range full.Topics {
		data, err := os.ReadFile(topic.Path)
		if err != nil {
			t.Fatal(err)
		}
		if full.Documents[topic.Path] != string(data) || query(t, "docs", topic.ID).Content != string(data) {
			t.Errorf("stale %s", topic.Path)
		}
	}
	for _, c := range commands() {
		r := query(t, append([]string{"commands"}, strings.Fields(c.Name)...)...)
		if len(r.Commands) != 1 || r.Commands[0].Name != c.Name {
			t.Fatalf("missing %s", c.Name)
		}
		if c.Name != "version" && r.Commands[0].Details == "" {
			t.Errorf("missing CLI section for %s", c.Name)
		}
	}
}

func TestOfflineOnboarding(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("PATH", "")
	if len(query(t).Topics) == 0 {
		t.Fatal("no entry points")
	}
	task := query(t, "tasks", "onboard")
	if task.Content != query(t, "docs", "onboard", "--section", "quick-procedure").Content || !strings.Contains(task.Content, "onboard --json") || !strings.Contains(task.Content, "--expect") || len(task.Next) != 0 {
		t.Fatal("expected a self-contained quick procedure")
	}
	cmd := query(t, "commands", "onboard").Commands[0]
	if !strings.Contains(cmd.Details, "--apply") || !slices.ContainsFunc(cmd.Flags, func(f option) bool { return f.Name == "local" && f.Default == "false" }) {
		t.Fatal(cmd)
	}
	d, err := definition.LoadStarter()
	if err != nil {
		t.Fatal(err)
	}
	var expected map[string]json.RawMessage
	if err := json.Unmarshal([]byte(definition.Dumps(d)), &expected); err != nil {
		t.Fatal(err)
	}
	cfg := query(t, "config", "policy")
	want, _ := json.Marshal(expected["policy"])
	if !bytes.Equal(cfg.Defaults, want) || !slices.Contains(cfg.Fields["policy.low"], "test_paths") {
		t.Fatal("policy drift")
	}
	hits := query(t, "search", "BrAnCh PrOtEcTiOn").Matches
	if len(hits) == 0 || len(hits) > 20 {
		t.Fatal(len(hits))
	}
	for _, hit := range hits {
		r := query(t, strings.Fields(strings.TrimPrefix(hit.Read, "kfactory llm "))...)
		if !strings.Contains(r.Content, hit.Text) && len(r.Commands) == 0 {
			t.Error(hit)
		}
	}
	files, _ := os.ReadDir(".")
	if len(files) > 0 {
		t.Error("discovery wrote files")
	}
}

func TestSectionBoundaries(t *testing.T) {
	data := []byte("# Parent\n## Same\n~~~\n# example\n~~~\n## Same\nend\n# Other\n")
	ss := catalog.Sections(data)
	if len(ss) != 4 || ss[2].ID != "same-2" || ss[0].End != ss[3].Start || ss[1].End != ss[2].Start {
		t.Fatal(ss)
	}
	for _, bad := range []string{"[x](../a.md)", "[x](https://example.org/a)", "[x](a.md) [y](dir/a.md)"} {
		if _, err := catalog.Index([]byte(bad)); err == nil {
			t.Error(bad)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range []string{"docs unknown", "commands missing", "config bad", "config profiles", "docs contract --section", "docs contract --section missing", "search", "full --toc"} {
		var out, errs bytes.Buffer
		if guide(strings.Fields(args), &out, &errs) != 2 || out.Len() != 0 || errs.Len() == 0 {
			t.Error(args)
		}
	}
}

func TestCompactDefaults(t *testing.T) {
	compact := query(t, "config", "defaults")
	full := query(t, "full")
	roles := query(t, "config", "roles")
	var a, b map[string]json.RawMessage
	var names []string
	var details map[string]json.RawMessage
	for _, item := range []struct {
		data json.RawMessage
		dst  any
	}{{compact.Defaults, &a}, {full.Defaults, &b}, {roles.Defaults, &details}} {
		if err := json.Unmarshal(item.data, item.dst); err != nil {
			t.Fatal(err)
		}
	}
	if err := json.Unmarshal(a["roles"], &names); err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 || !slices.Equal(names, slices.Sorted(maps.Keys(details))) || !bytes.Equal(b["roles"], roles.Defaults) {
		t.Fatal("role summary or full prompts drifted")
	}
	delete(a, "roles")
	delete(b, "roles")
	if !reflect.DeepEqual(a, b) {
		t.Fatal("non-role defaults changed")
	}
}

func TestAgentSchemas(t *testing.T) {
	for _, name := range []string{"onboard", "find"} {
		for _, args := range [][]string{{"schema", name}, {"schema", name, "--json"}} {
			var out, errs bytes.Buffer
			if guide(args, &out, &errs) != 0 {
				t.Fatal(errs.String())
			}
			var schema struct{ Properties map[string]json.RawMessage }
			if err := json.Unmarshal(out.Bytes(), &schema); err != nil || len(schema.Properties) == 0 {
				t.Fatal(err, out.String())
			}
		}
	}
}
