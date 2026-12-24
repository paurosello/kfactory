package controller

import (
	"fmt"
	"net/url"
	"slices"
)

// Whose comment answers the gate. On a public repository anyone can comment, and an answer starts a
// gate turn and can end up in the acceptance criteria.

// answers leaves out the comments of people whose answer to the gate does not count (mayAnswer). It looks
// from the newest back to the first one that decides: an answer that counts, or the gate's own questions or
// criteria. Older comments change nothing, so no access is looked up for them.
func (c *Controller) answers(issue ghIssue, comments []ghComment) ([]ghComment, error) {
	kept, gate := slices.Clone(comments), c.gateLogins()
	for i := len(comments) - 1; i >= 0; i-- {
		cm := comments[i]
		if isApp(cm.User) {
			if isGateDecision(cm, gate) {
				break
			}
			continue
		}
		ok, err := c.mayAnswer(issue, cm)
		if err != nil {
			return nil, err
		}
		if ok {
			break
		}
		kept = slices.Delete(kept, i, i+1)
	}
	return kept, nil
}

// mayAnswer says whether a person's comment counts as an answer: by the author of the issue (who can edit
// the issue, which answers too), or by someone with at least the triage role, which is what applying the trigger
// label takes. On a private repository everyone who can comment was given access. The association that comes with
// the comment settles most cases without a request; it does not show an organization
// member who keeps the membership private, so the others are looked up.
func (c *Controller) mayAnswer(issue ghIssue, cm ghComment) (bool, error) {
	if cm.User == nil || cm.User.Login == "" {
		return false, nil // a deleted account
	}
	if issue.User != nil && issue.User.Login == cm.User.Login {
		return true, nil
	}
	switch cm.Association {
	case "OWNER", "MEMBER", "COLLABORATOR":
		return true, nil
	}
	var repo struct {
		Private bool `json:"private"`
	}
	if err := c.cachedInto("/repos/"+c.cfg.Repo, &repo); err != nil {
		return false, err
	}
	if repo.Private {
		return true, nil
	}
	var access struct {
		Permission string `json:"permission"`
		Role       string `json:"role_name"`
	}
	err := c.cachedInto(fmt.Sprintf("/repos/%s/collaborators/%s/permission", c.cfg.Repo, url.PathEscape(cm.User.Login)), &access)
	if err != nil && !isNotFound(err) {
		return false, err
	}
	return access.Permission == "admin" || access.Permission == "write" || access.Role == "triage", nil
}
