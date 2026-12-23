package controller

import (
	"github.com/paurosello/kfactory/internal/definition"

	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"

	"k8s.io/apimachinery/pkg/util/validation"
)

// The ServiceAccount files of a pod: the namespace when KFACTORY_NAMESPACE is unset.
const saDir = "/var/run/secrets/kubernetes.io/serviceaccount"

// Fixed values of the controller (not configurable).
const (
	webhookPath = "/webhook"
	maxDelivery = 25 * 1024 * 1024 // GitHub sends no payload larger than 25 MB
	settleSecs  = 1                // seconds between a delivery and its pass: one change on GitHub often sends several
	minGap      = 5                // seconds between the starts of two passes that deliveries asked for
	harnessName = "kfactory"
	page        = 100
	// GitHub refuses a comment over 65536 characters; the heading and summary need the rest.
	maxCriteria = 60000
)

// App is one of the factory GitHub Apps the controller holds a key of.
type App struct {
	ID      string
	KeyFile string
}

// Config is the controller's environment, read once at start. The tests build it by hand.
type Config struct {
	RunsEnabled       bool
	RunsRetentionDays int
	RunsIncludeTitles bool
	FeaturesEnabled   bool // the operator allows feature branches
	Namespace         string
	// Repos are the watched repositories, one owner's; Repo (Owner/Name) is the one this
	// Config's controller works on (forRepo).
	Repos                   []string
	Repo                    string
	Owner, Name             string
	ReviewBot               string
	Apps                    map[string]App // "author", "reviewer", "merger", and "gate" when the install has one
	GitHubAPI               string
	GitHubGraphQL           string
	KubeAPI                 string
	KubeAPISet              bool // KFACTORY_KUBE_API was given
	KagentURL               string
	KagentTokenFile         string
	Poll                    int
	WebhookPort             int
	WebhookSecretFile       string
	Resync                  int
	Refresh                 int
	TurnTimeout             int
	ReadyTimeout            int
	MaxAttempts             int
	RetryBackoff            int
	AutoClasses             []string // sorted, no duplicates
	HarnessName             string
	AcceptanceTesterHarness string
	IssueWorkers            int
	GatewayURL              string
	AgentTemplates          map[string]string    // kind or reviewer/<role> -> local AgentTemplate name
	StepModels              map[string]StepModel // kind or reviewer/<role> -> the step's model and Harness
	ToolingImages           []string             // image repositories a definition's tooling may use; empty: none
	ModelConfigs            map[string]string    // a role file's model (default, security) -> ModelConfig name
}

// StepModel is the install's model for one step: the ModelConfig its inline Agents name and,
// when set, the Harness they run on, one that runs the ModelConfig's provider. Without a Harness
// the step keeps the one it would have had.
type StepModel struct {
	ModelConfig string `json:"modelConfig"`
	Harness     string `json:"harness,omitempty"`
}

// LoadConfig reads the configuration from the environment: the names, defaults and checks of the
// package comment. getenv is os.LookupEnv in production. readFile reads the
// ServiceAccount namespace file when KFACTORY_NAMESPACE is unset or empty.
func LoadConfig(getenv func(string) (string, bool), readFile func(string) ([]byte, error)) (*Config, error) {
	get := func(key, def string) string {
		if v, ok := getenv(key); ok {
			return v
		}
		return def
	}
	required := func(key string) (string, error) {
		v, ok := getenv(key)
		if !ok {
			return "", fmt.Errorf("environment variable %s is required", key)
		}
		return v, nil
	}
	number := func(key, def string) (int, error) {
		raw := get(key, def)
		n, err := strconv.Atoi(strings.TrimSpace(raw))
		if err != nil {
			return 0, fmt.Errorf("%s: not an integer: %q", key, raw)
		}
		return n, nil
	}
	c := &Config{Apps: map[string]App{}}
	if ns := get("KFACTORY_NAMESPACE", ""); ns != "" {
		c.Namespace = ns
	} else {
		raw, err := readFile(saDir + "/namespace")
		if err != nil {
			return nil, fmt.Errorf("KFACTORY_NAMESPACE is unset and the ServiceAccount namespace cannot be read: %v", err)
		}
		c.Namespace = strings.TrimSpace(string(raw))
	}
	repos, err := required("KFACTORY_REPOS")
	if err != nil {
		return nil, err
	}
	if c.Repos, err = definition.ParseRepos(repos); err != nil {
		return nil, fmt.Errorf("KFACTORY_REPOS: %w", err)
	}
	// Each App uses one installation for the accessible repositories.
	for _, r := range c.Repos[1:] {
		if owner(r) != owner(c.Repos[0]) {
			return nil, fmt.Errorf("KFACTORY_REPOS: %s and %s have different owners; one install watches one owner's repositories", c.Repos[0], r)
		}
	}
	c.setRepo(c.Repos[0])
	bot, err := required("KFACTORY_REVIEW_BOT_LOGIN")
	if err != nil {
		return nil, err
	}
	c.ReviewBot = strings.TrimSpace(bot)
	for _, app := range []string{"author", "reviewer", "merger"} {
		up := strings.ToUpper(app)
		id, err := required("KFACTORY_" + up + "_APP_ID")
		if err != nil {
			return nil, err
		}
		c.Apps[app] = App{ID: id, KeyFile: get("KFACTORY_"+up+"_APP_KEY", "/etc/kfactory/"+app+"/private-key.pem")}
	}
	if id := strings.TrimSpace(get("KFACTORY_GATE_APP_ID", "")); id != "" {
		c.Apps["gate"] = App{ID: id, KeyFile: get("KFACTORY_GATE_APP_KEY", "/etc/kfactory/gate/private-key.pem")}
	}
	c.GitHubAPI = strings.TrimRight(get("KFACTORY_GITHUB_API", "https://api.github.com"), "/")
	c.GitHubGraphQL = c.GitHubAPI + "/graphql"
	_, c.KubeAPISet = getenv("KFACTORY_KUBE_API")
	c.KubeAPI = strings.TrimRight(get("KFACTORY_KUBE_API", "https://kubernetes.default.svc"), "/")
	kagent, err := required("KFACTORY_KAGENT_URL")
	if err != nil {
		return nil, err
	}
	c.KagentURL = strings.TrimRight(kagent, "/")
	c.KagentTokenFile = get("KFACTORY_KAGENT_TOKEN_FILE", "/var/run/secrets/kagent/token")
	for _, n := range []struct {
		key, def string
		into     *int
	}{
		{"KFACTORY_POLL_SECONDS", "15", &c.Poll},
		{"KFACTORY_WEBHOOK_PORT", "0", &c.WebhookPort},
		{"KFACTORY_RESYNC_SECONDS", "300", &c.Resync},
		{"KFACTORY_TOKEN_REFRESH_SECONDS", "1800", &c.Refresh},
		{"KFACTORY_TURN_TIMEOUT_SECONDS", "1800", &c.TurnTimeout},
		{"KFACTORY_READY_TIMEOUT_SECONDS", "360", &c.ReadyTimeout},
		{"KFACTORY_MAX_ATTEMPTS", "3", &c.MaxAttempts},
		{"KFACTORY_RETRY_BACKOFF_SECONDS", "60", &c.RetryBackoff},
	} {
		v, err := number(n.key, n.def)
		if err != nil {
			return nil, err
		}
		*n.into = v
	}
	c.HarnessName = get("KFACTORY_HARNESS_NAME", harnessName)
	if len(validation.IsDNS1123Subdomain(c.HarnessName)) != 0 {
		return nil, fmt.Errorf("KFACTORY_HARNESS_NAME: invalid Harness name %q", c.HarnessName)
	}
	c.AcceptanceTesterHarness = get("KFACTORY_ACCEPTANCE_TESTER_HARNESS_NAME", "")
	if c.AcceptanceTesterHarness != "" && len(validation.IsDNS1123Subdomain(c.AcceptanceTesterHarness)) != 0 {
		return nil, fmt.Errorf("KFACTORY_ACCEPTANCE_TESTER_HARNESS_NAME: invalid Harness name %q", c.AcceptanceTesterHarness)
	}
	workers, err := number("KFACTORY_ISSUE_WORKERS", "1")
	if err != nil || workers < 1 || workers > 16 {
		return nil, fmt.Errorf("KFACTORY_ISSUE_WORKERS must be between 1 and 16")
	}
	c.IssueWorkers = workers
	for _, b := range []struct {
		name string
		into *bool
	}{
		{"KFACTORY_RUNS_ENABLED", &c.RunsEnabled},
		{"KFACTORY_RUNS_INCLUDE_TITLES", &c.RunsIncludeTitles},
		{"KFACTORY_FEATURES_ENABLED", &c.FeaturesEnabled},
	} {
		raw := get(b.name, "false")
		if raw != "true" && raw != "false" {
			return nil, fmt.Errorf("%s must be true or false", b.name)
		}
		*b.into = raw == "true"
	}
	if c.RunsRetentionDays, err = number("KFACTORY_RUNS_RETENTION_DAYS", "30"); err != nil || c.RunsRetentionDays < 1 || c.RunsRetentionDays > 3650 {
		return nil, fmt.Errorf("KFACTORY_RUNS_RETENTION_DAYS must be between 1 and 3650")
	}
	c.WebhookSecretFile = get("KFACTORY_WEBHOOK_SECRET_FILE", "/etc/kfactory/webhook/secret")
	c.AutoClasses = parseAutoClasses(get("KFACTORY_AUTO_CLASSES", ""))
	c.GatewayURL = strings.TrimRight(get("KFACTORY_GATEWAY_URL", ""), "/")
	if raw := get("KFACTORY_AGENT_TEMPLATES", "{}"); raw != "" {
		refs, err := parseAgentTemplates(raw)
		if err != nil {
			return nil, fmt.Errorf("KFACTORY_AGENT_TEMPLATES: %w", err)
		}
		c.AgentTemplates = refs
	}
	if c.ToolingImages, err = parseToolingImages(get("KFACTORY_TOOLING_IMAGES", "")); err != nil {
		return nil, fmt.Errorf("KFACTORY_TOOLING_IMAGES: %w", err)
	}
	c.ModelConfigs = map[string]string{}
	for _, m := range []struct{ model, key, def string }{
		{"default", "KFACTORY_MODEL_CONFIG", defaultModelConfig},
		{"security", "KFACTORY_SECURITY_MODEL_CONFIG", securityModelConfig},
	} {
		name := get(m.key, m.def)
		if len(validation.IsDNS1123Subdomain(name)) != 0 {
			return nil, fmt.Errorf("%s: invalid ModelConfig name %q", m.key, name)
		}
		c.ModelConfigs[m.model] = name
	}
	if raw := get("KFACTORY_STEP_MODELS", "{}"); raw != "" {
		steps, err := parseStepModels(raw)
		if err != nil {
			return nil, fmt.Errorf("KFACTORY_STEP_MODELS: %w", err)
		}
		c.StepModels = steps
	}
	return c, nil
}

// validSelector: gate, author, router, reviewer or reviewer/<role>.
func validSelector(key string) bool {
	role, reviewer := strings.CutPrefix(key, "reviewer/")
	return roleKinds[key] || (reviewer && validRoleName(role))
}

func parseStepModels(raw string) (map[string]StepModel, error) {
	var steps map[string]StepModel
	if err := json.Unmarshal([]byte(raw), &steps); err != nil || steps == nil {
		return nil, fmt.Errorf("expected a JSON object mapping role kinds or reviewer/<role> to {modelConfig, harness}")
	}
	for key, m := range steps {
		if !validSelector(key) {
			return nil, fmt.Errorf("unknown selector %q, use gate, author, router, reviewer or reviewer/<role>", key)
		}
		if problems := validation.IsDNS1123Subdomain(m.ModelConfig); len(problems) != 0 {
			return nil, fmt.Errorf("%s: invalid ModelConfig name %q", key, m.ModelConfig)
		}
		if m.Harness != "" && len(validation.IsDNS1123Subdomain(m.Harness)) != 0 {
			return nil, fmt.Errorf("%s: invalid Harness name %q", key, m.Harness)
		}
	}
	return steps, nil
}

func parseAgentTemplates(raw string) (map[string]string, error) {
	var refs map[string]string
	if err := json.Unmarshal([]byte(raw), &refs); err != nil || refs == nil {
		return nil, fmt.Errorf("expected a JSON object mapping role kinds or reviewer/<role> to AgentTemplate names")
	}
	for key, name := range refs {
		if !validSelector(key) {
			return nil, fmt.Errorf("unknown selector %q, use gate, author, router, reviewer or reviewer/<role>", key)
		}
		if problems := validation.IsDNS1123Subdomain(name); len(problems) != 0 {
			return nil, fmt.Errorf("%s: invalid AgentTemplate name %q: %s", key, name, strings.Join(problems, ", "))
		}
	}
	return refs, nil
}

// parseAutoClasses: comma separated, trimmed, empty items dropped, sorted without duplicates.
func parseAutoClasses(raw string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, c := range strings.Split(raw, ",") {
		c = strings.TrimSpace(c)
		if c != "" && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	sort.Strings(out)
	return out
}

// appNames are the Apps of this install: the three every install has, then the gate's own, if any.
func (c *Config) appNames() []string {
	names := []string{"author", "reviewer", "merger"}
	if _, ok := c.Apps["gate"]; ok {
		names = append(names, "gate")
	}
	return names
}

// gateApps are the Apps whose comments can be the gate's: the author App, which posts them in an
// install without a gate App and posted them before it had one, and the gate App.
func (c *Config) gateApps() []string {
	if _, ok := c.Apps["gate"]; ok {
		return []string{"author", "gate"}
	}
	return []string{"author"}
}

func owner(repo string) string {
	o, _, _ := strings.Cut(repo, "/")
	return strings.ToLower(o)
}

func (c *Config) setRepo(repo string) {
	c.Repo = repo
	c.Owner, c.Name, _ = strings.Cut(repo, "/")
}

// forRepo is a copy of the configuration for the controller of one of the watched repositories.
func (c *Config) forRepo(repo string) *Config {
	cp := *c
	cp.setRepo(repo)
	return &cp
}

// repoNames drops the owner for the repositories parameter of an installation token.
func repoNames(repos []string) []string {
	names := make([]string, len(repos))
	for i, r := range repos {
		_, names[i], _ = strings.Cut(r, "/")
	}
	return names
}

// defaultConfigFromEnv reads the process environment.
func defaultConfigFromEnv() (*Config, error) {
	return LoadConfig(os.LookupEnv, os.ReadFile)
}

// parseToolingImages reads the allowed tooling image repositories, comma separated, each a
// registry host with an optional path (ghcr.io/example-org); a trailing / is allowed.
func parseToolingImages(raw string) ([]string, error) {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.ContainsAny(p, "@ \t") || strings.HasPrefix(p, "/") || !strings.Contains(strings.TrimSuffix(p, "/"), ".") && !strings.HasPrefix(p, "localhost") {
			return nil, fmt.Errorf("%q is not an image repository prefix such as ghcr.io/example-org", p)
		}
		out = append(out, p)
	}
	return out, nil
}
