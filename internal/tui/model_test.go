package tui

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// The tests in this file check the JSON-to-model code, against the
// made-up fixture.

func findAgent(t *testing.T, c Cluster, name string) Agent {
	t.Helper()
	for _, a := range c.Agents {
		if a.Name == name {
			return a
		}
	}
	t.Fatalf("no Agent %s", name)
	return Agent{}
}

func TestAgentsGroupUnderTheRepositoryTheirAnnotationsName(t *testing.T) {
	c := fixtureCluster()
	var names []string
	for _, r := range c.Repos {
		names = append(names, r.Name)
	}
	if !reflect.DeepEqual(names, []string{"acme/shop", "acme/site"}) {
		t.Fatalf("repos %v", names)
	}
	shop := c.Repos[0]
	if !reflect.DeepEqual(shop.Installs, []string{"kfactory"}) || len(shop.Agents) != 6 {
		t.Fatalf("shop %+v", shop)
	}
	// An install with no Agents yet is still a repository.
	if len(c.Repos[1].Agents) != 0 || !reflect.DeepEqual(c.Repos[1].Installs, []string{"kfactory-site"}) {
		t.Fatalf("site %+v", c.Repos[1])
	}
}

func TestAnAgentWithOnlyARepoKeyTakesTheNameAnotherAgentGivesThatKey(t *testing.T) {
	c := fixtureCluster()
	bare := findAgent(t, c, "acceptance-tester-shop-16-8526fea")
	if bare.Repo != "acme/shop" || bare.SessionID != "" {
		t.Fatalf("bare %+v", bare)
	}
	found := false
	for _, i := range c.Repos[0].Agents {
		found = found || c.Agents[i].Name == bare.Name
	}
	if !found {
		t.Fatal("the bare acceptance tester is not listed under acme/shop")
	}
}

func TestLabelsAndAnnotationsAreAllOptional(t *testing.T) {
	a := parseAgent(obj{"metadata": obj{"name": "x", "namespace": "n"}})
	if a.Name != "x" || a.Namespace != "n" || a.Kind != "" || a.Issue != nil || a.Ready != nil || a.Phase != "" {
		t.Fatalf("agent %+v", a)
	}
	c := build([]obj{{"metadata": obj{"name": "x", "namespace": "n"}}}, nil, nil)
	if c.Repos[0].Name != "unknown repository" {
		t.Fatalf("repo %q", c.Repos[0].Name)
	}
}

func TestAnAgentReadsItsPhaseReadyConditionAndReferences(t *testing.T) {
	a := findAgent(t, fixtureCluster(), "author-shop-6")
	if a.Issue == nil || *a.Issue != 6 || a.PR == nil || *a.PR != 7 {
		t.Fatalf("issue %v pr %v", a.Issue, a.PR)
	}
	if a.Ready == nil || *a.Ready {
		t.Fatalf("ready %v", a.Ready)
	}
	if a.Phase != "Failed" || !strings.Contains(a.LastError, "turn timed out") {
		t.Fatalf("phase %q error %q", a.Phase, a.LastError)
	}
	if a.ModelConfig != "kfactory-model" || !reflect.DeepEqual(a.MCPServers, []string{"kfactory-author"}) {
		t.Fatalf("model %q servers %v", a.ModelConfig, a.MCPServers)
	}
}

func TestTheDefinitionComesFromTheInstallsNamespace(t *testing.T) {
	c := fixtureCluster()
	rd := c.Repos[0].Definition
	if rd == nil || rd.Namespace != "kfactory" || rd.Definition == nil {
		t.Fatalf("definition %+v", rd)
	}
	d := rd.Definition
	if d.SourceKind != "repository" || d.Gate != "spec-gate" || d.Route != "router" {
		t.Fatalf("source %q gate %q", d.SourceKind, d.Gate)
	}
	if !reflect.DeepEqual(d.Review, []string{"acceptance-tester", "security"}) {
		t.Fatalf("review %v", d.Review)
	}
	if !d.Roles["security"].Security || d.Policy.Low.MaxLines == nil || *d.Policy.Low.MaxLines != 80 {
		t.Fatalf("roles %+v low %+v", d.Roles["security"], d.Policy.Low)
	}
	if !reflect.DeepEqual(d.ChecksRequired, []string{"ci", "security-scan"}) {
		t.Fatalf("checks %v", d.ChecksRequired)
	}
	// Labels come in key order.
	if d.Labels[0].Key != "needsHuman" || d.Labels[len(d.Labels)-1].Key != "trigger" {
		t.Fatalf("labels %v", d.Labels)
	}
	// No ConfigMap in the second install's namespace.
	if c.Repos[1].Definition != nil {
		t.Fatalf("site definition %+v", c.Repos[1].Definition)
	}
}

func TestADefinitionThatIsNotJSONIsReportedNotDropped(t *testing.T) {
	c := build(nil, fixtureDeployments(), []namespacedText{{"kfactory", "acme/shop", "nope"}})
	for _, r := range c.Repos {
		if r.Name == "acme/shop" {
			if r.Definition == nil || r.Definition.Definition != nil || !strings.Contains(r.Definition.Err, "not JSON") {
				t.Fatalf("definition %+v", r.Definition)
			}
			return
		}
	}
	t.Fatal("no acme/shop")
}

func TestADefinitionThatIsNotAnObjectIsReported(t *testing.T) {
	if _, err := parseDefinition("[1]"); err == nil || !strings.Contains(err.Error(), "not a JSON object") {
		t.Fatalf("err %v", err)
	}
}

func TestValuesOfTheWrongTypeCountAsAbsent(t *testing.T) {
	d, err := parseDefinition(`{"stages": {"gate": 5, "review": ["a", 1]}, "labels": {"x": 1, "y": "z"}, "limits": {"rounds": 2.5}, "roles": {"r": {"security": "yes"}}}`)
	if err != nil {
		t.Fatal(err)
	}
	if d.Gate != "" || !reflect.DeepEqual(d.Review, []string{"a"}) || len(d.Labels) != 1 || d.Rounds != nil || d.Roles["r"].Security {
		t.Fatalf("definition %+v", d)
	}
	if d.SourceKind != "unknown" {
		t.Fatalf("source %q", d.SourceKind)
	}
}

func TestTheStarterDefinitionReads(t *testing.T) {
	text, err := os.ReadFile("../testdata/golden/starter-definition.json")
	if err != nil {
		t.Skip("golden file not present:", err)
	}
	d, err := parseDefinition(string(text))
	if err != nil {
		t.Fatal(err)
	}
	if d.Author == "" || len(d.Roles) == 0 || d.Rounds == nil || d.Roles[d.Author].Prompt == "" {
		t.Fatalf("definition %+v", d)
	}
}

func TestAnAgentWithNoAnnotationTakesTheOneInstallInItsNamespace(t *testing.T) {
	agent := obj{"metadata": obj{"name": "x", "namespace": "kfactory-site"}}
	c := build([]obj{agent}, fixtureDeployments(), nil)
	for _, r := range c.Repos {
		if r.Name == "acme/site" && len(r.Agents) == 1 {
			return
		}
	}
	t.Fatalf("repos %+v", c.Repos)
}

func TestTimestampsAndAges(t *testing.T) {
	if v, ok := parseTime("1970-01-01T00:00:00Z"); !ok || v != 0 {
		t.Fatal(v, ok)
	}
	if v, ok := parseTime("2026-12-14T17:14:09Z"); !ok || v != 1_797_268_449 {
		t.Fatal(v, ok)
	}
	if _, ok := parseTime("yesterday"); ok {
		t.Fatal("parsed yesterday")
	}
	now := int64(1_797_268_449)
	for in, want := range map[string]string{
		"2026-12-14T17:13:09Z": "60s",
		"2026-12-14T16:14:09Z": "60m",
		"2026-12-12T17:14:09Z": "2d",
		"":                     "-",
	} {
		if got := age(in, now); got != want {
			t.Errorf("age(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPlatformReferences(t *testing.T) {
	a := parseAgent(map[string]any{"spec": map[string]any{
		"template":   map[string]any{"ref": map[string]any{"name": "shared-author"}},
		"harnessRef": map[string]any{"name": "platform-runtime"},
	}})
	if a.TemplateRef != "shared-author" || a.HarnessRef != "platform-runtime" || a.ModelConfig != "" {
		t.Fatal(a)
	}
}

func TestOneInstallWatchingTwoRepositories(t *testing.T) {
	deployment := obj{
		"metadata": obj{"namespace": "kfactory", "name": "kfactory-controller"},
		"spec": obj{"template": obj{"spec": obj{"containers": []any{obj{"name": "controller", "env": []any{
			obj{"name": "KFACTORY_REPOS", "value": "acme/shop, acme/api"},
		}}}}}},
	}
	c := build(nil, []obj{deployment}, []namespacedText{{"kfactory", "acme/api", "{}"}, {"kfactory", "acme/shop", "nope"}})
	if len(c.Repos) != 2 || c.Repos[0].Name != "acme/api" || c.Repos[1].Name != "acme/shop" {
		t.Fatalf("%+v", c.Repos)
	}
	for _, r := range c.Repos {
		if !reflect.DeepEqual(r.Installs, []string{"kfactory"}) || r.Definition == nil {
			t.Fatalf("%s: %+v", r.Name, r)
		}
	}
	if c.Repos[0].Definition.Err != "" || !strings.Contains(c.Repos[1].Definition.Err, "not JSON") {
		t.Fatalf("%+v %+v", c.Repos[0].Definition, c.Repos[1].Definition)
	}
}
