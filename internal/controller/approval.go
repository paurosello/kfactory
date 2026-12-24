package controller

import (
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"

	"github.com/paurosello/kfactory/internal/definition"
)

// Who starts the factory (contract section 7, startApproval). The label alone does not say who applied it:
// anyone with the triage role can, and an issue template can put it on a stranger's new issue. With startApproval:
// codeowners only the label of a code owner counts, and only for the text the issue had then.

// approvals is the controller's memory for startApproval.
type approvals struct {
	owners     []string // the users CODEOWNERS names, in lower case
	ownersHead string   // the default branch head they were read at
	editsMu    sync.Mutex
	edits      map[int]lastEdit // issue -> the last edit of its body
}

type lastEdit struct {
	key string // what the issue looked like when this was read
	at  float64
	by  string
}

// readOwners reads CODEOWNERS when the default branch moved. It runs once per pass, before the issues.
func (c *Controller) readOwners(d *Def) error {
	if d.StartApproval != definition.StartByCodeOwners || c.definitionHead != "" && c.ownersHead == c.definitionHead {
		return nil
	}
	if c.definitionHead == "" {
		return fmt.Errorf("the default branch was not read yet, so its code owners are unknown")
	}
	read := c.readerAt(c.definitionHead)
	for _, p := range definition.CodeOwnersPaths {
		text, found, err := read(p)
		if err != nil && !invalid(err) {
			return err
		}
		if err != nil || found {
			c.owners, _ = definition.CodeOwners(text) // none when it is not text
			c.ownersHead = c.definitionHead
			return nil
		}
	}
	c.owners, c.ownersHead = nil, c.definitionHead
	return nil
}

// isOwner says whether a user is a code owner. As on GitHub, one without write access is none.
func (c *Controller) isOwner(u *ghUser) (bool, error) {
	if u == nil || isApp(u) || !slices.Contains(c.owners, strings.ToLower(u.Login)) {
		return false, nil
	}
	var access struct {
		Permission string `json:"permission"`
	}
	err := c.cachedInto(fmt.Sprintf("/repos/%s/collaborators/%s/permission", c.cfg.Repo, url.PathEscape(u.Login)), &access)
	if err != nil && !isNotFound(err) {
		return false, err
	}
	return access.Permission == "admin" || access.Permission == "write", nil
}

// unapproved says why the factory may not work on an issue under startApproval, "" when it may. The newest
// trigger label must be a code owner's, and nobody else may have written or changed the issue's text
// since. The label of a sub-issue is its parent's.
func (c *Controller) unapproved(issue ghIssue, sub *SubView, d *Def) (string, error) {
	if d.StartApproval != definition.StartByCodeOwners || issue.State == "closed" {
		return "", nil
	}
	if len(c.owners) == 0 {
		return "startApproval is codeowners, but no CODEOWNERS file on the default branch names a user", nil
	}
	labelled, trigger := issue.Number, d.Labels.Trigger
	if sub != nil {
		labelled = sub.Parent
	}
	events, err := c.issueEvents(labelled)
	if err != nil {
		return "", err
	}
	approved := -1.0
	for _, e := range slices.Backward(events) {
		if e.Event == "labeled" && e.Label != nil && e.Label.Name == trigger {
			ok, err := c.isOwner(e.Actor)
			if err != nil {
				return "", err
			}
			if ok {
				approved = parseISO(e.CreatedAt)
			}
			break
		}
	}
	again := fmt.Sprintf("a code owner removes the %s label from #%d and applies it again to approve", trigger, labelled)
	if approved < 0 {
		return "the label is not from a code owner: " + again, nil
	}

	// A code owner may change the text at any time.
	changed := func(by *ghUser) (string, error) {
		ok, err := c.isOwner(by)
		if ok || err != nil {
			return "", err
		}
		return fmt.Sprintf("the text of #%d changed after the approval: %s", issue.Number, again), nil
	}
	if parseISO(issue.CreatedAt) > approved { // a sub-issue that came later
		if why, err := changed(issue.User); why != "" || err != nil {
			return why, err
		}
	}
	if labelled != issue.Number {
		if events, err = c.issueEvents(issue.Number); err != nil {
			return "", err
		}
	}
	for _, e := range events {
		if e.Event == "renamed" && parseISO(e.CreatedAt) >= approved {
			if why, err := changed(e.Actor); why != "" || err != nil {
				return why, err
			}
		}
	}
	edit, err := c.lastBodyEdit(issue)
	if err != nil || edit.at < approved {
		return "", err
	}
	return changed(&ghUser{Login: edit.by})
}

func (c *Controller) issueEvents(n int) ([]ghEvent, error) {
	return listInto[ghEvent](c, fmt.Sprintf("/repos/%s/issues/%d/events", c.cfg.Repo, n))
}

// lastBodyEdit is when and by whom the issue's body was last edited, at -1 for never. Only GraphQL tells,
// so it is asked again only when the issue changed.
func (c *Controller) lastBodyEdit(issue ghIssue) (lastEdit, error) {
	key := issue.UpdatedAt + " " + issueHash(issue.Title, issue.Body)
	c.editsMu.Lock()
	kept, ok := c.edits[issue.Number]
	c.editsMu.Unlock()
	if ok && kept.key == key {
		return kept, nil
	}
	owner, name, _ := strings.Cut(c.cfg.Repo, "/")
	data, err := c.graphql("query($owner: String!, $name: String!, $number: Int!) { repository(owner: $owner, name: $name) "+
		"{ issue(number: $number) { lastEditedAt editor { login } } } }",
		map[string]any{"owner": owner, "name": name, "number": issue.Number})
	if err != nil {
		return lastEdit{}, err
	}
	repo, _ := data["repository"].(map[string]any)
	answer, ok := repo["issue"].(map[string]any)
	if !ok {
		return lastEdit{}, fmt.Errorf("GitHub GraphQL did not return issue #%d", issue.Number)
	}
	edit := lastEdit{key: key, at: -1}
	if at, ok := answer["lastEditedAt"].(string); ok {
		if edit.at = parseISO(at); edit.at == 0 {
			return lastEdit{}, fmt.Errorf("GitHub GraphQL: issue #%d was last edited at %q", issue.Number, at)
		}
		editor, _ := answer["editor"].(map[string]any)
		edit.by, _ = editor["login"].(string)
	}
	c.editsMu.Lock()
	defer c.editsMu.Unlock()
	if c.edits == nil {
		c.edits = map[int]lastEdit{}
	}
	c.edits[issue.Number] = edit
	return edit, nil
}
