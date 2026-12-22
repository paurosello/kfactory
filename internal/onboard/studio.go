package onboard

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/plugins"
)

// The two questions kfactory init asks after it wrote the definition: a line in AGENTS.md that
// points at the issue spec, and the kfactory Studio skills.
//
// How each tool gets the skills (Claude Code 2.1.355 and Codex 0.179.0, tried with a local copy
// of the catalogue, not yet with the published one):
//
//   - Claude Code, project or user: its own CLI adds the catalogue and installs the plugin with
//     the matching --scope. A project install writes .claude/settings.json. Committed, it turns
//     the plugin on for everyone, but each person still installs it once per clone.
//   - Codex, user: its own CLI adds the catalogue and the plugin.
//   - Codex, project: Codex has no project install of a plugin, but reads skills from
//     .agents/skills in the repository, so the two skill folders are copied there.

const (
	studioSource  = "paurosello/kfactory"
	studioPlugin  = "kfactory-studio@kfactory"
	studioSkills  = "https://github.com/" + studioSource + "/tree/main/plugins/kfactory-studio/skills"
	codexSkills   = ".agents/skills"
	agentsFile    = "AGENTS.md"
	issueSpecLine = "Before you open an issue, read [" + definition.IssueSpecPath + "](" + definition.IssueSpecPath +
		"): it says what an issue must and must not contain."
	// The Claude Code and Codex commands clone the catalogue's repository.
	installLimit = 3 * time.Minute
)

func isTerminal(v any) bool {
	f, ok := v.(*os.File)
	return ok && term.IsTerminal(int(f.Fd()))
}

func (o options) checkAnswers() error {
	if !slices.Contains([]string{"", "yes", "no"}, o.agentsMD) {
		return errors.New("--agents-md must be yes or no")
	}
	if !slices.Contains([]string{"", "project", "user", "no"}, o.studio) {
		return errors.New("--studio must be project, user or no")
	}
	return nil
}

// asker reads one answer per line. ended is set once the input is over: nobody is there to ask.
type asker struct {
	in    *bufio.Reader
	out   io.Writer
	ended bool
}

// choose asks until the answer is one of options; def is what an empty answer means. A single
// letter is enough. It returns "" when the input ended.
func (a *asker) choose(question string, options []string, def string) string {
	for !a.ended {
		fmt.Fprintf(a.out, "%s [%s] (default %s): ", question, strings.Join(options, "/"), def)
		line, err := a.in.ReadString('\n')
		answer := strings.ToLower(strings.TrimSpace(line))
		if err != nil {
			a.ended = true
			fmt.Fprintln(a.out)
			if answer == "" {
				return ""
			}
		}
		if answer == "" {
			return def
		}
		for _, o := range options {
			if answer == o || answer == o[:1] {
				return o
			}
		}
	}
	return ""
}

// studioSetup asks or follows the flags, and returns what it changed in the repository. The
// definition is already written: a failure here leaves it as it is.
func (o options) studioSetup() ([]string, error) {
	a := &asker{in: bufio.NewReader(o.in), out: o.out, ended: !o.terminal}
	var changed []string
	var failed error

	linked, err := o.agentsLinked()
	switch {
	case err != nil:
		failed = err
	case linked:
	default:
		answer := o.agentsMD
		if answer == "" {
			answer = a.choose("Add a line to "+agentsFile+" that points agents at the issue spec?", []string{"yes", "no"}, "yes")
		}
		switch answer {
		case "yes":
			if err := o.linkAgents(); err != nil {
				failed = err
			} else {
				changed = append(changed, agentsFile)
			}
		case "":
			fmt.Fprintf(o.out, "%s was not changed. To point agents at the issue spec, add this line (init --agents-md=yes does it):\n  %s\n", agentsFile, issueSpecLine)
		}
	}

	scope := o.studio
	if scope == "" {
		if scope = a.choose("Install the kfactory Studio skills, which turn an idea into issues?", []string{"yes", "no"}, "yes"); scope == "yes" {
			scope = a.choose("For everyone in this project, or for your user on this computer only?", []string{"project", "user"}, "project")
		}
	}
	switch scope {
	case "no":
	case "":
		fmt.Fprintln(o.out, "The kfactory Studio skills were not installed (init --studio=project or --studio=user does it). To install them for your user:")
		o.printCommands(claudeCommands("user"))
		o.printCommands(codexCommands)
	default:
		files, err := o.installStudio(scope)
		changed = append(changed, files...)
		failed = errors.Join(failed, err)
	}
	if failed != nil {
		failed = fmt.Errorf("the definition is written, but the setup is not complete: %w", failed)
	}
	return changed, failed
}

func (o options) agentsLinked() (bool, error) {
	b, err := os.ReadFile(filepath.Join(o.root, agentsFile))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return strings.Contains(string(b), definition.IssueSpecPath), err
}

// linkAgents appends the line to AGENTS.md, or creates the file with it.
func (o options) linkAgents() error {
	path := filepath.Join(o.root, agentsFile)
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	text := issueSpecLine + "\n"
	switch {
	case len(old) == 0:
	case strings.HasSuffix(string(old), "\n"):
		text = "\n" + text
	default:
		text = "\n\n" + text
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	_, err = io.WriteString(f, text)
	if err = errors.Join(err, f.Close()); err == nil {
		fmt.Fprintf(o.out, "Added the issue spec line to %s\n", path)
	}
	return err
}

func claudeCommands(scope string) [][]string {
	return [][]string{
		{"claude", "plugin", "marketplace", "add", studioSource, "--scope", scope},
		{"claude", "plugin", "install", studioPlugin, "--scope", scope},
	}
}

var codexCommands = [][]string{
	{"codex", "plugin", "marketplace", "add", studioSource},
	{"codex", "plugin", "add", studioPlugin},
}

func (o options) printCommands(commands [][]string) {
	for _, c := range commands {
		fmt.Fprintf(o.out, "  %s\n", strings.Join(c, " "))
	}
}

// installStudio installs the skills at scope project or user and returns the files it changed in
// the repository.
func (o options) installStudio(scope string) ([]string, error) {
	var changed []string
	var failed error
	if ok, err := o.runInstall("Claude Code", claudeCommands(scope)); err != nil {
		failed = err
	} else if scope == "project" {
		if ok {
			changed = append(changed, ".claude/settings.json")
		}
		fmt.Fprintln(o.out, "Claude Code: once .claude/settings.json is committed, everyone else runs the same two commands once in their own clone:")
		o.printCommands(claudeCommands(scope))
	}
	if scope == "user" {
		_, err := o.runInstall("Codex", codexCommands)
		return changed, errors.Join(failed, err)
	}
	if err := o.copyCodexSkills(); err != nil {
		fmt.Fprintf(o.out, "Codex: the skills were not copied. Copy the folders in %s to %s/ by hand.\n", studioSkills, codexSkills)
		return changed, errors.Join(failed, err)
	}
	fmt.Fprintf(o.out, "Codex: skills written to %s/. Once they are committed, nobody else has to install anything.\n", codexSkills)
	return append(changed, codexSkills+"/"), failed
}

// runInstall runs a tool's own install commands, or prints them when the tool is not here. ok is
// true when they ran.
func (o options) runInstall(tool string, commands [][]string) (ok bool, err error) {
	if _, err := exec.LookPath(commands[0][0]); err != nil {
		fmt.Fprintf(o.out, "%s: %s is not on the path, so nothing was installed. Where it is, run from the repository:\n", tool, commands[0][0])
		o.printCommands(commands)
		return false, nil
	}
	for _, c := range commands {
		if _, err := o.commandFor(installLimit, c[0], c[1:]...); err != nil {
			fmt.Fprintf(o.out, "%s: the skills were not installed. To try again, run from the repository:\n", tool)
			o.printCommands(commands)
			return false, err
		}
	}
	fmt.Fprintf(o.out, "%s: installed %s\n", tool, studioPlugin)
	return true, nil
}

// copyCodexSkills writes the skills to .agents/skills. It replaces no file: one that is there
// with other content is an error, before anything is written.
func (o options) copyCodexSkills() error {
	skills, err := plugins.StudioSkills()
	if err != nil {
		return err
	}
	paths := map[string]string{}
	for rel, text := range skills {
		full := filepath.Join(o.root, filepath.FromSlash(codexSkills), filepath.FromSlash(rel))
		b, err := os.ReadFile(full)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			paths[full] = text
		case err != nil:
			return err
		case string(b) != text:
			return fmt.Errorf("%s/%s already exists with other content", codexSkills, rel)
		}
	}
	for _, full := range slices.Sorted(maps.Keys(paths)) {
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			return err
		}
		f, err := os.OpenFile(full, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, paths[full])
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
	}
	return nil
}
