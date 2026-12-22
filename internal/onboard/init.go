package onboard

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/validate"
)

const factoryPath = definition.Path + "/factory.yaml"

type projectFile struct {
	path, meaning string
}

func detectProject(root string) []projectFile {
	var files []projectFile
	for _, file := range []projectFile{
		{"go.mod", "Go (go test ./...)"},
		{"package.json", "Node.js"},
		{"pyproject.toml", "Python"},
		{"requirements.txt", "Python dependencies"},
		{"Cargo.toml", "Rust (cargo test)"},
		{"AGENTS.md", "agent instructions"},
		{"CODEOWNERS", "owners"},
		{".github/CODEOWNERS", "owners"},
		{"docs/CODEOWNERS", "owners"},
		{"deploy", "deployment files"},
		{"chart", "Helm charts"},
		{"Dockerfile", "container build"},
	} {
		if _, err := os.Stat(filepath.Join(root, file.path)); err == nil {
			files = append(files, file)
		}
	}
	return files
}

func proposalWarning(jobs []string) string {
	switch {
	case len(jobs) > definition.MaxRequiredChecks:
		return fmt.Sprintf("Warning: detected %d PR jobs, exceeding the limit of %d required checks. Keeping the starter's checks.required. Set it to confirmed unconditional PR checks before enabling the factory.", len(jobs), definition.MaxRequiredChecks)
	case len(jobs) == 0:
		return "No unambiguous PR job names detected. Keeping the starter's checks.required. Set it to your pull request checks before enabling the factory."
	}
	return ""
}

// requiredLine is the checks.required line of the starter factory.yaml.
var requiredLine = regexp.MustCompile(`(?m)^  required: .*$`)

// proposal is the starter that init writes: every file of definition.StarterFiles, with
// checks.required in factory.yaml replaced by the detected PR job names when they are
// unambiguous. Only that line changes, so the comments of the starter stay. The files are
// loaded before they are returned, so init never writes a definition that does not load.
func proposal(jobs []string) (map[string]string, *definition.Definition, error) {
	files, err := definition.StarterFiles()
	if err != nil {
		return nil, nil, err
	}
	if proposalWarning(jobs) == "" {
		text := files[factoryPath]
		if n := len(requiredLine.FindAllStringIndex(text, -1)); n != 1 {
			return nil, nil, fmt.Errorf("the starter %s has %d checks.required lines, want 1", factoryPath, n)
		}
		names, _ := json.Marshal(jobs)
		files[factoryPath] = requiredLine.ReplaceAllLiteralString(text, "  required: "+string(names))
	}
	d, err := definition.Load(func(p string) (string, bool, error) {
		text, ok := files[p]
		return text, ok, nil
	})
	if err == nil && d == nil {
		err = errors.New("the starter has no " + factoryPath)
	}
	if err != nil {
		return nil, nil, err
	}
	return files, d, nil
}

func projectJobs(root string) ([]string, error) {
	r, err := validate.InspectCI(root)
	return r.Candidates(), err
}

func (o options) init() error {
	jobs, err := projectJobs(o.root)
	if err != nil {
		return err
	}
	files, d, err := proposal(jobs)
	if err != nil {
		return err
	}
	if warning := proposalWarning(jobs); warning != "" {
		fmt.Fprintln(o.out, warning)
	}
	for _, file := range detectProject(o.root) {
		fmt.Fprintf(o.out, "%s: %s\n", file.path, file.meaning)
	}

	dir := filepath.Join(o.root, definition.Path)
	if err := os.Mkdir(dir, 0755); err != nil {
		return fmt.Errorf("init needs a new %s directory: %w", definition.Path, err)
	}
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		full := filepath.Join(o.root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			return err
		}
		f, err := os.OpenFile(full, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, files[rel])
		if err = errors.Join(err, f.Close()); err != nil {
			return err
		}
		fmt.Fprintf(o.out, "Created %s\n", full)
	}
	fmt.Fprintf(o.out, "Required checks: %s\n", strings.Join(d.Checks.Required, ", "))
	fmt.Fprintf(o.out, "The repository now owns these files and kfactory never changes them. Edit them to fit it: "+
		"what an issue must contain in %s, the author's instructions in %s/roles/author.yaml, the required checks in %s and the route policy in %s/policy.yaml.\n",
		definition.IssueSpecPath, definition.Path, factoryPath, definition.Path)
	paths := definition.Path + "/"
	if o.agentsMD == "yes" {
		if err := o.linkAgents(); err != nil {
			return fmt.Errorf("definition written, but could not update AGENTS.md: %w", err)
		}
		paths += " AGENTS.md"
	}
	fmt.Fprintf(o.out, "Next: run %s and commit %s.\n", o.atRoot("kfactory validate --hints"), paths)
	return nil
}

const agentsFile = "AGENTS.md"
const issueSpecLine = "Before you open an issue, read [" + definition.IssueSpecPath + "](" + definition.IssueSpecPath +
	"): it says what an issue must and must not contain."

// linkAgents appends the line to AGENTS.md, or creates the file with it.
func (o options) linkAgents() error {
	path := filepath.Join(o.root, agentsFile)
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if strings.Contains(string(old), definition.IssueSpecPath) {
		return nil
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
