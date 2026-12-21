package onboard

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/validate"
)

func needsTooling(d *definition.Definition) bool {
	return slices.Contains(d.Stages.Review, "acceptance-tester") && d.Tooling == nil
}

func (o options) onboard() error {
	files := detectProject(o.root)
	fmt.Fprintf(o.out, "Project at %s\n", o.root)
	for _, file := range files {
		fmt.Fprintf(o.out, "  %s (%s)\n", file.path, file.meaning)
	}
	if len(files) == 0 {
		fmt.Fprintln(o.out, "  No known project files detected.")
	}
	jobs, jobErr := projectJobs(o.root)
	switch {
	case jobErr != nil:
		fmt.Fprintf(o.out, "  Cannot detect pull request jobs: %v\n", jobErr)
	case len(jobs) == 0:
		fmt.Fprintln(o.out, "  No unambiguous pull request job names detected.")
	default:
		fmt.Fprintf(o.out, "  Pull request jobs: %s\n", strings.Join(jobs, ", "))
	}

	d, err := validate.Load(o.root)
	missing := errors.Is(err, validate.ErrNoDefinition)
	if err != nil && !missing {
		fmt.Fprintf(o.out, "\nNext steps\n  Fix the definition, then run %s.\n", o.atRoot("kfactory validate --hints"))
		return err
	}
	var steps []string
	if missing {
		var step string
		d, step = o.showProposal(jobs, jobErr)
		steps = append(steps, step)
		if d == nil {
			fmt.Fprintln(o.out, "\nNext steps")
			fmt.Fprintf(o.out, "  - %s\n", step)
			return nil
		}
	} else {
		fmt.Fprintf(o.out, "\nUsing existing %s.\n", factoryPath)
	}
	// d is the repository's definition, or the proposal when there is none.
	fmt.Fprintln(o.out, "\nFactory settings")
	fmt.Fprintf(o.out, "  Required checks: %s\n", strings.Join(d.Checks.Required, ", "))
	fmt.Fprintf(o.out, "  Preview check: %s\n", d.Checks.Preview)
	l := d.Labels
	fmt.Fprintf(o.out, "  Labels: %s\n", strings.Join([]string{l.Trigger, l.Ready, l.NeedsInfo, l.NeedsHuman, l.Preview}, ", "))

	fmt.Fprintln(o.out, "\nReadiness")
	checkout := o.localFindings(d)
	if needsTooling(d) {
		checkout = append(checkout, finding{"warning", "The acceptance tester is enabled. Confirm the installation provides the tools and dependencies to run your tests offline, or configure a tooling image."})
	}
	o.showFindings("Checkout", checkout)
	steps = append(steps, fmt.Sprintf("Review required check names, mandatory review rules and preview paths, then run %s.", o.atRoot("kfactory validate --hints")))

	cluster := o
	var labelErr error
	if o.local {
		fmt.Fprintln(o.out, "  GitHub skipped (--local).")
		steps = append(steps, fmt.Sprintf("Run %s when GitHub is available.", o.atRoot("kfactory onboard"+o.repoFlag())))
	} else {
		var githubSteps []string
		cluster.repo, githubSteps, labelErr = o.onboardGitHub(d)
		steps = append(steps, githubSteps...)
		if labelErr != nil {
			steps = append(steps, "Check gh authentication and repository access, then rerun with --repo OWNER/REPO.")
		}
	}
	if o.cluster {
		o.showFindings("Kubernetes", cluster.clusterFindings())
	} else {
		fmt.Fprintln(o.out, "  Kubernetes skipped. Use --cluster to inspect an installation.")
	}
	steps = append(steps, "Confirm GitHub App access and register the repository in github.repositories. See kfactory llm tasks onboard")
	fmt.Fprintln(o.out, "\nNext steps")
	for _, step := range steps {
		fmt.Fprintf(o.out, "  - %s\n", step)
	}
	if o.apply {
		return labelErr
	}
	return nil
}

// showProposal prints what kfactory init would write into a repository without a definition and
// returns it with the next step; nil when there is no proposal.
func (o options) showProposal(jobs []string, jobErr error) (*definition.Definition, string) {
	fmt.Fprintf(o.out, "\nNo %s: the repository has no definition yet.\n", factoryPath)
	if jobErr != nil {
		return nil, fmt.Sprintf("Fix the workflow diagnostics, then rerun onboard and create the definition with %s.", o.atRoot("kfactory init"))
	}
	if warning := proposalWarning(jobs); warning != "" {
		fmt.Fprintln(o.out, warning)
	}
	files, d, err := proposal(jobs)
	if err != nil {
		fmt.Fprintf(o.out, "Could not propose %s: %v\n", factoryPath, err)
		return nil, "Create the .kfactory/ files by hand; see kfactory llm tasks onboard."
	}
	fmt.Fprintf(o.out, "\nProposed %s\n%s", factoryPath, files[factoryPath])
	var others []string
	for _, rel := range slices.Sorted(maps.Keys(files)) {
		if rel != factoryPath {
			others = append(others, rel)
		}
	}
	fmt.Fprintf(o.out, "kfactory init also writes %s.\n", strings.Join(others, ", "))
	if _, err := os.Lstat(filepath.Join(o.root, definition.Path)); os.IsNotExist(err) {
		return d, fmt.Sprintf("If this configuration fits, write it with %s. The repository then owns the files: edit them to fit it.", o.atRoot("kfactory init"))
	}
	return d, "Review the existing .kfactory directory and write a factory.yaml there; kfactory init writes only into a new .kfactory directory."
}

func (o options) onboardGitHub(d *definition.Definition) (string, []string, error) {
	repo, err := o.resolveRepo()
	if err != nil {
		o.showFindings("GitHub", []finding{{"error", err.Error()}})
		return "", nil, err
	}
	missing, labelErr := o.labels(d)
	if o.apply && labelErr == nil {
		labelErr = o.createLabels(missing)
		if labelErr == nil {
			missing = nil
		}
	}
	o.showFindings("GitHub "+repo, o.githubFindings(d, missing, labelErr))
	var steps []string
	if len(missing) > 0 {
		steps = append(steps, fmt.Sprintf("Create missing GitHub labels with %s.", o.atRoot("kfactory onboard --apply"+o.repoFlag())))
	}
	return repo, steps, labelErr
}

func validRepo(name string) bool {
	repos, err := definition.ParseRepos(name)
	return err == nil && len(repos) == 1 && repos[0] == name
}

func (o options) resolveRepo() (string, error) {
	if o.repo != "" {
		return o.repo, nil
	}
	data, err := o.command("gh", "repo", "view", "--json", "nameWithOwner", "--jq", ".nameWithOwner")
	if err != nil {
		return "", fmt.Errorf("cannot determine the GitHub repository: %w", err)
	}
	name := strings.TrimSpace(string(data))
	if !validRepo(name) {
		return "", fmt.Errorf("cannot determine the GitHub repository; supply --repo OWNER/REPO")
	}
	return name, nil
}

func (o options) createLabels(missing []string) error {
	for _, name := range missing {
		if _, err := o.command("gh", "label", "create", "--", name); err != nil {
			return err
		}
		fmt.Fprintf(o.out, "  Created label %q\n", name)
	}
	return nil
}

func (o options) showFindings(group string, rows []finding) {
	fmt.Fprintf(o.out, "  %s\n", group)
	if len(rows) == 0 {
		fmt.Fprintln(o.out, "    ok: No issues found")
	}
	for _, row := range rows {
		fmt.Fprintf(o.out, "    %s: %s\n", row.Level, row.Message)
	}
}

func (o options) repoFlag() string {
	if o.repo == "" {
		return ""
	}
	return " --repo " + o.repo
}

func (o options) atRoot(command string) string {
	if o.root == "." {
		return command
	}
	root := o.root
	if strings.HasPrefix(root, "-") {
		root = "./" + root
	}
	return command + " '" + strings.ReplaceAll(root, "'", "'\\''") + "'"
}
