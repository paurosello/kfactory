// Package runs defines the observational API shared by the controller and read-only clients.
package runs

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var Resource = schema.GroupVersionResource{Group: "kfactory.dev", Version: "v1alpha1", Resource: "kfactoryruns"}

type Run struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata"`
	Spec              Spec   `json:"spec"`
	Status            Status `json:"status"`
}
type Spec struct {
	Repository string `json:"repository"`
	Issue      int    `json:"issue"`
}
type Status struct {
	Phase            string            `json:"phase"`
	Stage            string            `json:"stage,omitempty"`
	Reason           string            `json:"reason,omitempty"`
	Deadline         string            `json:"deadline,omitempty"`
	Title            string            `json:"title,omitempty"`
	Parent           int               `json:"parent,omitempty"`   // a sub-issue's parent issue
	WaitsFor         []int             `json:"waitsFor,omitempty"` // issues that must be done before this one starts
	PullRequest      int               `json:"pullRequest,omitempty"`
	Round            int               `json:"round,omitempty"`
	Head             string            `json:"head,omitempty"`
	MergeSHA         string            `json:"mergeSHA,omitempty"`
	DefinitionSHA    string            `json:"definitionSHA,omitempty"`
	Classification   string            `json:"classification,omitempty"`
	Checks           *Checks           `json:"checks,omitempty"`
	Reviews          map[string]string `json:"reviews,omitempty"`
	Decision         *Decision         `json:"decision,omitempty"`
	StartedAt        string            `json:"startedAt,omitempty"`
	LastTransitionAt string            `json:"lastTransitionAt,omitempty"`
	FirstHandoffAt   string            `json:"firstHandoffAt,omitempty"`
	CompletedAt      string            `json:"completedAt,omitempty"`
}
type Checks struct {
	Passed  int `json:"passed"`
	Failed  int `json:"failed"`
	Pending int `json:"pending"`
	Skipped int `json:"skipped,omitempty"`
}
type Decision struct {
	Route string `json:"route"`
	Ready bool   `json:"ready"`
}
