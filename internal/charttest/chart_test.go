// Package charttest checks the Helm chart in chart/kfactory.
//
// It renders the chart with `helm template` and the fake values in testdata/values.yaml, runs
// `helm lint`, and checks the rendered manifests with regular expressions (standard library only,
// no YAML parser). Every test is skipped when helm is not installed. Nothing here talks to a
// cluster, and nothing here starts the kfactory binary: the environment variables are checked
// against the list the controller and the MCP server read (below), not against the Go code.
package charttest

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
)

const (
	chartDir   = "../../chart/kfactory"
	valuesFile = "testdata/values.yaml"
	gatewayURL = "http://kfactory-gw.kfactory.svc.cluster.local:8080"
)

// appVersion is the chart's own version, read from Chart.yaml so a release that bumps it needs no
// change here.
var appVersion = func() string {
	raw, err := os.ReadFile(filepath.Join(chartDir, "Chart.yaml"))
	if err != nil {
		panic(err)
	}
	m := regexp.MustCompile(`(?m)^version: (\S+)$`).FindSubmatch(raw)
	if m == nil {
		panic("Chart.yaml has no version line")
	}
	return string(m[1])
}()

// Every environment variable the controller reads (kfactory controller).
var controllerEnv = []string{
	"KFACTORY_NAMESPACE", "KFACTORY_REPOS", "KFACTORY_REVIEW_BOT_LOGIN",
	"KFACTORY_AUTHOR_APP_ID", "KFACTORY_AUTHOR_APP_KEY",
	"KFACTORY_REVIEWER_APP_ID", "KFACTORY_REVIEWER_APP_KEY",
	"KFACTORY_MERGER_APP_ID", "KFACTORY_MERGER_APP_KEY",
	"KFACTORY_GITHUB_API", "KFACTORY_KUBE_API", "KFACTORY_KAGENT_URL", "KFACTORY_KAGENT_TOKEN_FILE",
	"KFACTORY_POLL_SECONDS", "KFACTORY_RUNS_ENABLED", "KFACTORY_RUNS_RETENTION_DAYS", "KFACTORY_RUNS_INCLUDE_TITLES",
	"KFACTORY_WEBHOOK_PORT", "KFACTORY_WEBHOOK_SECRET_FILE", "KFACTORY_RESYNC_SECONDS",
	"KFACTORY_TOKEN_REFRESH_SECONDS", "KFACTORY_TURN_TIMEOUT_SECONDS", "KFACTORY_READY_TIMEOUT_SECONDS",
	"KFACTORY_MAX_ATTEMPTS", "KFACTORY_RETRY_BACKOFF_SECONDS",
	"KFACTORY_AUTO_CLASSES", "KFACTORY_FEATURES_ENABLED", "KFACTORY_GATEWAY_URL", "KFACTORY_AGENT_TEMPLATES", "KFACTORY_MODEL_CONFIG", "KFACTORY_SECURITY_MODEL_CONFIG", "KFACTORY_STEP_MODELS", "KFACTORY_TOOLING_IMAGES", "KFACTORY_HARNESS_NAME", "KFACTORY_ACCEPTANCE_TESTER_HARNESS_NAME", "KFACTORY_ISSUE_WORKERS",
}

// Every environment variable the MCP server reads (kfactory mcp-server), three without the prefix.
// KFACTORY_GATEWAY is read in the sandbox's shell by submit.sh, never by the server.
var serverEnv = []string{
	"KFACTORY_NAMESPACE", "KFACTORY_REPOS",
	"KFACTORY_JWT_ISSUER", "KFACTORY_JWT_AUDIENCE", "KFACTORY_JWKS_URL", "KFACTORY_JWKS_CA",
	"KFACTORY_KUBE_API", "KFACTORY_AGENT_RESYNC_SECONDS",
	"KFACTORY_AUTHOR_BOT_LOGIN", "KFACTORY_REVIEW_BOT_LOGIN", "KFACTORY_GATEWAY_URL",
	"GITHUB_API", "GITHUB_GRAPHQL", "PORT",
}

// The MCP tools each gateway route lets through: the tools the contract (section 10) gives the
// kinds of role on that route. The write path (/author/change) is plain HTTP, not a tool.
var routeTools = map[string][]string{
	"author": {"accept", "ask", "decline", "get_feedback", "get_issue", "get_task", "resolve_base"},
	"review": {"get_pr", "post_review", "read_security_source", "set_route"},
}

type doc struct{ kind, name, text string }

var (
	helmPath   string
	renderOnce sync.Once
	renderOut  string
	renderErr  string
	renderOK   bool
)

func helm(t *testing.T) string {
	t.Helper()
	if helmPath == "" {
		if p, err := exec.LookPath("helm"); err == nil {
			helmPath = p
		} else if _, err := os.Stat("/opt/homebrew/bin/helm"); err == nil {
			helmPath = "/opt/homebrew/bin/helm"
		}
	}
	if helmPath == "" {
		t.Skip("helm is not installed")
	}
	return helmPath
}

func chart(t *testing.T) string {
	t.Helper()
	abs, err := filepath.Abs(chartDir)
	if err != nil {
		t.Fatal(err)
	}
	return abs
}

// helmTemplate renders the chart as release kfactory in namespace kfactory.
func helmTemplate(t *testing.T, args ...string) (stdout, stderr string, ok bool) {
	t.Helper()
	cmd := exec.Command(helm(t), append([]string{"template", "kfactory", chart(t), "-n", "kfactory"}, args...)...)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	return out.String(), errb.String(), err == nil
}

// rendered is the chart with the test values, rendered once.
func rendered(t *testing.T) (string, []doc) {
	t.Helper()
	helm(t)
	renderOnce.Do(func() {
		renderOut, renderErr, renderOK = helmTemplate(t, "-f", valuesFile)
	})
	if !renderOK {
		t.Fatalf("helm template failed: %s", renderErr)
	}
	return renderOut, documents(renderOut)
}

var (
	reSplit = regexp.MustCompile(`(?m)^---\s*$`)
	reKind  = regexp.MustCompile(`(?m)^kind: (\S+)`)
	reName  = regexp.MustCompile(`(?m)^metadata:\n(?:  .*\n)*?  name: (\S+)`)
	reEnv   = regexp.MustCompile(`(?m)^\s*- \{?name: ([A-Z][A-Z0-9_]*)\b`)
)

func documents(text string) []doc {
	var docs []doc
	for _, raw := range reSplit.Split(text, -1) {
		k, n := reKind.FindStringSubmatch(raw), reName.FindStringSubmatch(raw)
		if k != nil && n != nil {
			docs = append(docs, doc{k[1], n[1], raw})
		}
	}
	return docs
}

func find(t *testing.T, docs []doc, kind, name string) string {
	t.Helper()
	var found []string
	for _, d := range docs {
		if d.kind == kind && d.name == name {
			found = append(found, d.text)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%s %s: %d rendered", kind, name, len(found))
	}
	return found[0]
}

func namesOf(docs []doc, kind string) []string {
	out := []string{}
	for _, d := range docs {
		if d.kind == kind {
			out = append(out, d.name)
		}
	}
	sort.Strings(out)
	return out
}

func envNames(text string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, m := range reEnv.FindAllStringSubmatch(text, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	sort.Strings(out)
	return out
}

// envValue is the value of `- {name: NAME, value: ...}`, unquoted; ok is false when it is not set.
func envValue(text, name string) (string, bool) {
	re := regexp.MustCompile(`\{name: ` + regexp.QuoteMeta(name) + `, value: ("[^"]*"|\S+?)\}`)
	m := re.FindStringSubmatch(text)
	if m == nil {
		return "", false
	}
	return strings.Trim(m[1], `"`), true
}

func sameSet(t *testing.T, what string, got, want []string) {
	t.Helper()
	g, w := map[string]bool{}, map[string]bool{}
	for _, s := range got {
		g[s] = true
	}
	for _, s := range want {
		w[s] = true
	}
	var missing, extra []string
	for s := range w {
		if !g[s] {
			missing = append(missing, s)
		}
	}
	for s := range g {
		if !w[s] {
			extra = append(extra, s)
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing) > 0 || len(extra) > 0 {
		t.Errorf("%s: missing %v, unexpected %v", what, missing, extra)
	}
}

func wantEnv(t *testing.T, text, name, want string) {
	t.Helper()
	got, ok := envValue(text, name)
	if !ok {
		t.Errorf("%s is not set", name)
	} else if got != want {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}

func contains(t *testing.T, text, sub, what string) {
	t.Helper()
	if !strings.Contains(text, sub) {
		t.Errorf("%s: %q not found", what, sub)
	}
}

func notContains(t *testing.T, text, sub, what string) {
	t.Helper()
	if strings.Contains(text, sub) {
		t.Errorf("%s: %q found", what, sub)
	}
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// env

func TestControllerEnv(t *testing.T) {
	_, docs := rendered(t)
	dep := find(t, docs, "Deployment", "kfactory-controller")
	sameSet(t, "controller environment", envNames(dep), controllerEnv)
}

func TestServerEnv(t *testing.T) {
	_, docs := rendered(t)
	dep := find(t, docs, "Deployment", "kfactory-mcp-server")
	sameSet(t, "MCP server environment", envNames(dep), serverEnv)
	if _, ok := envValue(dep, "KFACTORY_GATEWAY"); ok {
		t.Error("KFACTORY_GATEWAY is the sandbox's variable, not the server's")
	}
}

func TestEnvValues(t *testing.T) {
	_, docs := rendered(t)
	ctl := find(t, docs, "Deployment", "kfactory-controller")
	srv := find(t, docs, "Deployment", "kfactory-mcp-server")
	wantEnv(t, ctl, "KFACTORY_REPOS", "example-org/demo-service")
	wantEnv(t, ctl, "KFACTORY_REVIEW_BOT_LOGIN", "example-reviewer[bot]")
	wantEnv(t, ctl, "KFACTORY_AUTHOR_APP_ID", "100001")
	wantEnv(t, ctl, "KFACTORY_GITHUB_API", "https://api.github.com")
	wantEnv(t, ctl, "KFACTORY_KUBE_API", "https://kubernetes.default.svc")
	wantEnv(t, ctl, "KFACTORY_KAGENT_URL", "http://kagent-controller.kagent.svc.cluster.local:8083")
	wantEnv(t, ctl, "KFACTORY_KAGENT_TOKEN_FILE", "/var/run/secrets/kagent/token")
	wantEnv(t, ctl, "KFACTORY_GATEWAY_URL", gatewayURL)
	contains(t, ctl, "- name: KFACTORY_NAMESPACE\n              valueFrom: {fieldRef: {fieldPath: metadata.namespace}}", "controller")
	for _, app := range []string{"author", "reviewer", "merger"} {
		wantEnv(t, ctl, "KFACTORY_"+strings.ToUpper(app)+"_APP_KEY", "/etc/kfactory/"+app+"/private-key.pem")
		contains(t, ctl, "mountPath: /etc/kfactory/"+app+", readOnly: true", "controller")
	}
	contains(t, ctl, "- {name: kagent-token, mountPath: /var/run/secrets/kagent, readOnly: true}", "controller")
	wantEnv(t, srv, "KFACTORY_REPOS", "example-org/demo-service")
	wantEnv(t, srv, "KFACTORY_JWT_ISSUER", "https://idp.ate-system.svc")
	wantEnv(t, srv, "KFACTORY_JWT_AUDIENCE", "kfactory-mcp")
	wantEnv(t, srv, "KFACTORY_JWKS_URL", "https://idp.ate-system.svc:443/openid/v1/jwks")
	wantEnv(t, srv, "KFACTORY_JWKS_CA", "/etc/kfactory/substrate-ca/ca.crt")
	contains(t, srv, "- {name: substrate-ca, mountPath: /etc/kfactory/substrate-ca, readOnly: true}", "server")
	wantEnv(t, srv, "KFACTORY_AGENT_RESYNC_SECONDS", "10")
	wantEnv(t, srv, "KFACTORY_AUTHOR_BOT_LOGIN", "example-author[bot]")
	wantEnv(t, srv, "KFACTORY_REVIEW_BOT_LOGIN", "example-reviewer[bot]")
	wantEnv(t, srv, "KFACTORY_GATEWAY_URL", gatewayURL)
	wantEnv(t, srv, "GITHUB_API", "https://api.github.com")
	wantEnv(t, srv, "GITHUB_GRAPHQL", "https://api.github.com/graphql")
	wantEnv(t, srv, "PORT", "3000")
	contains(t, srv, "- name: KFACTORY_NAMESPACE\n              valueFrom: {fieldRef: {fieldPath: metadata.namespace}}", "server")
}

// image and arguments

func TestImage(t *testing.T) {
	_, docs := rendered(t)
	values := readFile(t, filepath.Join(chart(t), "values.yaml"))
	if !regexp.MustCompile(`(?m)^image:\n(?:  #.*\n)*  repository: ""\n(?:  #.*\n)*  tag: ""\n(?:  #.*\n)*  pullPolicy: IfNotPresent$`).MatchString(values) {
		t.Error(`values.yaml: image must be {repository: "", tag: "", pullPolicy: IfNotPresent}`)
	}
	chartYaml := readFile(t, filepath.Join(chart(t), "Chart.yaml"))
	contains(t, chartYaml, "\nversion: "+appVersion+"\n", "Chart.yaml")
	contains(t, chartYaml, "\nappVersion: \""+appVersion+"\"", "Chart.yaml")
	for _, name := range []string{"kfactory-controller", "kfactory-mcp-server"} {
		dep := find(t, docs, "Deployment", name)
		contains(t, dep, `image: "registry.example/kfactory:`+appVersion+`"`, name)
		contains(t, dep, "imagePullPolicy: IfNotPresent", name)
	}
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "image.tag=abc123", "--set", "image.pullPolicy=Always")
	if !ok {
		t.Fatal(stderr)
	}
	for _, name := range []string{"kfactory-controller", "kfactory-mcp-server"} {
		dep := find(t, documents(out), "Deployment", name)
		contains(t, dep, `image: "registry.example/kfactory:abc123"`, name)
		contains(t, dep, "imagePullPolicy: Always", name)
	}
}

func TestArgs(t *testing.T) {
	_, docs := rendered(t)
	for name, arg := range map[string]string{"kfactory-controller": "controller", "kfactory-mcp-server": "mcp-server"} {
		dep := find(t, docs, "Deployment", name)
		contains(t, dep, `args: ["`+arg+`"]`, name)
		if strings.Count(dep, "args:") != 1 {
			t.Errorf("%s: want exactly one args", name)
		}
		// The image's entrypoint is the binary: no command overrides it.
		notContains(t, dep, "command:", name)
	}
}

func TestImageRequired(t *testing.T) {
	helm(t)
	_, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "image.repository=")
	if ok {
		t.Fatal("rendered without image.repository")
	}
	contains(t, stderr, "image.repository is required", "helm template")
}

func TestHardening(t *testing.T) {
	_, docs := rendered(t)
	for _, name := range []string{"kfactory-controller", "kfactory-mcp-server"} {
		dep := find(t, docs, "Deployment", name)
		contains(t, dep, "readOnlyRootFilesystem: true", name)
		contains(t, dep, "runAsNonRoot: true", name)
		contains(t, dep, "runAsUser: 10001", name)
		contains(t, dep, "allowPrivilegeEscalation: false", name)
		contains(t, dep, "capabilities: {drop: [ALL]}", name)
	}
	// The App keys are mounted 0440 and read through this group.
	contains(t, find(t, docs, "Deployment", "kfactory-controller"), "securityContext: {fsGroup: 10001}", "controller")
}

func TestProbes(t *testing.T) {
	_, docs := rendered(t)
	srv := find(t, docs, "Deployment", "kfactory-mcp-server")
	contains(t, srv, "readinessProbe: {tcpSocket: {port: 3000}, periodSeconds: 2}", "server")
	contains(t, srv, "- {name: mcp, containerPort: 3000}", "server")
	notContains(t, srv, "exec:", "server")
	ctl := find(t, docs, "Deployment", "kfactory-controller")
	notContains(t, ctl, "Probe:", "controller")
}

func TestHelmLint(t *testing.T) {
	for _, args := range [][]string{nil, {"-f", valuesFile}} {
		cmd := exec.Command(helm(t), append([]string{"lint", chart(t)}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("helm lint %v: %v\n%s", args, err, out)
		}
	}
}

func TestNoCodeOrDefinitionConfigMaps(t *testing.T) {
	// The only ConfigMap of the release is Substrate's CA; the controller creates and patches
	// kfactory-definition itself.
	_, docs := rendered(t)
	if got := namesOf(docs, "ConfigMap"); strings.Join(got, ",") != "kfactory-substrate-ca" {
		t.Errorf("ConfigMaps rendered: %v", got)
	}
}

// agents

func TestNoAgentTemplatesAndBindings(t *testing.T) {
	_, docs := rendered(t)
	if got := namesOf(docs, "AgentTemplate"); len(got) != 0 {
		t.Errorf("AgentTemplates rendered: %v", got)
	}
	if got := namesOf(docs, "RemoteMCPServer"); strings.Join(got, ",") != "kfactory-author,kfactory-review" {
		t.Errorf("RemoteMCPServers: %v", got)
	}
	for name, path := range map[string]string{"kfactory-author": "/author/mcp", "kfactory-review": "/review/mcp"} {
		r := find(t, docs, "RemoteMCPServer", name)
		contains(t, r, "url: "+gatewayURL+path, name)
		contains(t, r, "actorJwt: {audiences: [kfactory-mcp]", name)
	}
	if got := namesOf(docs, "ModelConfig"); strings.Join(got, ",") != "kfactory-model,kfactory-security-model" {
		t.Errorf("ModelConfigs: %v", got)
	}
	contains(t, find(t, docs, "ModelConfig", "kfactory-security-model"), `model: "example-security-model"`, "security model")
	find(t, docs, "Harness", "kfactory")
}

// gateway and server agree

func TestRoutesMatchServerPaths(t *testing.T) {
	_, docs := rendered(t)
	author := find(t, docs, "HTTPRoute", "kfactory-author")
	contains(t, author, "value: /author/mcp}}]", "author route")
	contains(t, author, "{path: {type: Exact, value: /author/change}, method: POST}", "author route")
	contains(t, author, "{path: {type: Exact, value: /author/submit.sh}, method: GET}", "author route")
	contains(t, author, "backendRefs: [{name: kfactory-mcp-server, port: 3000}]", "author route")
	review := find(t, docs, "HTTPRoute", "kfactory-review")
	contains(t, review, "value: /review/mcp}}]", "review route")
	notContains(t, review, "/author/", "review route")
	reList := regexp.MustCompile(`mcp\.tool\.name in \[([^\]]*)\]`)
	reTool := regexp.MustCompile(`"(\w+)"`)
	for route, want := range routeTools {
		m := reList.FindStringSubmatch(find(t, docs, "AgentgatewayPolicy", "kfactory-"+route+"-tools"))
		if m == nil {
			t.Errorf("%s: no tool list", route)
			continue
		}
		var got []string
		for _, tm := range reTool.FindAllStringSubmatch(m[1], -1) {
			got = append(got, tm[1])
		}
		sameSet(t, route+" route tools", got, want)
	}
	for _, name := range []string{"kfactory-author-mcp", "kfactory-review-mcp"} {
		contains(t, find(t, docs, "AgentgatewayBackend", name), "path: /mcp\n", name)
	}
	for _, r := range [][3]string{{"author", "x-github-author-token", "kfactory-author-token"},
		{"review", "x-github-review-token", "kfactory-review-token"}} {
		p := find(t, docs, "AgentgatewayPolicy", "kfactory-"+r[0]+"-route")
		contains(t, p, "secretRef: {name: "+r[2]+", key: token}", r[0])
		contains(t, p, "location: {header: {name: "+r[1]+"}}", r[0])
		contains(t, p, "audiences: [kfactory-mcp]", r[0])
	}
}

// github.apps.gate: the gate's own App gets a key, a token Secret, a route and a tool binding.
func TestGateApp(t *testing.T) {
	const id, login = "github.apps.gate.appId=100004", "github.apps.gate.botLogin=example-gate[bot]"
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", id+","+login)
	if !ok {
		t.Fatal(stderr)
	}
	docs := documents(out)
	ctl, srv := find(t, docs, "Deployment", "kfactory-controller"), find(t, docs, "Deployment", "kfactory-mcp-server")
	wantEnv(t, ctl, "KFACTORY_GATE_APP_ID", "100004")
	wantEnv(t, ctl, "KFACTORY_GATE_APP_KEY", "/etc/kfactory/gate/private-key.pem")
	contains(t, ctl, "mountPath: /etc/kfactory/gate, readOnly: true", "controller")
	contains(t, ctl, "secretName: kfactory-gate-app-key", "controller")
	wantEnv(t, srv, "KFACTORY_GATE_BOT_LOGIN", "example-gate[bot]")
	contains(t, find(t, docs, "Role", "kfactory-controller"), "kfactory-review-token, kfactory-gate-token]", "controller Role")
	contains(t, find(t, docs, "RemoteMCPServer", "kfactory-gate"), "/gate/mcp\n", "gate tools")
	contains(t, find(t, docs, "HTTPRoute", "kfactory-gate"), "value: /gate/mcp}}]", "gate route")
	contains(t, find(t, docs, "AgentgatewayPolicy", "kfactory-gate-tools"), `mcp.tool.name in ["get_issue", "ask", "accept"]`, "gate tools")
	p := find(t, docs, "AgentgatewayPolicy", "kfactory-gate-route")
	contains(t, p, "secretRef: {name: kfactory-gate-token, key: token}", "gate route")
	contains(t, p, "location: {header: {name: x-github-gate-token}}", "gate route")

	plain, _ := rendered(t)
	notContains(t, plain, "name: kfactory-gate", "an install without a gate App")
	for set, want := range map[string]string{id: "github.apps.gate.botLogin is required", login: "github.apps.gate.botLogin needs",
		"github.apps.gate.appId=x," + login: "github.apps.gate.appId must be a positive whole number"} {
		if _, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", set); ok || !strings.Contains(stderr, want) {
			t.Errorf("%s: %s", set, stderr)
		}
	}
}

// RBAC

type rule struct{ apiGroups, resources, resourceNames, verbs string }

func rules(t *testing.T, roleText string) []rule {
	t.Helper()
	parts := strings.SplitN(roleText, "\nrules:\n", 2)
	if len(parts) != 2 {
		t.Fatal("no rules")
	}
	field := func(block, key string) string {
		m := regexp.MustCompile(key + `: \[([^\]]*)\]`).FindStringSubmatch(block)
		if m == nil {
			return "-"
		}
		return m[1]
	}
	var out []rule
	for _, block := range regexp.MustCompile(`(?m)^  - `).Split(parts[1], -1)[1:] {
		out = append(out, rule{field(block, "apiGroups"), field(block, "resources"), field(block, "resourceNames"), field(block, "verbs")})
	}
	return out
}

func sameRules(t *testing.T, name string, got, want []rule) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: %d rules, want %d: %v", name, len(got), len(want), got)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%s rule %d: %v, want %v", name, i, got[i], want[i])
		}
	}
}

func TestRBAC(t *testing.T) {
	_, docs := rendered(t)
	sameRules(t, "controller", rules(t, find(t, docs, "Role", "kfactory-controller")), []rule{
		{"api.kagent.dev", "agents", "-", "list, create, patch, delete"},
		{`""`, "secrets", "-", "create"},
		{`""`, "secrets", "kfactory-git-read, kfactory-author-token, kfactory-review-token", "patch"},
		{`""`, "configmaps", "-", "create"},
		{`""`, "configmaps", "kfactory-definition", "get, patch"},
		{"kfactory.dev", "kfactoryruns", "-", "list, create, delete"},
		{"kfactory.dev", "kfactoryruns/status", "-", "patch"},
	})
	sameRules(t, "MCP server", rules(t, find(t, docs, "Role", "kfactory-mcp-server")), []rule{
		{"api.kagent.dev", "agents", "-", "list"},
		{`""`, "configmaps", "kfactory-definition", "get"},
	})
}

// secrets

func TestNoSecretRenderedAndNoSecretValue(t *testing.T) {
	text, docs := rendered(t)
	if got := namesOf(docs, "Secret"); len(got) != 0 {
		t.Errorf("token and key Secrets are never part of the release: %v", got)
	}
	for _, re := range []string{
		`-----BEGIN [A-Z ]*PRIVATE KEY-----`,
		`\b(?:gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}|sk-ant-[A-Za-z0-9-]{10,})`,
		`(?i)x-access-token:[A-Za-z0-9]`,
	} {
		if regexp.MustCompile(re).MatchString(text) {
			t.Errorf("rendered text matches %s", re)
		}
	}
}

// automatic route

func TestAutoClassesDefaultEmpty(t *testing.T) {
	_, docs := rendered(t)
	if !regexp.MustCompile(`(?m)^  autoClasses: \[\]$`).MatchString(readFile(t, filepath.Join(chart(t), "values.yaml"))) {
		t.Error("merge.autoClasses must default to []")
	}
	testValues := regexp.MustCompile(`(?m)^#.*$`).ReplaceAllString(readFile(t, valuesFile), "")
	notContains(t, testValues, "autoClasses", "test values")
	wantEnv(t, find(t, docs, "Deployment", "kfactory-controller"), "KFACTORY_AUTO_CLASSES", "")
}

func TestAutoClassesSwitch(t *testing.T) {
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "merge.autoClasses={security-patch,low,normal,sensitive}")
	if !ok {
		t.Fatal(stderr)
	}
	contains(t, out, `{name: KFACTORY_AUTO_CLASSES, value: "security-patch,low,normal,sensitive"}`, "rendered")
	_, stderr, ok = helmTemplate(t, "-f", valuesFile, "--set", "merge.autoClasses={urgent}")
	if ok {
		t.Fatal("an unknown class accepted as an automatic class")
	}
	contains(t, stderr, "use low, security-patch, normal or sensitive", "helm template")
}

// feature branches

func TestFeaturesSwitch(t *testing.T) {
	_, docs := rendered(t)
	wantEnv(t, find(t, docs, "Deployment", "kfactory-controller"), "KFACTORY_FEATURES_ENABLED", "false")
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "features.enabled=true")
	if !ok {
		t.Fatal(stderr)
	}
	wantEnv(t, find(t, documents(out), "Deployment", "kfactory-controller"), "KFACTORY_FEATURES_ENABLED", "true")
	_, stderr, ok = helmTemplate(t, "-f", valuesFile, "--set-string", "features.enabled=false")
	if ok {
		t.Fatal("a string accepted as features.enabled")
	}
	contains(t, stderr, "features.enabled must be a boolean", "helm template")
}

// webhook mode

func TestPollingByDefault(t *testing.T) {
	_, docs := rendered(t)
	ctl := find(t, docs, "Deployment", "kfactory-controller")
	wantEnv(t, ctl, "KFACTORY_WEBHOOK_PORT", "0")
	wantEnv(t, ctl, "KFACTORY_POLL_SECONDS", "15")
	wantEnv(t, ctl, "KFACTORY_WEBHOOK_SECRET_FILE", "/etc/kfactory/webhook/secret")
	notContains(t, ctl, "webhook-secret", "controller")
	notContains(t, ctl, "containerPort", "controller")
	for _, n := range namesOf(docs, "Service") {
		if n == "kfactory-controller-webhook" {
			t.Error("webhook Service rendered while the webhook is off")
		}
	}
}

func TestWebhookMode(t *testing.T) {
	_, baseDocs := rendered(t)
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "controller.webhook.enabled=true")
	if !ok {
		t.Fatal(stderr)
	}
	docs := documents(out)
	ctl := find(t, docs, "Deployment", "kfactory-controller")
	wantEnv(t, ctl, "KFACTORY_WEBHOOK_PORT", "8090")
	wantEnv(t, ctl, "KFACTORY_WEBHOOK_SECRET_FILE", "/etc/kfactory/webhook/secret")
	wantEnv(t, ctl, "KFACTORY_RESYNC_SECONDS", "300")
	wantEnv(t, ctl, "KFACTORY_POLL_SECONDS", "15")
	contains(t, ctl, "- {name: webhook, containerPort: 8090}", "controller")
	contains(t, ctl, "- {name: webhook-secret, mountPath: /etc/kfactory/webhook, readOnly: true}", "controller")
	if !regexp.MustCompile(`- name: webhook-secret\n\s+secret:\n\s+secretName: kfactory-webhook\n` +
		`\s+defaultMode: 0440\n\s+items: \[\{key: secret, path: secret\}\]`).MatchString(ctl) {
		t.Error("webhook secret volume not as expected")
	}
	svc := find(t, docs, "Service", "kfactory-controller-webhook")
	contains(t, svc, "type: ClusterIP", "webhook Service")
	contains(t, svc, "selector: {app: kfactory-controller}", "webhook Service")
	contains(t, svc, "- {name: webhook, port: 8090, targetPort: webhook}", "webhook Service")
	// The shared secret is a Secret the user creates, read as a file: nothing rendered, no new
	// RBAC, and no route of the sessions' gateway leads to the controller.
	if got := namesOf(docs, "Secret"); len(got) != 0 {
		t.Errorf("Secrets rendered: %v", got)
	}
	if find(t, docs, "Role", "kfactory-controller") != find(t, baseDocs, "Role", "kfactory-controller") {
		t.Error("webhook mode changed the controller's Role")
	}
	for _, d := range docs {
		if d.kind == "HTTPRoute" {
			notContains(t, d.text, "kfactory-controller-webhook", d.name)
		}
	}
}

func TestWebhookValues(t *testing.T) {
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "controller.webhook.enabled=true",
		"--set", "controller.webhook.port=9443", "--set", "controller.webhook.resyncSeconds=120",
		"--set", "controller.webhook.secret.name=my-hook", "--set", "controller.webhook.secret.key=token")
	if !ok {
		t.Fatal(stderr)
	}
	contains(t, out, `{name: KFACTORY_WEBHOOK_PORT, value: "9443"}`, "rendered")
	contains(t, out, `{name: KFACTORY_RESYNC_SECONDS, value: "120"}`, "rendered")
	contains(t, out, "secretName: my-hook", "rendered")
	contains(t, out, "items: [{key: token, path: secret}]", "rendered")
	contains(t, out, "- {name: webhook, port: 9443, targetPort: webhook}", "rendered")
	for _, c := range [][2]string{
		{"controller.webhook.secret.name=", "controller.webhook.secret needs name and key"},
		{"controller.webhook.port=443", "controller.webhook.port must be between 1024 and 65535"},
		{"controller.webhook.resyncSeconds=-1", "controller.webhook.resyncSeconds must be 0 (no resync) or more"},
	} {
		_, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "controller.webhook.enabled=true", "--set", c[0])
		if ok {
			t.Errorf("%s accepted", c[0])
		}
		contains(t, stderr, c[1], c[0])
	}
	// 0 switches the resync off.
	out, stderr, ok = helmTemplate(t, "-f", valuesFile, "--set", "controller.webhook.enabled=true",
		"--set", "controller.webhook.resyncSeconds=0")
	if !ok {
		t.Fatal(stderr)
	}
	contains(t, out, `{name: KFACTORY_RESYNC_SECONDS, value: "0"}`, "rendered")
	// The same values are not checked while the webhook is off.
	out, stderr, ok = helmTemplate(t, "-f", valuesFile, "--set", "controller.webhook.port=443")
	if !ok {
		t.Fatal(stderr)
	}
	contains(t, out, `{name: KFACTORY_WEBHOOK_PORT, value: "0"}`, "rendered")
}

func TestRequiredValuesFailWithAMessage(t *testing.T) {
	helm(t)
	_, stderr, ok := helmTemplate(t)
	if ok {
		t.Fatal("rendered without values")
	}
	contains(t, stderr, "github.repositories is required", "helm template")
}

func TestNetworkPolicy(t *testing.T) {
	_, defaults := rendered(t)
	sameSet(t, "policies by default", namesOf(defaults, "NetworkPolicy"), nil)

	example := filepath.Join(chartDir, "values.example.yaml")
	render := func(flags ...string) []doc {
		t.Helper()
		out, stderr, ok := helmTemplate(t, append([]string{"-f", example, "--set", "substrate.allowPlaceholderCA=true"}, flags...)...)
		if !ok {
			t.Fatal(stderr)
		}
		return documents(out)
	}
	sameSet(t, "example policies", namesOf(render(), "NetworkPolicy"), nil)
	ingress := render("--set", "networkPolicy.enabled=true")
	sameSet(t, "ingress only", namesOf(ingress, "NetworkPolicy"), []string{"kfactory-mcp-server"})
	mcp := find(t, ingress, "NetworkPolicy", "kfactory-mcp-server")
	for _, want := range []string{"matchLabels: {app: kfactory-mcp-server}", "policyTypes: [Ingress]",
		"from:\n        - podSelector:\n            matchLabels:\n              example.org/gateway: kfactory-gw",
		"protocol: TCP, port: 3000"} {
		if !strings.Contains(mcp, want) || strings.Contains(mcp, "namespaceSelector") {
			t.Fatalf("unexpected MCP ingress, wanted %q:\n%s", want, mcp)
		}
	}

	both := render("--set", "networkPolicy.enabled=true,networkPolicy.workerEgress.enabled=true,gateway.port=9191")
	sameSet(t, "both policies", namesOf(both, "NetworkPolicy"), []string{"kfactory-mcp-server", "kfactory-worker"})
	worker := find(t, both, "NetworkPolicy", "kfactory-worker")
	for _, want := range []string{"example.org/worker: kfactory-pool", "policyTypes: [Egress]",
		"example.org/gateway: kfactory-gw", "protocol: TCP, port: 9191", "k8s-app: kube-dns", "port: 53"} {
		if !strings.Contains(worker, want) {
			t.Fatalf("worker egress missing %q:\n%s", want, worker)
		}
	}

	for flags, want := range map[string]string{
		"networkPolicy.enabled=true":              "networkPolicy.gatewayPodLabels",
		"networkPolicy.workerEgress.enabled=true": "requires networkPolicy.enabled",
		"networkPolicy.enabled=true,networkPolicy.gatewayPodLabels.app=gateway,networkPolicy.workerEgress.enabled=true": "networkPolicy.workerEgress.podLabels",
	} {
		if _, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", flags); ok || !strings.Contains(stderr, want) {
			t.Errorf("expected %q for %s, got %s", want, flags, stderr)
		}
	}
}

func TestPlatformAgentTemplates(t *testing.T) {
	out, err, ok := helmTemplate(t, "-f", valuesFile, "--set", "controller.agentTemplates.author=platform-author,controller.agentTemplates.reviewer/security=platform-security")
	if !ok {
		t.Fatal(err)
	}
	if !strings.Contains(out, `KFACTORY_AGENT_TEMPLATES, value: "{\"author\":\"platform-author\",\"reviewer/security\":\"platform-security\"}"`) || len(namesOf(documents(out), "AgentTemplate")) != 0 {
		t.Error("expected template references only")
	}
}

func TestAcceptanceTesterHarnessWithPlatformTemplates(t *testing.T) {
	text, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "acceptanceTesterHarness=offline-tests,createModels=false,controller.agentTemplates.gate=triage,controller.agentTemplates.author=writer,controller.agentTemplates.router=route,controller.agentTemplates.reviewer=reviews")
	if !ok {
		t.Fatal(stderr)
	}
	wantEnv(t, find(t, documents(text), "Deployment", "kfactory-controller"), "KFACTORY_ACCEPTANCE_TESTER_HARNESS_NAME", "offline-tests")
}

// The chart cannot see the definition, so with createModels false the router of standard and
// strict needs a model from somewhere: its own template, a step model, or an existing security model.
func TestRouterModelWithoutCreateModels(t *testing.T) {
	bound := "createModels=false,controller.agentTemplates.gate=g,controller.agentTemplates.author=a,controller.agentTemplates.reviewer=r"
	_, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", bound)
	if ok {
		t.Error("an unbound router accepted with createModels=false")
	}
	contains(t, stderr, "createModels=false requires a model for the router", "unbound router")
	for _, extra := range []string{
		"controller.agentTemplates.router=platform-router",
		"stepModels.router.existingModelConfig=platform-haiku",
		"securityModel.existingModelConfig=platform-opus",
		"model.existingModelConfig=platform-sonnet,model.name=,securityModel.name=",
	} {
		if _, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", bound+","+extra); !ok {
			t.Errorf("%s: %s", extra, stderr)
		}
	}
}

func TestStepModels(t *testing.T) {
	steps := filepath.Join(filepath.Dir(valuesFile), "step-models.yaml")
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "-f", steps, "--set", "model.extra.anthropic.baseUrl=http://anthropic.example")
	if !ok {
		t.Fatal(stderr)
	}
	docs := documents(out)
	if got := namesOf(docs, "ModelConfig"); strings.Join(got, ",") != "kfactory-model,kfactory-model-author,kfactory-model-reviewer,kfactory-model-router,kfactory-security-model" {
		t.Errorf("ModelConfigs: %v", got)
	}
	author := find(t, docs, "ModelConfig", "kfactory-model-author")
	contains(t, author, "provider: Anthropic", "author model takes model's provider")
	contains(t, author, "apiKeySecret: kfactory-model\n", "author model takes model's key")
	contains(t, author, "baseUrl: http://anthropic.example", "author model takes model's extra")
	reviewer := find(t, docs, "ModelConfig", "kfactory-model-reviewer")
	contains(t, reviewer, "provider: OpenAI", "reviewer model")
	contains(t, reviewer, "apiKeySecret: example-openai\n", "reviewer model")
	contains(t, reviewer, "apiFormat: responses", "reviewer model")
	if strings.Contains(find(t, docs, "ModelConfig", "kfactory-model-router"), "anthropic") {
		t.Error("an OpenAI step model took the Anthropic model's extra")
	}
	if got := namesOf(docs, "Harness"); strings.Join(got, ",") != "kfactory,kfactory-codex,kfactory-kagent" {
		t.Errorf("Harnesses: %v", got)
	}
	contains(t, find(t, docs, "Harness", "kfactory-codex"), "codex: {}", "codex harness")
	// A claude step names no Harness: it keeps the one it had (kfactory, or the acceptance tester's).
	contains(t, out, `KFACTORY_STEP_MODELS, value: "{\"author\":{\"modelConfig\":\"kfactory-model-author\"},`+
		`\"reviewer\":{\"harness\":\"kfactory-codex\",\"modelConfig\":\"kfactory-model-reviewer\"},`+
		`\"router\":{\"harness\":\"kfactory-kagent\",\"modelConfig\":\"kfactory-model-router\"}}"`, "controller env")
	for _, c := range [][2]string{
		{"stepModels.router.provider=OpenAI", "stepModels.router.apiKeySecret needs name and key"},
		{"stepModels.review.name=x", "invalid stepModels selector review"},
		{"stepModels.author.harness=gemini", "stepModels.author.harness must be claude, codex or kagent"},
		{"stepModels.author.name=x,controller.agentTemplates.author=platform-author", "stepModels.author: the step is bound to an AgentTemplate"},
		{"stepModels.reviewer.harness=codex,existingHarness=platform", "stepModels.reviewer.harness codex needs the chart's own Harnesses"},
	} {
		_, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", c[0])
		if ok {
			t.Errorf("%s accepted", c[0])
		}
		contains(t, stderr, c[1], c[0])
	}
}

func TestSeveralRepositories(t *testing.T) {
	helm(t)
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "github.repositories={example-org/demo-service,example-org/handbook}")
	if !ok {
		t.Fatal(stderr)
	}
	contains(t, out, `{name: KFACTORY_REPOS, value: "example-org/demo-service,example-org/handbook"}`, "rendered")
	for set, msg := range map[string]string{
		"github.repositories={example-org/demo-service,other-org/handbook}":       "must have one owner",
		"github.repositories={example-org/demo-service,example-org/Demo-Service}": "is listed twice",
		"github.repositories={demo-service}":                                      `is not "owner/name"`,
	} {
		_, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", set)
		if ok {
			t.Errorf("%s rendered", set)
			continue
		}
		contains(t, stderr, msg, set)
	}
}

func TestExistingModelConfigs(t *testing.T) {
	out, stderr, ok := helmTemplate(t, "-f", valuesFile)
	if !ok {
		t.Fatal(stderr)
	}
	ctl := find(t, documents(out), "Deployment", "kfactory-controller")
	wantEnv(t, ctl, "KFACTORY_MODEL_CONFIG", "kfactory-model")
	wantEnv(t, ctl, "KFACTORY_SECURITY_MODEL_CONFIG", "kfactory-security-model")

	existing := filepath.Join(filepath.Dir(valuesFile), "existing-models.yaml")
	out, stderr, ok = helmTemplate(t, "-f", valuesFile, "-f", existing)
	if !ok {
		t.Fatal(stderr)
	}
	docs := documents(out)
	// Only the author's own model is the chart's; an empty securityModel follows model's reference.
	if got := namesOf(docs, "ModelConfig"); strings.Join(got, ",") != "kfactory-model-author" {
		t.Errorf("ModelConfigs: %v", got)
	}
	ctl = find(t, docs, "Deployment", "kfactory-controller")
	wantEnv(t, ctl, "KFACTORY_MODEL_CONFIG", "platform-sonnet")
	wantEnv(t, ctl, "KFACTORY_SECURITY_MODEL_CONFIG", "platform-sonnet")
	contains(t, out, `KFACTORY_STEP_MODELS, value: "{\"author\":{\"modelConfig\":\"kfactory-model-author\"},`+
		`\"gate\":{\"modelConfig\":\"platform-haiku\"},`+
		`\"reviewer\":{\"harness\":\"kfactory-codex\",\"modelConfig\":\"platform-gpt\"}}"`, "controller env")
	if got := namesOf(docs, "Harness"); strings.Join(got, ",") != "kfactory,kfactory-codex" {
		t.Errorf("Harnesses: %v", got)
	}

	out, stderr, ok = helmTemplate(t, "-f", valuesFile, "--set", "securityModel.existingModelConfig=platform-opus")
	if !ok {
		t.Fatal(stderr)
	}
	docs = documents(out)
	if got := namesOf(docs, "ModelConfig"); strings.Join(got, ",") != "kfactory-model" {
		t.Errorf("ModelConfigs: %v", got)
	}
	wantEnv(t, find(t, docs, "Deployment", "kfactory-controller"), "KFACTORY_SECURITY_MODEL_CONFIG", "platform-opus")

	// Platform ModelConfigs for the steps also work when the platform's AgentTemplates bind the rest.
	if _, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "createModels=false,controller.agentTemplates.gate=g,controller.agentTemplates.author=a,controller.agentTemplates.reviewer=r,stepModels.router.existingModelConfig=platform-haiku"); !ok {
		t.Error(stderr)
	}

	for _, c := range [][2]string{
		{"model.existingModelConfig=Bad_Name", "invalid model.existingModelConfig"},
		{"model.existingModelConfig=platform,model.name=,securityModel.name=,securityModel.provider=OpenAI", "securityModel.name is required"},
		{"model.existingModelConfig=platform,model.name=,stepModels.author.harness=codex", "stepModels.author.name is required"},
		{"stepModels.gate.existingModelConfig=platform,stepModels.gate.name=x", "stepModels.gate: existingModelConfig names the whole model"},
		{"stepModels.gate.existingModelConfig=ns/name", "invalid stepModels.gate.existingModelConfig"},
	} {
		_, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", c[0])
		if ok {
			t.Errorf("%s accepted", c[0])
		}
		contains(t, stderr, c[1], c[0])
	}
}

// tooling.allowedImages: the controller's allowlist of tooling images, and the Harness access it
// needs to apply them, only when the list is not empty.
func TestToolingImages(t *testing.T) {
	_, docs := rendered(t)
	wantEnv(t, find(t, docs, "Deployment", "kfactory-controller"), "KFACTORY_TOOLING_IMAGES", "")
	out, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", "tooling.allowedImages={ghcr.io/example-org,localhost:5000/tools/}")
	if !ok {
		t.Fatal(stderr)
	}
	docs = documents(out)
	wantEnv(t, find(t, docs, "Deployment", "kfactory-controller"), "KFACTORY_TOOLING_IMAGES", "ghcr.io/example-org,localhost:5000/tools/")
	sameRules(t, "controller", rules(t, find(t, docs, "Role", "kfactory-controller")), []rule{
		{"api.kagent.dev", "agents", "-", "list, create, patch, delete"},
		{`""`, "secrets", "-", "create"},
		{`""`, "secrets", "kfactory-git-read, kfactory-author-token, kfactory-review-token", "patch"},
		{`""`, "configmaps", "-", "create"},
		{`""`, "configmaps", "kfactory-definition", "get, patch"},
		{"kfactory.dev", "kfactoryruns", "-", "list, create, delete"},
		{"kfactory.dev", "kfactoryruns/status", "-", "patch"},
		{"api.kagent.dev", "harnesses", "-", "get, create"},
	})
	for _, bad := range []string{"tooling.allowedImages={example-org}", "tooling.allowedImages={ghcr.io/x@sha256:abc}", "tooling.allowedImages=ghcr.io/x"} {
		_, stderr, ok := helmTemplate(t, "-f", valuesFile, "--set", bad)
		if ok {
			t.Errorf("%s rendered", bad)
			continue
		}
		contains(t, stderr, "tooling.allowedImages", bad)
	}
}
