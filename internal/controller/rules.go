package controller

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/merge"
	"github.com/paurosello/kfactory/internal/policy"
)

// The controller works on its own Def, decoded from the definition's JSON (definition.Dumps), so it depends on the
// contract's JSON shape rather than on the Go field names of the definition package.

type rulesDef = *definition.Definition

func validRoleName(name string) bool { return definition.ValidRoleName(name) }

// fromRules is the controller's Def of a definition package value.
func fromRules(rd *definition.Definition) (*Def, error) {
	var d Def
	if err := json.Unmarshal([]byte(definition.Dumps(rd)), &d); err != nil {
		return nil, fmt.Errorf("the definition's JSON: %v", err)
	}
	d.rules = rd
	return &d, nil
}

// asInvalid turns the rule packages' validation errors into errInvalid; other errors (a reader's
// GitHub error) pass unchanged.
func asInvalid(err error) error {
	var de *definition.Error
	var pe *policy.Error
	if errors.As(err, &de) || errors.As(err, &pe) {
		return &errInvalid{err.Error()}
	}
	return err
}

// loadRepoDefinition is definition.load over a reader: nil when the repository has no
// .kfactory/factory.yaml.
func loadRepoDefinition(read func(string) (string, bool, error)) (*Def, error) {
	rd, err := definition.Load(read)
	if err != nil {
		return nil, asInvalid(err)
	}
	if rd == nil {
		return nil, nil
	}
	return fromRules(rd)
}

// dumpDefinition is definition.dumps of the Def as it is now (its source sha included). It goes
// through definition.Loads, so what is written is validated again.
func dumpDefinition(d *Def) (string, error) {
	raw, err := json.Marshal(d)
	if err != nil {
		return "", err
	}
	rd, err := definition.Loads(string(raw))
	if err != nil {
		return "", asInvalid(err)
	}
	return definition.Dumps(rd), nil
}

// loadsDefinition is definition.loads: the ConfigMap's text, validated.
func loadsDefinition(text string) (*Def, error) {
	rd, err := definition.Loads(text)
	if err != nil {
		return nil, asInvalid(err)
	}
	return fromRules(rd)
}

var fileStatus = map[string]string{"added": "added", "copied": "added", "removed": "removed", "renamed": "renamed",
	"modified": "modified", "changed": "modified", "unchanged": "modified"}

// policyFiles maps GitHub's pull request files to what policy.classify takes (the server maps
// them the same way for set_route).
func policyFiles(files []ghFile) []policy.File {
	out := make([]policy.File, 0, len(files))
	for _, f := range files {
		status, ok := fileStatus[f.Status]
		if !ok {
			status = "modified"
		}
		item := policy.File{Path: f.Filename, Status: status, Additions: f.Additions, Deletions: f.Deletions, Patch: f.Patch}
		if status == "renamed" && f.PreviousFilename != "" {
			item.PreviousPath = f.PreviousFilename
		}
		out = append(out, item)
	}
	return out
}

// maxPRFiles is how many files of a pull request GitHub lists at most.
const maxPRFiles = 3000

// personOnly is why a person merges a pull request with these files whatever its class, or "": the
// factory never merges a change to its own definition, nor one GitHub does not show it in full.
func personOnly(files []ghFile) string {
	list := policyFiles(files)
	for _, f := range list {
		for _, p := range []string{f.Path, f.PreviousPath} {
			if policy.MatchPath(policy.AlwaysProtected, p) {
				return fmt.Sprintf("a person merges changes to the factory's definition (%s)", p)
			}
		}
	}
	if len(files) >= maxPRFiles {
		return fmt.Sprintf("GitHub lists at most %d files: a person checks the rest", maxPRFiles)
	}
	if _, complete := policy.Patches(list); !complete {
		return "the patches are incomplete (missing, binary, cut short or too large): a person reviews the change"
	}
	return ""
}

// classify is policy.classify with the definition's policy, raised when the patches are incomplete.
func classify(d *Def, files []ghFile) (policy.Classification, error) {
	if d.rules == nil {
		return policy.Classification{}, errors.New("the definition has no policy loaded")
	}
	list := policyFiles(files)
	c, err := policy.Classify(&d.rules.Policy, list)
	if err != nil {
		return c, err
	}
	if _, complete := policy.Patches(list); !complete {
		c = c.Incomplete()
	}
	return c, nil
}

// executeMerge is merge.execute: approve and merge at head with the merger token, squash.
func executeMerge(call func(method, path string, body any) (int, map[string]any, error), repo string, number int, head string, commit merge.Commit) (merge.Result, error) {
	return merge.Execute(merge.GitHub(call), repo, number, head, commit)
}
