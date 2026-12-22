package onboard

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/plugins"
)

// fakeTools puts recording stand-ins of the named tools on an otherwise empty path. A tool whose
// name ends in ! fails.
func fakeTools(t *testing.T, names ...string) (calls func() string) {
	t.Helper()
	bin := t.TempDir()
	log := filepath.Join(bin, "calls")
	for _, n := range names {
		name, fails := strings.CutSuffix(n, "!")
		script := "#!/bin/sh\necho \"" + name + " $*\" >> '" + log + "'\n"
		if fails {
			script += "echo no network >&2\nexit 1\n"
		}
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	return func() string {
		b, _ := os.ReadFile(log)
		return string(b)
	}
}

// initWith runs init with the answers typed on a terminal.
func initWith(t *testing.T, root, typed string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := options{root: root, out: &out, in: strings.NewReader(typed), terminal: true}.init()
	return out.String(), err
}

func content(t *testing.T, root, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const claudeProject = "claude plugin marketplace add paurosello/kfactory --scope project\n" +
	"claude plugin install kfactory-studio@kfactory --scope project\n"

// The defaults: the line in AGENTS.md, and the skills for the whole project.
func TestInitAsksWithDefaults(t *testing.T) {
	calls := fakeTools(t, "claude", "codex")
	root := t.TempDir()
	out, err := initWith(t, root, "\n\n\n")
	if err != nil {
		t.Fatal(out, err)
	}
	if got := content(t, root, "AGENTS.md"); got != issueSpecLine+"\n" {
		t.Errorf("AGENTS.md: %q", got)
	}
	if got := calls(); got != claudeProject {
		t.Errorf("calls:\n%s", got)
	}
	skills, err := plugins.StudioSkills()
	if err != nil {
		t.Fatal(err)
	}
	for rel, text := range skills {
		if content(t, root, codexSkills+"/"+rel) != text {
			t.Errorf("%s was not copied", rel)
		}
	}
	for _, want := range []string{"commit .kfactory/, AGENTS.md, .claude/settings.json, .agents/skills/", "in their own clone"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in\n%s", want, out)
		}
	}
}

func TestInitAnswers(t *testing.T) {
	calls := fakeTools(t, "claude", "codex")
	root := t.TempDir()
	putFile(t, root, "AGENTS.md", "# Rules")
	if out, err := initWith(t, root, "maybe\nY\nyes\nuser\n"); err != nil {
		t.Fatal(out, err)
	}
	if got := content(t, root, "AGENTS.md"); got != "# Rules\n\n"+issueSpecLine+"\n" {
		t.Errorf("AGENTS.md: %q", got)
	}
	want := strings.ReplaceAll(claudeProject, "project", "user") +
		"codex plugin marketplace add paurosello/kfactory\ncodex plugin add kfactory-studio@kfactory\n"
	if got := calls(); got != want {
		t.Errorf("calls:\n%s", got)
	}
	if _, err := os.Stat(filepath.Join(root, ".agents")); !os.IsNotExist(err) {
		t.Error("a user install changed the repository")
	}

	// No to both; a line that is there is not asked about again.
	root = t.TempDir()
	if out, err := initWith(t, root, "no\nno\n"); err != nil || content(t, root, "AGENTS.md") != "" || calls() != want {
		t.Error(out, err)
	}
	root = t.TempDir()
	putFile(t, root, "AGENTS.md", "See "+definition.IssueSpecPath+".\n")
	if out, err := initWith(t, root, "n\n"); err != nil || strings.Contains(out, "Add a line") || content(t, root, "AGENTS.md") != "See "+definition.IssueSpecPath+".\n" {
		t.Error(out, err)
	}
}

// Without a terminal and without flags init changes nothing more and says how.
func TestInitWithoutTerminal(t *testing.T) {
	calls := fakeTools(t, "claude", "codex")
	root := t.TempDir()
	for name, run := range map[string]func(string) string{
		"no terminal": func(root string) string { return invoke(t, 0, "init", root) },
		"input ended": func(root string) string {
			out, err := initWith(t, root, "")
			if err != nil {
				t.Error(err)
			}
			return out
		},
	} {
		dir := filepath.Join(root, strings.ReplaceAll(name, " ", "-"))
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		out := run(dir)
		if content(t, dir, "AGENTS.md") != "" || calls() != "" {
			t.Errorf("%s: something was changed", name)
		}
		for _, want := range []string{issueSpecLine, "--agents-md=yes", "--studio=project", "codex plugin add kfactory-studio@kfactory"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: no %q in\n%s", name, want, out)
			}
		}
	}
}

func TestInitFlags(t *testing.T) {
	calls := fakeTools(t) // neither tool is installed
	root := t.TempDir()
	out := invoke(t, 0, "init", "--agents-md=yes", "--studio=project", root)
	if content(t, root, "AGENTS.md") == "" || content(t, root, codexSkills+"/check/SKILL.md") == "" || calls() != "" {
		t.Error(out)
	}
	if !strings.Contains(out, "claude is not on the path") || strings.Contains(out, ".claude/settings.json, ") {
		t.Error(out)
	}
	root = t.TempDir()
	if out := invoke(t, 0, "init", "--agents-md=no", "--studio=no", root); strings.Contains(out, "Studio skills") || content(t, root, "AGENTS.md") != "" {
		t.Error(out)
	}
	root = t.TempDir()
	invoke(t, 2, "init", "--studio=team", root)
	invoke(t, 2, "init", "--agents-md=maybe", root)
	if _, err := os.Stat(filepath.Join(root, ".kfactory")); !os.IsNotExist(err) {
		t.Error("a wrong flag must stop init before it writes")
	}
}

// A failed install leaves the definition and says what to run.
func TestInitInstallFails(t *testing.T) {
	fakeTools(t, "claude!")
	root := t.TempDir()
	putFile(t, root, codexSkills+"/check/SKILL.md", "someone else's\n")
	out, err := initWith(t, root, "no\nyes\nproject\n")
	if err == nil || !strings.Contains(err.Error(), "the definition is written") || !strings.Contains(err.Error(), "no network") ||
		!strings.Contains(err.Error(), "already exists with other content") {
		t.Fatal(out, err)
	}
	if !strings.Contains(out, claudeCommandsText()) || !strings.Contains(out, studioSkills) {
		t.Error(out)
	}
	if content(t, root, factoryPath) == "" || content(t, root, codexSkills+"/check/SKILL.md") != "someone else's\n" ||
		content(t, root, codexSkills+"/blueprint/SKILL.md") != "" {
		t.Error("the definition must stay and no skill may be replaced")
	}
}

func claudeCommandsText() string {
	return "  " + strings.ReplaceAll(strings.TrimSpace(claudeProject), "\n", "\n  ") + "\n"
}
