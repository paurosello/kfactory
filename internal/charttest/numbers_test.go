package charttest

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Helm reads the numbers of a values file as floats and those of --set as integers, so these tests
// write a values file: --set would hide a number rendered as 1.234567e+06.
func writeValues(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "values.yaml")
	if err := os.WriteFile(path, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func appIDs(author, reviewer, merger string) string {
	return fmt.Sprintf("github: {apps: {author: {appId: %s}, reviewer: {appId: %s}, merger: {appId: %s}}}\n", author, reviewer, merger)
}

func wantAppIDs(t *testing.T, out, author, reviewer, merger string) {
	t.Helper()
	dep := find(t, documents(out), "Deployment", "kfactory-controller")
	wantEnv(t, dep, "KFACTORY_AUTHOR_APP_ID", author)
	wantEnv(t, dep, "KFACTORY_REVIEWER_APP_ID", reviewer)
	wantEnv(t, dep, "KFACTORY_MERGER_APP_ID", merger)
}

func TestAppIDs(t *testing.T) {
	for name, ids := range map[string][3]string{
		"unquoted": {"1234567", "1000000", "12345678901"},
		"short":    {"42", "100002", "999999"},
		// Beyond a float's 53 bits: a quoted ID must not pass through a number.
		"quoted": {`"1234567"`, `"1000000"`, `"9007199254740993"`},
	} {
		t.Run(name, func(t *testing.T) {
			out, stderr, ok := helmTemplate(t, "-f", valuesFile, "-f", writeValues(t, appIDs(ids[0], ids[1], ids[2])))
			if !ok {
				t.Fatal(stderr)
			}
			wantAppIDs(t, out, strings.Trim(ids[0], `"`), strings.Trim(ids[1], `"`), strings.Trim(ids[2], `"`))
		})
	}
}

func TestInvalidAppIDs(t *testing.T) {
	for i, app := range []string{"author", "reviewer", "merger"} {
		for _, id := range []string{`"my-app"`, "1234567.5", `"1234567.0"`, `"1.234567e+06"`, "-1234567", `"0"`, `"0123"`, `" 1234567"`, `"1234567\n"`, "true", "[1234567]"} {
			ids := [3]string{"1", "2", "3"}
			ids[i] = id
			_, stderr, ok := helmTemplate(t, "-f", valuesFile, "-f", writeValues(t, appIDs(ids[0], ids[1], ids[2])))
			if ok {
				t.Errorf("accepted %s appId %s", app, id)
				continue
			}
			contains(t, stderr, "github.apps."+app+".appId must be a positive whole number", id)
		}
	}
}

// The platform chart hands its values to Argo CD, which gives them to the kfactory chart as a
// values file: an unquoted ID stays a number on the way, so it reaches the same rendering.
func TestPlatformAppIDs(t *testing.T) {
	dir := filepath.Join(chart(t), "..", "kfactory-platform")
	for name, ids := range map[string][3]string{
		"unquoted": {"1234567", "1000000", "23456789"},
		"quoted":   {`"1234567"`, `"1000000"`, `"23456789"`},
	} {
		t.Run(name, func(t *testing.T) {
			values := writeValues(t, "defaults:\n  "+appIDs(ids[0], ids[1], ids[2]))
			out, err := exec.Command(helm(t), "template", "platform", dir, "-n", "argocd",
				"-f", filepath.Join(dir, "values.example.yaml"), "-f", values).CombinedOutput()
			if err != nil {
				t.Fatalf("%s", out)
			}
			var app struct {
				Spec struct {
					Source struct {
						Helm struct {
							Values yaml.Node `yaml:"valuesObject"`
						}
					}
				}
			}
			// The first Application is enough: every registration takes the same defaults.
			if err := yaml.Unmarshal(out, &app); err != nil {
				t.Fatal(err)
			}
			// The node keeps each number as the platform chart wrote it.
			passed, err := yaml.Marshal(&app.Spec.Source.Helm.Values)
			if err != nil {
				t.Fatal(err)
			}
			text, stderr, ok := helmTemplate(t, "-f", writeValues(t, string(passed)))
			if !ok {
				t.Fatal(stderr)
			}
			wantAppIDs(t, text, "1234567", "1000000", "23456789")
		})
	}
}

// The other numbers that can have seven digits: an image tag such as a date, and the unbounded
// controller and MCP server settings.
func TestLargeNumbers(t *testing.T) {
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "-f", writeValues(t, `
image: {tag: 20260102}
controller:
  pollSeconds: 1000001
  webhook: {resyncSeconds: 1000002}
  tokenRefreshSeconds: 1000003
  turnTimeoutSeconds: 1000004
  readyTimeoutSeconds: 1000005
  maxAttempts: 1000006
  retryBackoffSeconds: 1000007
mcpServer: {agentResyncSeconds: 1000008}
`))
	if !ok {
		t.Fatal(stderr)
	}
	docs := documents(out)
	dep := find(t, docs, "Deployment", "kfactory-controller")
	contains(t, dep, `image: "registry.example/kfactory:20260102"`, "controller")
	for name, want := range map[string]string{
		"KFACTORY_POLL_SECONDS":          "1000001",
		"KFACTORY_RESYNC_SECONDS":        "1000002",
		"KFACTORY_TOKEN_REFRESH_SECONDS": "1000003",
		"KFACTORY_TURN_TIMEOUT_SECONDS":  "1000004",
		"KFACTORY_READY_TIMEOUT_SECONDS": "1000005",
		"KFACTORY_MAX_ATTEMPTS":          "1000006",
		"KFACTORY_RETRY_BACKOFF_SECONDS": "1000007",
	} {
		wantEnv(t, dep, name, want)
	}
	wantEnv(t, find(t, docs, "Deployment", "kfactory-mcp-server"), "KFACTORY_AGENT_RESYNC_SECONDS", "1000008")
}
