package server

import (
	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/policy"
)

// factoryDef is what the server uses of the published definition: the labels the gate sets, the
// review stage, the route policy and its protected paths (which always hold .kfactory/**: loading
// the definition adds it).
type factoryDef struct {
	SourceKind, SourceSHA string // SourceSHA "" for none
	NeedsInfo, Ready      string
	Review                []string
	Security              map[string]bool
	ProtectedPaths        []string
	Policy                *policy.Policy
	IssueSpec             string // "" when the repository has none
}

// loadDefinition parses and validates one repository's definition from the ConfigMap (definition.Loads).
func loadDefinition(text string) (*factoryDef, error) {
	d, err := definition.Loads(text)
	if err != nil {
		return nil, err
	}
	p := d.Policy
	security := map[string]bool{}
	for _, name := range d.Stages.Review {
		security[name] = d.Roles[name].Security
	}
	return &factoryDef{
		SourceKind:     d.Source.Kind,
		Security:       security,
		SourceSHA:      d.Source.Sha,
		NeedsInfo:      d.Labels.NeedsInfo,
		Ready:          d.Labels.Ready,
		Review:         append([]string{}, d.Stages.Review...),
		ProtectedPaths: append([]string{}, p.ProtectedPaths...),
		Policy:         &p,
		IssueSpec:      d.IssueSpec,
	}, nil
}
