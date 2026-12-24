package controller

import "encoding/json"

// Def is the definition in force, as the controller reads it: the JSON shape of contract section
// 13 (definition.dumps), decoded from the rule package's own value. The controller keeps the
// rule package's value next to it for what only that package does (dumping it for the ConfigMap,
// classifying a diff with its policy).
type Def struct {
	Version int       `json:"version"`
	Source  DefSource `json:"source"`
	Labels  struct {
		Trigger    string `json:"trigger"`
		NeedsInfo  string `json:"needsInfo"`
		Ready      string `json:"ready"`
		NeedsHuman string `json:"needsHuman"`
	} `json:"labels"`
	Checks struct {
		Required []string `json:"required"`
	} `json:"checks"`
	Limits struct {
		Rounds               int `json:"rounds"`
		ChecksTimeoutSeconds int `json:"checksTimeoutSeconds"`
		ReplyWaitSeconds     int `json:"replyWaitSeconds"`
	} `json:"limits"`
	Stages struct {
		Gate   *string  `json:"gate"`
		Author string   `json:"author"`
		Route  *string  `json:"route"`
		Review []string `json:"review"`
	} `json:"stages"`
	Roles  map[string]DefRole `json:"roles"`
	Policy json.RawMessage    `json:"policy"`
	// Tooling is the project's tooling images by runtime (claude, codex, kagent), nil without any.
	Tooling *DefTooling `json:"tooling,omitempty"`
	// IssueSpec is the repository's issue spec, "" without one.
	IssueSpec string `json:"issueSpec,omitempty"`
	// Features asks for feature branches, nil without the key.
	Features *struct {
		Parallel int `json:"parallel"`
	} `json:"features,omitempty"`
	// StartApproval is "codeowners" when only a code owner's trigger label counts.
	StartApproval string `json:"startApproval,omitempty"`

	rules rulesDef // the rule package's value
}

// DefTooling is the definition's tooling: an image for each runtime that has one.
type DefTooling struct {
	Images map[string]string `json:"images"`
}

// DefSource says where a definition came from.
type DefSource struct {
	Kind string  `json:"kind"`
	SHA  *string `json:"sha"`
}

// DefRole is one role file.
type DefRole struct {
	Kind        string `json:"kind"`
	Description string `json:"description"`
	Model       string `json:"model"`
	Security    bool   `json:"security"`
	Prompt      string `json:"prompt"`
}

// stage gives a stage's role name by kind ("gate" or "author"), "" when the stage is left out.
func (d *Def) stage(kind string) string {
	switch kind {
	case "gate":
		return deref(d.Stages.Gate)
	case "author":
		return d.Stages.Author
	case "router":
		return deref(d.Stages.Route)
	}
	return ""
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// securityReviewers names the review stage's roles with security: true, in stage order.
func (d *Def) securityReviewers() []string {
	out := []string{}
	for _, r := range d.Stages.Review {
		if d.Roles[r].Security {
			out = append(out, r)
		}
	}
	return out
}

// roleIsCurrent says whether the definition still has this role with this kind.
func (d *Def) roleIsCurrent(role, kind string) bool {
	spec, ok := d.Roles[role]
	return ok && spec.Kind == kind
}

// sourceSHA is the source's sha, "" for none.
func (d *Def) sourceSHA() string { return deref(d.Source.SHA) }
