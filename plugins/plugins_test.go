package plugins

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/definition"
)

func read(t *testing.T, path string, into any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

const name = "kfactory-studio"

// TestManifests: both manifests describe the same plugin at the released version, and
// release-please keeps that version.
func TestManifests(t *testing.T) {
	var released map[string]string
	read(t, "../.release-please-manifest.json", &released)
	var release struct {
		Packages map[string]struct {
			Files []struct{ Type, Path, Jsonpath string } `json:"extra-files"`
		}
	}
	read(t, "../release-please-config.json", &release)
	for _, folder := range []string{".claude-plugin", ".codex-plugin"} {
		var m struct{ Name, Version, Description, Skills string }
		path := filepath.Join(name, folder, "plugin.json")
		read(t, path, &m)
		if m.Name != name || m.Description == "" || m.Version != released["."] {
			t.Errorf("%s: %+v, released %s", path, m, released["."])
		}
		if m.Skills != "" {
			if st, err := os.Stat(filepath.Join(name, m.Skills)); err != nil || !st.IsDir() {
				t.Errorf("%s: skills %q is no folder", path, m.Skills)
			}
		}
		want := "plugins/" + filepath.ToSlash(path)
		found := false
		for _, f := range release.Packages["."].Files {
			found = found || f.Type == "json" && f.Path == want && f.Jsonpath == "$.version"
		}
		if !found {
			t.Errorf("release-please does not update %s", want)
		}
	}
}

// TestCatalogues: both catalogues are named kfactory and point at the plugin.
func TestCatalogues(t *testing.T) {
	type catalogue struct {
		Name    string
		Plugins []struct {
			Name   string
			Source json.RawMessage
		}
	}
	for _, path := range []string{"../.claude-plugin/marketplace.json", "../.agents/plugins/marketplace.json"} {
		var c catalogue
		read(t, path, &c)
		if c.Name != "kfactory" || len(c.Plugins) != 1 || c.Plugins[0].Name != name {
			t.Fatalf("%s: %+v", path, c)
		}
		source := ""
		if json.Unmarshal(c.Plugins[0].Source, &source) != nil {
			var s struct{ Source, Path string }
			if err := json.Unmarshal(c.Plugins[0].Source, &s); err != nil || s.Source != "local" {
				t.Fatalf("%s: source %s", path, c.Plugins[0].Source)
			}
			source = s.Path
		}
		if source != "./plugins/"+name {
			t.Errorf("%s: source %q", path, source)
		}
	}
}

var frontMatter = regexp.MustCompile(`(?s)\A---\n(.*?)\n---\n`)

// TestSkills: each skill has the front matter both tools need, and names only commands that the
// binary has.
func TestSkills(t *testing.T) {
	skills, err := StudioSkills()
	if err != nil || len(skills) != 2 {
		t.Fatal(skills, err)
	}
	commands := []string{"kfactory blueprint open FILE", `kfactory blueprint checked --finding "TEXT" FILE`,
		"kfactory blueprint send FILE", "kfactory llm commands blueprint"}
	// Without the flag the command records "ready", problems or not.
	if !strings.Contains(skills["check/SKILL.md"], `checked --finding "TEXT" FILE`) {
		t.Error("the check skill does not record its findings")
	}
	for _, outcome := range []string{"`outcome: changes`", "`outcome: sent`", "in the background"} {
		if !strings.Contains(skills["blueprint/SKILL.md"], outcome) {
			t.Errorf("the blueprint skill does not mention %s", outcome)
		}
	}
	for _, skill := range []string{"blueprint", "check"} {
		text := skills[skill+"/SKILL.md"]
		m := frontMatter.FindStringSubmatch(text)
		if m == nil {
			t.Fatalf("%s has no front matter", skill)
		}
		doc, err := definition.ParseYAML(m[1])
		if err != nil {
			t.Fatal(err)
		}
		if fm := doc.(map[string]any); fm["name"] != skill || fm["description"] == "" {
			t.Errorf("%s: %v", skill, fm)
		}
		if !strings.Contains(text, definition.IssueSpecPath) {
			t.Errorf("%s does not read the issue spec", skill)
		}
		found := regexp.MustCompile("`(kfactory [^`]*)`").FindAllStringSubmatch(text, -1)
		if len(found) == 0 {
			t.Errorf("%s names no command", skill)
		}
		for _, c := range found {
			if !slices.Contains(commands, c[1]) {
				t.Errorf("%s names an unknown command %q", skill, c[1])
			}
		}
	}
}
