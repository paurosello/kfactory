package controller

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// Commit statuses belong to a SHA, so bind the in-progress operation to
// its pull request as well. Unmarked decisions are final.
const (
	mergeDelivery   = "merge"
	reviewDelivery  = "review"
	handoffDelivery = "handoff"
)

func deliveryPrefix(pr int, kind string) string {
	return fmt.Sprintf("[%s #%d] ", kind, pr)
}

func pendingDelivery(pr int, description string) (string, string, bool) {
	for _, kind := range []string{mergeDelivery, reviewDelivery, handoffDelivery} {
		if desc, ok := strings.CutPrefix(description, deliveryPrefix(pr, kind)); ok {
			return kind, desc, true
		}
	}
	return "", "", false
}

func (c *Controller) deliverReview(v View, kind, state, desc string) error {
	labels := v.Definition.Labels
	if kind == handoffDelivery && !slices.Contains(v.Issue.Labels, labels.NeedsHuman) {
		if err := c.addLabels(v.Issue.Number, []string{labels.NeedsHuman}); err != nil {
			return err
		}
	}
	labelled := v.Issue.Number
	if v.Sub != nil { // only the parent carries the label
		labelled = v.Sub.Parent
	}
	login, err := c.labeler(labelled, labels.Trigger)
	if err != nil {
		return err
	}
	if login == "" {
		c.logf(fmt.Sprintf("%s#%d: no person applied the %s label; no review requested", c.cfg.Repo, v.Issue.Number, labels.Trigger))
	} else if err := c.ensureReviewRequest(v.PR, login); errors.Is(err, errInvalidReviewer) {
		// The labeler may not be a collaborator. Leave a visible result and
		// avoid resubmitting an invalid request on every poll.
		desc = err.Error() + ": " + desc
	} else if err != nil {
		return err
	}
	return c.setDecision(v.PR.Head, state, desc)
}

var errInvalidReviewer = errors.New("review request rejected (422)")

// After a lost response the request may still be outstanding, or the person
// may have reviewed this head already. Neither needs a second notification.
func (c *Controller) ensureReviewRequest(pr *PRView, login string) error {
	for _, requested := range pr.RequestedReviewers {
		if strings.EqualFold(requested, login) {
			return nil
		}
	}
	path := fmt.Sprintf("/repos/%s/pulls/%d", c.cfg.Repo, pr.Number)
	reviews, err := listInto[ghReview](c, path+"/reviews")
	if err != nil {
		return err
	}
	for _, review := range reviews {
		if review.CommitID == pr.Head && review.User != nil && strings.EqualFold(review.User.Login, login) {
			return nil
		}
	}
	status, answer, err := c.ghCall("POST", path+"/requested_reviewers", map[string]any{"reviewers": []string{login}}, "")
	if err != nil {
		return err
	}
	if status == 422 {
		return errInvalidReviewer
	}
	if status >= 300 {
		return fmt.Errorf("requesting a review from %s failed: %d %s", login, status, str(answer["message"]))
	}
	c.logf(fmt.Sprintf("%s#%d: review requested from %s", c.cfg.Repo, pr.Number, login))
	return nil
}
