package onboard

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/validate"
)

type finding struct {
	Level   string `json:"level"`
	Message string `json:"message"`
}

func (o options) report(rows []finding) error {
	failed := false
	for _, r := range rows {
		if r.Level == "error" {
			failed = true
		}
		if !o.json {
			fmt.Fprintf(o.out, "%s: %s\n", r.Level, r.Message)
		}
	}
	if o.json {
		if err := json.NewEncoder(o.out).Encode(rows); err != nil {
			return err
		}
	}
	if failed {
		return fmt.Errorf("doctor found blockers")
	}
	return nil
}

func (o options) labels(d *definition.Definition) ([]string, error) {
	data, err := o.command("gh", "api", "--paginate", "repos/{owner}/{repo}/labels?per_page=100", "--jq", ".[].name")
	if err != nil {
		return nil, err
	}
	existing := strings.Split(string(data), "\n")
	l := d.Labels
	var missing []string
	for _, name := range []string{l.Trigger, l.Ready, l.NeedsInfo, l.NeedsHuman, l.Preview} {
		if slices.ContainsFunc(existing, func(s string) bool { return strings.EqualFold(s, name) }) {
			continue
		}
		missing = append(missing, name)
	}
	return missing, nil
}

func (o options) doctor(d *definition.Definition) error {
	rows := []finding{{"ok", "Loaded " + d.Source.Kind + " definition"}}
	if o.local || (!o.github && !o.cluster) {
		rows = append(rows, o.localFindings(d)...)
	}
	if o.github {
		missing, err := o.labels(d)
		rows = append(rows, o.githubFindings(d, missing, err)...)
	}
	if o.cluster {
		rows = append(rows, o.clusterFindings()...)
	}
	return o.report(rows)
}

func (o options) localFindings(d *definition.Definition) []finding {
	var rows []finding
	for _, h := range validate.Hints(o.root, d) {
		rows = append(rows, finding{"warning", h})
	}
	return rows
}

func (o options) githubFindings(d *definition.Definition, missing []string, labelErr error) []finding {
	var rows []finding
	add := func(level, msg string) { rows = append(rows, finding{level, msg}) }
	if labelErr != nil {
		add("error", labelErr.Error())
	} else if len(missing) > 0 {
		add("error", "missing labels: "+strings.Join(missing, ", "))
	} else {
		add("ok", "GitHub labels present")
	}
	data, err := o.command("gh", "api", "repos/{owner}/{repo}", "--jq", ".default_branch")
	if err == nil {
		data, err = o.command("gh", "api", "repos/{owner}/{repo}/branches/"+url.PathEscape(strings.TrimSpace(string(data))), "--jq", ".protected")
	}
	if err != nil {
		add("warning", "Cannot inspect branch protection: "+err.Error())
	} else if strings.TrimSpace(string(data)) != "true" {
		add("warning", "Default branch is unprotected")
	} else {
		add("ok", "Default branch protected, verify required contexts separately")
	}
	prs, err := o.pulls("")
	if err != nil {
		add("error", err.Error())
	} else if len(prs) == 0 {
		add("warning", "No recent PR to check")
	} else {
		contexts := prs[0].checks()
		for _, name := range d.Checks.Required {
			if state, ok := contexts[name]; !ok {
				add("warning", fmt.Sprintf("%s absent on PR #%d", name, prs[0].Number))
			} else if state == "SKIPPED" {
				add("warning", fmt.Sprintf("%s was skipped on PR #%d. A skipped check does not count as passed, its job must run on every pull request, drafts included", name, prs[0].Number))
			} else {
				add("ok", "Observed "+name)
			}
		}
	}
	return rows
}

func (o options) clusterFindings() []finding {
	var rows []finding
	add := func(level, msg string) { rows = append(rows, finding{level, msg}) }
	o.platformChecks(add)
	for _, resource := range []string{"deployment/kfactory-controller", "deployment/kfactory-mcp-server", "configmap/kfactory-definition", "gateway.gateway.networking.k8s.io/kfactory-gw", "remotemcpserver.api.kagent.dev/kfactory-author", "remotemcpserver.api.kagent.dev/kfactory-review"} {
		field := "metadata.name"
		if strings.HasPrefix(resource, "deployment/") {
			field = "status.availableReplicas"
		}
		value, err := o.command("kubectl", "--namespace", o.namespace, "get", resource, "-o", "jsonpath={."+field+"}")
		if err != nil {
			add("error", err.Error())
		} else if len(value) == 0 || string(value) == "0" {
			add("error", resource+" unavailable")
		} else {
			add("ok", resource+" present")
		}
	}
	return rows
}
