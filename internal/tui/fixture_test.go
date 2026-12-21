package tui

// Made-up cluster contents for the unit tests, which must not depend on a cluster. The shapes follow what the controller writes.

import (
	"fmt"
	"strconv"

	"github.com/paurosello/kfactory/internal/definition"
)

// fixtureNow is the time the fixture's ages are measured from.
const fixtureNow = "2026-12-14T17:30:00Z"

// fixtureContexts are the made-up kubeconfig contexts.
var fixtureContexts = []string{"kind-demo", "staging"}

type obj = map[string]any

func fixtureAgent(ns, name, role, kind string, issue int, pr int, head, phase string, ready bool, created string) obj {
	server := "kfactory-review"
	if kind == "author" || kind == "gate" {
		server = "kfactory-author"
	}
	model := "kfactory-model"
	if role == "security" {
		model = "kfactory-security-model"
	}
	status, message := "False", "ActorTemplate golden snapshot was removed"
	if ready {
		status, message = "True", "ActorTemplate golden snapshot is ready"
	}
	labels := obj{
		"app.kubernetes.io/name":  "kfactory",
		"kfactory.dev/role":       role,
		"kfactory.dev/kind":       kind,
		"kfactory.dev/repo-key":   "b76c5071689c",
		"kfactory.dev/issue":      strconv.Itoa(issue),
		"kfactory.dev/session-id": "01a2758c-cf70-7f28-9f0f-25904948d223",
	}
	annotations := obj{
		"kfactory.dev/issue-ref":   fmt.Sprintf("acme/shop#%d", issue),
		"kfactory.dev/branch":      fmt.Sprintf("kfactory/issue-%d", issue),
		"kfactory.dev/phase":       phase,
		"kfactory.dev/phase-since": created,
		"kfactory.dev/attempt":     "1",
		"kfactory.dev/definition":  "9bf96673f18f0ea1727f1b93b078afe5bc6e19ab",
		"kfactory.dev/task-id":     "01a2758d-31f4-766d-bc13-7bbcf048783b",
	}
	if pr > 0 {
		labels["kfactory.dev/pr-number"] = strconv.Itoa(pr)
		annotations["kfactory.dev/pull-request"] = fmt.Sprintf("acme/shop#%d", pr)
	}
	if head != "" {
		labels["kfactory.dev/head"] = head
	}
	if kind == "author" {
		annotations["kfactory.dev/round"] = "1"
	}
	return obj{
		"metadata": obj{
			"namespace":         ns,
			"name":              name,
			"creationTimestamp": created,
			"labels":            labels,
			"annotations":       annotations,
		},
		"spec": obj{"template": obj{"inline": obj{
			"modelConfig": obj{"name": model},
			"tools":       []any{obj{"mcp": obj{"server": obj{"kind": "RemoteMCPServer", "name": server}}}},
		}}},
		"status": obj{"conditions": []any{
			obj{"type": "Accepted", "status": "True", "message": "Agent explicitly selects its template and harness"},
			obj{"type": "Ready", "status": status, "message": message},
		}},
	}
}

func fixtureAgents() []obj {
	head := "db54524654a56fe60a9bf90e039cd48118258052"
	failed := fixtureAgent("kfactory", "author-shop-6", "author", "author", 6, 7, "", "Failed", false, "2026-12-14T15:42:00Z")
	ann := failed["metadata"].(obj)["annotations"].(obj)
	ann["kfactory.dev/last-error"] = "turn timed out after 1800 seconds"
	ann["kfactory.dev/attempt"] = "3"
	// As an acceptance tester looks in its first seconds: only the repository key, no annotations yet.
	bare := obj{
		"metadata": obj{
			"namespace":         "kfactory",
			"name":              "acceptance-tester-shop-16-8526fea",
			"creationTimestamp": "2026-12-14T17:29:46Z",
			"labels": obj{
				"app.kubernetes.io/name": "kfactory",
				"kfactory.dev/role":      "acceptance-tester",
				"kfactory.dev/kind":      "reviewer",
				"kfactory.dev/repo-key":  "b76c5071689c",
				"kfactory.dev/issue":     "15",
				"kfactory.dev/pr-number": "16",
				"kfactory.dev/head":      "8526fea6b6ab645535edacc6e54bc30d7a09dd4d",
			},
		},
	}
	return []obj{
		fixtureAgent("kfactory", "author-shop-14", "author", "author", 14, 17, "", "Idle", true, "2026-12-14T17:15:00Z"),
		fixtureAgent("kfactory", "spec-gate-shop-14", "spec-gate", "gate", 14, 0, "", "Done", true, "2026-12-14T17:19:00Z"),
		fixtureAgent("kfactory", "acceptance-tester-shop-17-db54524", "acceptance-tester", "reviewer", 14, 17, head, "TurnSent", true, "2026-12-14T17:20:04Z"),
		fixtureAgent("kfactory", "security-shop-17-db54524", "security", "reviewer", 14, 17, head, "TurnSent", true, "2026-12-14T17:20:05Z"),
		failed,
		bare,
	}
}

func fixtureDeployments() []obj {
	controller := func(ns, repo string) obj {
		return obj{
			"metadata": obj{"namespace": ns, "name": "kfactory-controller"},
			"spec": obj{"template": obj{"spec": obj{"containers": []any{obj{"name": "controller", "env": []any{
				obj{"name": "KFACTORY_NAMESPACE", "valueFrom": obj{"fieldRef": obj{"fieldPath": "metadata.namespace"}}},
				obj{"name": "KFACTORY_REPOS", "value": repo},
			}}}}}},
		}
	}
	return []obj{
		controller("kfactory", "acme/shop"),
		controller("kfactory-site", "acme/site"),
		{
			"metadata": obj{"namespace": "kfactory", "name": "kfactory-mcp-server"},
			"spec":     obj{"template": obj{"spec": obj{"containers": []any{obj{"name": "server"}}}}},
		},
	}
}

func fixtureDefinition() string {
	d, err := definition.LoadStarter()
	if err != nil {
		panic(err)
	}
	d.Source = definition.Source{Kind: definition.SourceRepository, Sha: "9bf96673f18f0ea1727f1b93b078afe5bc6e19ab"}
	return definition.Dumps(d)
}

func fixtureCluster() Cluster {
	return build(fixtureAgents(), fixtureDeployments(), []namespacedText{{"kfactory", "acme/shop", fixtureDefinition()}})
}
