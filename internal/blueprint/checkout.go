package blueprint

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/paurosello/kfactory/internal/validate"
)

const defaultLabel = "kfactory"

// checkout is what the working copy says about sending a blueprint.
type checkout struct {
	Label    string   // the trigger label
	Known    bool     // root is a checkout of the blueprint's repository, with a definition
	HasSpec  bool     // it has an issue spec
	CIOK     bool     // no problem found with CI on feature branches
	Warnings []string // one line each
}

var remoteRE = regexp.MustCompile(`(?i)[/:@]([a-z0-9-]+/[a-z0-9_.-]+?)(?:\.git)?/?$`)

// remotes are the OWNER/NAME of the checkout's git remotes, lower case.
func remotes(root string) []string {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	raw, err := exec.CommandContext(ctx, "git", "-C", root, "config", "--get-regexp", `^remote\..*\.url$`).Output()
	if err != nil {
		return nil
	}
	var out []string
	for line := range strings.Lines(string(raw)) {
		_, url, _ := strings.Cut(strings.TrimSpace(line), " ")
		if m := remoteRE.FindStringSubmatch(url); m != nil {
			out = append(out, strings.ToLower(m[1]))
		}
	}
	return out
}

// inspect reads the checkout. It never fails: what cannot be read becomes a warning.
func inspect(root string, b *Blueprint) checkout {
	c := checkout{Label: defaultLabel, Warnings: concealed(b)}
	if b.partial() {
		c.Warnings = append(c.Warnings, partialNote)
	}
	warn := func(s string) { c.Warnings = append(c.Warnings, s) }
	mine := false
	for _, r := range remotes(root) {
		mine = mine || r == strings.ToLower(b.Repository)
	}
	if !mine {
		warn("This is not a checkout of " + b.Repository + ", so its definition was not read. The label " + defaultLabel + " is a guess.")
		return c
	}
	d, err := validate.Load(root)
	if err != nil {
		warn("The factory's definition cannot be read, so the label " + defaultLabel + " is a guess: " + err.Error())
		return c
	}
	c.Label, c.Known, c.HasSpec = d.Labels.Trigger, true, d.IssueSpec != ""
	if !c.HasSpec {
		warn("The repository has no issue spec (.kfactory/issue-spec.md), so there are no rules to check against.")
	}
	if b.Feature == nil {
		return c
	}
	if d.Features == nil {
		warn("factory.yaml does not ask for feature branches (the features key). The factory would build the parent as one ordinary issue.")
	} else {
		warn("The operator must allow feature branches too (features.enabled). That cannot be seen from here. Without it, the factory builds the parent as one ordinary issue.")
	}
	ci, err := validate.FeatureBranchWarnings(root, d.Checks.Required)
	if err != nil {
		warn("CI on feature branches could not be checked: " + err.Error())
	}
	c.Warnings = append(c.Warnings, ci...)
	c.CIOK = err == nil && len(ci) == 0
	return c
}
