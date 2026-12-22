package cluster

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

// The tests in this file check the JSON-to-model code, against the
// made-up fixture.

func findAgent(t *testing.T, c State, name string) Agent {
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
	if !reflect.DeepEqual(shop.installs, []string{"kfactory"}) || len(shop.Agents) != 6 {
		t.Fatalf("shop %+v", shop)
	}
	// An install with no Agents yet is still a repository.
	if len(c.Repos[1].Agents) != 0 || !reflect.DeepEqual(c.Repos[1].installs, []string{"kfactory-site"}) {
		t.Fatalf("site %+v", c.Repos[1])
	}
}

func TestAnAgentWithOnlyARepoKeyTakesTheNameAnotherAgentGivesThatKey(t *testing.T) {
	c := fixtureCluster()
	bare := findAgent(t, c, "acceptance-tester-shop-16-8526fea")
	if bare.Repo != "" || bare.SessionID != "" {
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
	if a.Name != "x" || a.Namespace != "n" || a.Kind != "" || a.Issue != nil || a.ModelConfig != "" || a.Phase != "" {
		t.Fatalf("agent %+v", a)
	}
	c := build([]obj{{"metadata": obj{"name": "x", "namespace": "n"}}}, nil, nil)
	if c.Repos[0].Name != "unknown repository" {
		t.Fatalf("repo %q", c.Repos[0].Name)
	}
}

func TestAnAgentReadsItsPhaseErrorAndModel(t *testing.T) {
	a := findAgent(t, fixtureCluster(), "author-shop-6")
	if a.Issue == nil || *a.Issue != 6 || a.PR == nil || *a.PR != 7 {
		t.Fatalf("issue %v pr %v", a.Issue, a.PR)
	}
	if a.Phase != "Failed" || !strings.Contains(a.LastError, "turn timed out") {
		t.Fatalf("phase %q error %q", a.Phase, a.LastError)
	}
	if a.ModelConfig != "kfactory-model" {
		t.Fatalf("model %q", a.ModelConfig)
	}
}

func TestTheDefinitionComesFromTheInstallsNamespace(t *testing.T) {
	c := fixtureCluster()
	d := c.Repos[0].Definition
	if d == nil || d.Gate != "spec-gate" || d.Author != "author" || d.Route != "router" {
		t.Fatalf("definition %+v", d)
	}
	if !reflect.DeepEqual(d.Review, []string{"acceptance-tester", "security"}) {
		t.Fatalf("review %v", d.Review)
	}
	// No ConfigMap in the second install's namespace.
	if c.Repos[1].Definition != nil {
		t.Fatalf("site definition %+v", c.Repos[1].Definition)
	}
}

func TestADefinitionThatIsNotJSONIsLeftOut(t *testing.T) {
	if _, err := parseDefinition("nope"); err == nil || !strings.Contains(err.Error(), "not JSON") {
		t.Fatalf("err %v", err)
	}
	for _, r := range build(nil, fixtureDeployments(), []namespacedText{{"kfactory", "acme/shop", "nope"}}).Repos {
		if r.Name == "acme/shop" {
			if r.Definition != nil {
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
	d, err := parseDefinition(`{"stages": {"gate": 5, "review": ["a", 1]}}`)
	if err != nil {
		t.Fatal(err)
	}
	if d.Gate != "" || !reflect.DeepEqual(d.Review, []string{"a"}) {
		t.Fatalf("definition %+v", d)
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
	if d.Gate == "" || d.Author == "" || d.Route == "" || len(d.Review) == 0 {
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
		if !reflect.DeepEqual(r.installs, []string{"kfactory"}) {
			t.Fatalf("%s: %+v", r.Name, r)
		}
	}
	if c.Repos[0].Definition == nil || c.Repos[1].Definition != nil {
		t.Fatalf("%+v %+v", c.Repos[0].Definition, c.Repos[1].Definition)
	}
}
